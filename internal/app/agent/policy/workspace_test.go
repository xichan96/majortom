package policy

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A session can switch its working directory with /cd: the bridge must evaluate commands and
// workspace-scoped permissions against the session's current directory rather than the
// policy's startup workspace.
func TestBridgeUsesHostWorkspace(t *testing.T) {
	b, _, rec := newTestBridge(t, "manual")
	ws := t.TempDir()
	// outside must not live under a scratch root: /tmp, /private/tmp and /var/tmp are always
	// writable, so a t.TempDir() sibling would be "inside" and never escalate.
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home directory to place the outside path in")
	}
	outside := filepath.Join(home, ".majortom-test-outside")
	if err := os.MkdirAll(outside, 0o750); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(outside) })
	b.Host.Workspace = func() string { return ws }

	// Writing into the session workspace is allowed; writing outside it needs confirmation.
	inside := "echo ok > " + filepath.Join(ws, "a.txt")
	if ok, reason := b.AuthorizeShell(context.Background(), inside, ""); !ok {
		t.Fatalf("redirect inside workspace should be allowed: %s", reason)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("redirect inside workspace should not prompt: %+v", rec.calls)
	}
	outsideCmd := "echo no > " + filepath.Join(outside, "b.txt")
	if ok, _ := b.AuthorizeShell(context.Background(), outsideCmd, ""); !ok || len(rec.calls) != 1 {
		t.Fatalf("redirect outside workspace should prompt once: ok=%v calls=%d", ok, len(rec.calls))
	}
	// An explicit cwd still wins over the session workspace. Point it at a directory outside
	// both the workspace and the scratch roots so the redirect actually escalates.
	explicit := filepath.Join(home, ".majortom-test-explicit")
	if err := os.MkdirAll(explicit, 0o750); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(explicit) })
	rec.calls = nil
	if _, _ = b.AuthorizeShell(context.Background(), outsideCmd, explicit); len(rec.calls) != 1 {
		t.Fatalf("explicit cwd should override session workspace: calls=%d", len(rec.calls))
	}
}

func TestWorkspacePermissionFileFollowsSwitch(t *testing.T) {
	ap, err := NewApprovalPolicy("manual", filepath.Join(t.TempDir(), "config.toml"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	ap.rememberIn("s1", "cmd:git", "workspace", ws)
	path := filepath.Join(ws, ".majortom", "permissions.json")
	if got := readPermFile(path)["cmd:git"]; got == "" {
		t.Fatalf("permission missing from %s", path)
	}
	if !ap.rememberedFor("s2", "cmd:git", ws) {
		t.Fatal("workspace-scoped permission should apply to other sessions in the same directory")
	}
	if ap.rememberedFor("s2", "cmd:git", t.TempDir()) {
		t.Fatal("workspace-scoped permission must not leak into another directory")
	}
}
