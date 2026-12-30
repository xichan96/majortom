package hooks

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xichan96/majortom/internal/app/agent/adapters/audit"
	"github.com/xichan96/majortom/internal/config"
)

func TestNotificationHooksIgnoreDirectives(t *testing.T) {
	dir := t.TempDir()
	// A notification hook that returns block:true and fails closed must not
	// block anything: its directives are ignored.
	h := NewHookRunner([]config.HookConfig{
		{Name: "notify-block", Event: HookTurnEnd, Command: `printf '%s' '{"block":true,"reason":"nope"}'`, TimeoutSeconds: 2, FailClosed: true},
		{Name: "notify-fail", Event: HookTurnEnd, Command: "exit 3", TimeoutSeconds: 2, FailClosed: true},
	}, dir, nil)
	res := h.Run(context.Background(), HookTurnEnd, map[string]any{"session_id": "s1"})
	if res.Block || res.Allow != nil {
		t.Fatalf("notification hook must not return a directive: %+v", res)
	}
	// A decision hook with the same script still blocks.
	h2 := NewHookRunner([]config.HookConfig{
		{Name: "guard", Event: HookBeforeApproval, Command: `printf '%s' '{"block":true,"reason":"denied"}'`, TimeoutSeconds: 2, FailClosed: true},
	}, dir, nil)
	if res := h2.Run(context.Background(), HookBeforeApproval, nil); !res.Block {
		t.Fatalf("decision hook should still block: %+v", res)
	}
}

func TestNotifyRunsInBackgroundWithSessionID(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "notify.txt")
	h := NewHookRunner([]config.HookConfig{
		{Name: "notify", Event: HookTurnEnd, Command: "printf '%s|%s' \"$MAJORTOM_HOOK_SESSION_ID\" \"$MAJORTOM_HOOK_EVENT\" > " + marker, TimeoutSeconds: 2},
	}, dir, nil)
	h.Notify(context.Background(), HookTurnEnd, map[string]any{"session_id": "sess-42"})
	deadline := time.Now().Add(3 * time.Second)
	for {
		if raw, err := os.ReadFile(marker); err == nil {
			if got := strings.TrimSpace(string(raw)); got != "sess-42|turn_end" {
				t.Fatalf("hook env = %q, want sess-42|turn_end", got)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("notification hook did not run in the background")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestHooksBlockAndAudit(t *testing.T) {
	dir := t.TempDir()
	auditPath := filepath.Join(dir, "audit.jsonl")
	al := audit.NewAuditLogger(auditPath)
	marker := filepath.Join(dir, "after.txt")
	hooks := NewHookRunner([]config.HookConfig{
		{Name: "block", Event: HookBeforeApproval, Command: `printf '%s' '{"block":true,"reason":"denied by hook"}'`, TimeoutSeconds: 2, FailClosed: true},
		{Name: "after", Event: HookAfterTool, Command: "echo after > " + marker, TimeoutSeconds: 2},
	}, dir, al)
	res := hooks.Run(context.Background(), HookBeforeApproval, map[string]any{"title": "x"})
	if !res.Block || !strings.Contains(res.Reason, "denied by hook") {
		t.Fatalf("hook should block: %+v", res)
	}
	_ = hooks.Run(context.Background(), HookAfterTool, map[string]any{"tool": "Bash"})
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("after hook did not run: %v", err)
	}
	al.Close()
	raw, err := os.ReadFile(auditPath)
	if err != nil || !strings.Contains(string(raw), HookAfterTool) {
		t.Fatalf("audit missing hook entry: %v %s", err, raw)
	}
	if out := audit.RedactSecrets("api_key=sk-supersecret12345 password=topsecret Bearer abc.def"); strings.Contains(out, "supersecret") || strings.Contains(out, "topsecret") || strings.Contains(out, "abc.def") {
		t.Fatalf("secret not redacted: %s", out)
	}
}
