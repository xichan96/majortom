package hooks

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xichan96/majortom/internal/app/agent/adapters/audit"
	"github.com/xichan96/majortom/internal/config"
)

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
