package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/xichan96/cortex/pkg/shell"

	"github.com/xichan96/majortom/internal/app/agent/adapters/audit"
	"github.com/xichan96/majortom/internal/config"
)

const (
	defaultBackgroundShellTimeoutSeconds    = 600
	defaultBackgroundShellMaxTimeoutSeconds = 3600
	// job_output waits briefly for the shell state to change instead of
	// returning immediately, so a model waiting on a background command does
	// not have to spin in a tight poll loop.
	defaultJobOutputWait = 10 * time.Second
	maxJobOutputWait     = 30 * time.Second
)

func isBackgroundBashArgs(args map[string]any) bool {
	if args == nil {
		return false
	}
	if v, _ := args["run_in_background"].(bool); v {
		return true
	}
	if v, _ := args["background"].(bool); v {
		return true
	}
	return false
}

// backgroundShellTimeout returns the wall-clock lifetime of a background Bash
// shell. An explicit timeout argument (seconds) is honored up to
// background_shell_max_timeout_seconds; otherwise background_shell_timeout_seconds
// applies.
func backgroundShellTimeout(cfg config.Config, args map[string]any) time.Duration {
	def := cfg.BackgroundShellTimeoutSeconds
	if def <= 0 {
		def = defaultBackgroundShellTimeoutSeconds
	}
	max := cfg.BackgroundShellMaxTimeoutSeconds
	if max <= 0 {
		max = defaultBackgroundShellMaxTimeoutSeconds
	}
	if max < def {
		max = def
	}
	secs := def
	if v, ok := numericTimeoutArg(args["timeout"]); ok && v > 0 {
		if v > max {
			v = max
		}
		secs = v
	}
	return time.Duration(secs) * time.Second
}

// jobOutputWaitBudget returns how long a job_output call should block waiting
// for a change before it reports the current state. wait_ms overrides the
// default; block=false disables waiting.
func jobOutputWaitBudget(args map[string]any) time.Duration {
	if args != nil {
		if block, ok := args["block"].(bool); ok && !block {
			return 0
		}
		if v, ok := numericTimeoutArg(args["wait_ms"]); ok {
			if v <= 0 {
				return 0
			}
			wait := time.Duration(v) * time.Millisecond
			if wait > maxJobOutputWait {
				wait = maxJobOutputWait
			}
			return wait
		}
	}
	return defaultJobOutputWait
}

// waitForJobOutput blocks the job_output tool call until the background shell
// finishes or produces new output, bounded by jobOutputWaitBudget. When the
// shell is unknown to the registry this is a no-op.
func (rt *Runtime) waitForJobOutput(ctx context.Context, args map[string]any) {
	if rt == nil || rt.bgShells == nil || args == nil {
		return
	}
	shellID, _ := args["shell_id"].(string)
	if strings.TrimSpace(shellID) == "" {
		return
	}
	bs := rt.bgShells.liveShell(shellID)
	if bs == nil {
		return
	}
	waitForBackgroundShellChange(ctx, bs, jobOutputWaitBudget(args))
}

// waitForBackgroundShellChange waits up to budget for bs to finish or emit new
// output compared to the state observed when the call started. It returns
// immediately when the shell is already done or the context is cancelled.
func waitForBackgroundShellChange(ctx context.Context, bs *shell.BackgroundShell, budget time.Duration) bool {
	if bs == nil || budget <= 0 {
		return false
	}
	baseOut, baseErr, done, _ := bs.GetOutput()
	if done {
		return false
	}
	deadline := time.Now().Add(budget)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
			out, errOut, done, _ := bs.GetOutput()
			if done || out != baseOut || errOut != baseErr {
				return true
			}
			if !time.Now().Before(deadline) {
				return false
			}
		}
	}
}

// watchBackgroundShellResult records a Bash call launched in the background in
// the runtime's shell registry and starts a completion watcher. Interactive
// conversation runtimes also emit a completion notification; automated runtimes
// keep completion in their own task context. A shell that runs past its timeout
// is terminated automatically and reported as timed_out.
func (rt *Runtime) watchBackgroundShellResult(ctx context.Context, name string, args map[string]any, out any) {
	if rt == nil || name != "Bash" || !isBackgroundBashArgs(args) {
		return
	}
	result, ok := out.(map[string]interface{})
	if !ok {
		return
	}
	shellID, _ := result["shell_id"].(string)
	if strings.TrimSpace(shellID) == "" {
		return
	}
	mgr, ok := shell.BackgroundShellManagerFromContext(ctx)
	if !ok || mgr == nil {
		return
	}
	bs, ok := mgr.Get(shellID)
	if !ok || bs == nil {
		return
	}
	cmd, _ := args["command"].(string)
	origin := rt.ActiveSessionID()
	rt.bgShells.register(origin, shellID, cmd, mgr, bs)
	notify := !rt.Automated() && rt.Config.BackgroundNotifyEnabled
	timeout := backgroundShellTimeout(rt.Config, args)
	go func() {
		timedOut := false
		if timeout > 0 {
			doneCh := make(chan struct{})
			go func() {
				bs.Wait()
				close(doneCh)
			}()
			timer := time.NewTimer(timeout)
			select {
			case <-doneCh:
				timer.Stop()
			case <-timer.C:
				timedOut = true
				_ = mgr.Kill(shellID)
				<-doneCh
			}
		} else {
			bs.Wait()
		}
		stdout, stderr, _, err := bs.GetOutput()
		output := strings.TrimSpace(stdout)
		if errOut := strings.TrimSpace(stderr); errOut != "" {
			if output != "" {
				output += "\n"
			}
			output += errOut
		}
		if timedOut {
			msg := fmt.Sprintf("background shell %s timed out after %s and was terminated: command=%s",
				shellID, timeout, clipRunes(strings.TrimSpace(cmd), 200))
			rt.bgShells.complete(shellID, "timed_out", -1, output, errors.New(msg))
			if !notify {
				return
			}
			rt.logAudit(audit.AuditEntry{Event: "background", Tool: "Bash", Decision: "timed_out", Detail: clipUTF8(msg, 500)})
			rt.deliverTaskNotification(origin, inboxEntry{
				Kind:    "background_shell",
				TaskID:  shellID,
				Status:  "timed_out",
				Summary: msg,
			})
			return
		}
		// A killed/closed shell is removed from the manager; do not report a
		// false completion for it.
		if _, still := mgr.Get(shellID); !still {
			rt.bgShells.markGone(shellID)
			return
		}
		status := "done"
		exitCode := 0
		if err != nil {
			status = "failed"
			exitCode = shell.ExitCode(err)
		}
		rt.bgShells.complete(shellID, status, exitCode, output, err)
		if !notify {
			return
		}
		summary := fmt.Sprintf("background shell %s finished: status=%s exit_code=%d command=%s",
			shellID, status, exitCode, clipRunes(strings.TrimSpace(cmd), 200))
		rt.logAudit(audit.AuditEntry{Event: "background", Tool: "Bash", Decision: status, Detail: clipUTF8(summary, 500)})
		rt.deliverTaskNotification(origin, inboxEntry{
			Kind:    "background_shell",
			TaskID:  shellID,
			Status:  status,
			Summary: summary,
		})
	}()
}
