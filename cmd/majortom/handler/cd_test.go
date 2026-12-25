package handler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/config"
)

func newCDRuntime(t *testing.T) *agent.Runtime {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Config{
		Provider: "openai", BaseURL: "http://127.0.0.1:1/v1", Model: "m", APIKey: "x",
		ApprovalMode: "manual", MaxSteps: 5, MemoryWindow: 50, DataDir: filepath.Join(dir, "data"),
	}
	rt, err := agent.NewRuntime(agent.Options{Config: cfg, ConfigPath: filepath.Join(dir, "config.toml"), Workspace: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)
	return rt
}

func TestCmdCDShowsAndSwitchesWorkspace(t *testing.T) {
	rt := newCDRuntime(t)
	out := cmdCD(rt, "")
	if !strings.Contains(out, rt.WorkspaceDir()) {
		t.Fatalf("cmdCD without args should show the current directory: %q", out)
	}
	target := t.TempDir()
	out = cmdCD(rt, target)
	if !strings.Contains(out, target) || rt.WorkspaceDir() != target {
		t.Fatalf("cmdCD switch failed: out=%q dir=%q", out, rt.WorkspaceDir())
	}
	if handled, _ := handleCommand(rt, "/cwd"); !handled {
		t.Fatal("/cwd should be handled as an alias of /cd")
	}
	if out := cmdCD(rt, filepath.Join(target, "nope")); !strings.HasPrefix(out, "error: ") {
		t.Fatalf("missing directory should report an error: %q", out)
	}
	if rt.WorkspaceDir() != target {
		t.Fatalf("failed switch changed the workspace: %q", rt.WorkspaceDir())
	}
	// The chosen directory survives a session-runtime reconnect.
	child, err := agent.NewSessionRuntime(rt, rt.ActiveSessionID())
	if err != nil {
		t.Fatal(err)
	}
	defer child.Close()
	if got := child.WorkspaceDir(); got != target {
		t.Fatalf("session runtime workspace = %q, want %q", got, target)
	}
}

func TestCmdCDRejectsFile(t *testing.T) {
	rt := newCDRuntime(t)
	file := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := cmdCD(rt, file); !strings.HasPrefix(out, "error: ") {
		t.Fatalf("file path should be rejected: %q", out)
	}
}
