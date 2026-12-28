package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/xichan96/majortom/internal/app/agent/adapters/audit"
	"github.com/xichan96/majortom/internal/app/agent/adapters/store"
)

// RunShell executes a local shell command directly (through the same policy, hooks, approval, and audit as the Bash tool).
func (rt *Runtime) RunShell(ctx context.Context, command string) (string, bool) {
	if rt == nil || rt.Toolbox == nil {
		return "runtime not initialized", true
	}
	start := time.Now()
	workspace := rt.workspaceDir()
	if hr := rt.RunHook(ctx, HooksBeforeTool, map[string]any{"tool": "Bash", "args": command, "workspace": workspace}); hr.Block {
		rt.logAudit(audit.AuditEntry{Event: "tool", Tool: "Bash", Decision: "blocked_by_hook", Detail: hr.Reason, Error: true})
		return "A hook blocked the Bash tool call: " + hr.Reason, true
	}
	if rt.bridge != nil {
		if ok, reason := rt.bridge.AuthorizeShell(ctx, command, workspace); !ok {
			rt.logAudit(audit.AuditEntry{Event: "tool", Tool: "Bash", Decision: "denied", Detail: command, Error: true, DurationMS: time.Since(start).Milliseconds()})
			return reason, true
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "bash", "-c", command)
	cmd.Dir = workspace
	cmd.Env = os.Environ()
	stdout := &cappedBuffer{limit: 256 * 1024}
	stderr := &cappedBuffer{limit: 128 * 1024}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	exitCode := 0
	isErr := false
	var out string
	if err != nil {
		var ee *exec.ExitError
		switch {
		case errors.As(err, &ee):
			exitCode = ee.ExitCode()
			isErr = exitCode != 0
		case runCtx.Err() != nil:
			return fmt.Sprintf("command execution timed out or was cancelled: %v", runCtx.Err()), true
		default:
			return fmt.Sprintf("execution failed: %v", err), true
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "exit_code: %d\n", exitCode)
	if stdout.buf.Len() > 0 {
		fmt.Fprintf(&b, "--- stdout ---\n%s\n", clipMiddle(stdout.String(), 40000))
	}
	if stderr.buf.Len() > 0 {
		fmt.Fprintf(&b, "--- stderr ---\n%s\n", clipMiddle(stderr.String(), 16000))
	}
	out = b.String()
	if rt.Hooks != nil {
		_ = rt.Hooks.Run(ctx, HooksAfterTool, map[string]any{
			"tool": "Bash", "result": clipUTF8(out, 3000), "is_error": isErr,
		})
	}
	decision := "ok"
	if isErr {
		decision = "error"
	}
	rt.logAudit(audit.AuditEntry{Event: "tool", Tool: "Bash", Decision: decision, Detail: command, Error: isErr, DurationMS: time.Since(start).Milliseconds()})
	return out, isErr
}

// RecordShellContext writes a user-executed shell command and its output into the conversation history for later model reference.
func (rt *Runtime) RecordShellContext(command, output string, isErr bool) {
	if rt == nil || rt.Agent == nil || rt.Store == nil {
		return
	}
	if len([]rune(output)) > 12000 {
		output = clipMiddle(output, 12000)
	}
	content := fmt.Sprintf("[local shell command run directly by the user]\n$ %s\nis_error: %t\noutput:\n%s", command, isErr, output)
	msg := Msg{Role: "user", Content: content}
	id := rt.ActiveSessionID()
	if id == "" {
		return
	}
	data, err := store.LoadSession(rt.Store.Dir, id)
	if err != nil {
		data = SessionData{ID: id}
	}
	data.Messages = append(data.Messages, msg)
	_ = store.SaveSession(rt.Store.Dir, data)
	rt.Agent.History = append(rt.Agent.History, msg)
	// Close the current engine session; the next turn reloads the appended history from the session file.
	rt.closeActiveSession()
}

// CompactNow triggers compaction manually (/compact) using cortex's memory compaction.
func (rt *Runtime) CompactNow(ctx context.Context, focus string) bool {
	if rt == nil {
		return false
	}
	sess, err := rt.ensureSession()
	if err != nil {
		return false
	}
	if id := rt.ActiveSessionID(); id != "" {
		ctx = store.WithSessionID(ctx, id)
	}
	res, err := sess.CompactWithInstructions(ctx, focus)
	if err != nil || res == nil {
		return false
	}
	if rt.Agent != nil && rt.Store != nil {
		id := rt.ActiveSessionID()
		if id != "" {
			if data, err := store.LoadSession(rt.Store.Dir, id); err == nil {
				rt.Agent.History = append([]Msg(nil), data.Messages...)
			}
		}
		if rt.Agent.usage != nil {
			rt.Agent.usage.SetLastPromptTokens(estimateMsgsTokens(rt.Agent.History))
			rt.Agent.syncUsage()
		}
		// The cortex session keeps the pre-compaction messages in its cached
		// engine, so the next turn would replay the old history on top of the
		// summary unless the session object is rebuilt from the compacted file.
		rt.closeActiveSession()
		if id != "" {
			if err := store.FlushSession(rt.Store.Dir, id); err != nil {
				return false
			}
		}
	}
	return res.Compacted > 0
}

// SummaryNow returns the compaction summary currently injected into the context
// ("" when none). It creates the cortex session on demand, like CompactNow, so
// persisted summaries are visible right after a restart/resume.
func (rt *Runtime) SummaryNow(ctx context.Context) (string, bool) {
	if rt == nil {
		return "", false
	}
	sess, err := rt.ensureSession()
	if err != nil {
		return "", false
	}
	if id := rt.ActiveSessionID(); id != "" {
		ctx = store.WithSessionID(ctx, id)
	}
	sum, err := sess.Summary(ctx)
	if err != nil {
		return "", false
	}
	return sum, true
}

// ClearSummaryNow drops the compaction summary while keeping the stored message
// history. Use it to recover when a polluted summary keeps being injected.
func (rt *Runtime) ClearSummaryNow(ctx context.Context) bool {
	if rt == nil {
		return false
	}
	sess, err := rt.ensureSession()
	if err != nil {
		return false
	}
	id := rt.ActiveSessionID()
	if id != "" {
		ctx = store.WithSessionID(ctx, id)
	}
	if err := sess.ClearSummary(ctx); err != nil {
		return false
	}
	// The summary is cached in the cortex session object, so drop it and let the
	// next turn rebuild from the (now cleared) session file.
	rt.closeActiveSession()
	if rt.Store != nil && id != "" {
		if err := store.FlushSession(rt.Store.Dir, id); err != nil {
			return false
		}
	}
	return true
}

// CompactNow triggers compaction on the Agent (kept for legacy callers).
func (a *Agent) CompactNow(ctx context.Context, focus string) bool {
	if a == nil || a.rt == nil {
		return false
	}
	return a.rt.CompactNow(ctx, focus)
}

type cappedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	orig := len(p)
	if c.limit > 0 {
		remaining := c.limit - c.buf.Len()
		if remaining <= 0 {
			return orig, nil
		}
		if len(p) > remaining {
			p = p[:remaining]
		}
	}
	_, _ = c.buf.Write(p)
	return orig, nil
}

func (c *cappedBuffer) String() string { return c.buf.String() }
