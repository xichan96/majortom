package core

import (
	"context"
	"fmt"
	"strings"

	"github.com/xichan96/cortex/pkg/shell"

	"github.com/xichan96/majortom/internal/app/agent/adapters/audit"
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

// watchBackgroundShellResult records a Bash call launched in the background in
// the runtime's shell registry and starts a completion watcher. Interactive
// conversation runtimes also emit a completion notification; automated runtimes
// keep completion in their own task context.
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
	go func() {
		bs.Wait()
		// A killed/closed shell is removed from the manager; do not report a
		// false completion for it.
		if _, still := mgr.Get(shellID); !still {
			rt.bgShells.markGone(shellID)
			return
		}
		stdout, stderr, _, err := bs.GetOutput()
		status := "done"
		exitCode := 0
		if err != nil {
			status = "failed"
			exitCode = shell.ExitCode(err)
		}
		output := strings.TrimSpace(stdout)
		if errOut := strings.TrimSpace(stderr); errOut != "" {
			if output != "" {
				output += "\n"
			}
			output += errOut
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
