package core

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xichan96/majortom/internal/app/agent/adapters/store"
)

func TestSetWorkspaceSwitchesAndPersists(t *testing.T) {
	rt := newTestRuntime(t, "")
	other := t.TempDir()
	// A nested directory, to be reached through a relative path.
	sub := filepath.Join(other, "project")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}

	abs, err := rt.SetWorkspace(other)
	if err != nil {
		t.Fatalf("SetWorkspace: %v", err)
	}
	if abs != other || rt.WorkspaceDir() != other {
		t.Fatalf("workspace = %q (dir %q), want %q", abs, rt.WorkspaceDir(), other)
	}
	if rt.Toolbox.Workspace != other {
		t.Fatalf("toolbox workspace = %q, want %q", rt.Toolbox.Workspace, other)
	}
	// Relative paths resolve against the current working directory.
	abs, err = rt.SetWorkspace("project")
	if err != nil || abs != sub || rt.WorkspaceDir() != sub {
		t.Fatalf("relative switch = %q err=%v, want %q", abs, err, sub)
	}
	// The shell runs in the new directory.
	out, isErr := rt.RunShell(context.Background(), "pwd")
	if isErr || !strings.Contains(out, sub) {
		t.Fatalf("RunShell pwd = %q isErr=%v, want %q", out, isErr, sub)
	}
	// The choice is persisted on the active session.
	data, err := store.LoadSession(rt.Store.Dir, rt.ActiveSessionID())
	if err != nil {
		t.Fatal(err)
	}
	if data.Workspace != sub {
		t.Fatalf("persisted workspace = %q, want %q", data.Workspace, sub)
	}
}

func TestSetWorkspaceRejectsBadDirectories(t *testing.T) {
	rt := newTestRuntime(t, "")
	file := filepath.Join(t.TempDir(), "plain.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"", "   ", filepath.Join(t.TempDir(), "missing"), file} {
		if _, err := rt.SetWorkspace(dir); err == nil {
			t.Fatalf("SetWorkspace(%q) should fail", dir)
		}
	}
	if rt.WorkspaceDir() != rt.Workspace {
		t.Fatalf("failed switch must keep the workspace: %q vs %q", rt.WorkspaceDir(), rt.Workspace)
	}
}

func TestSessionRuntimeRestoresStoredWorkspace(t *testing.T) {
	rt := newTestRuntime(t, "")
	other := t.TempDir()
	if _, err := rt.SetWorkspace(other); err != nil {
		t.Fatal(err)
	}
	sid := rt.ActiveSessionID()
	child, err := NewSessionRuntime(rt, sid)
	if err != nil {
		t.Fatal(err)
	}
	defer child.Close()
	if got := child.WorkspaceDir(); got != other {
		t.Fatalf("restored workspace = %q, want %q", got, other)
	}
	// A directory that no longer exists silently falls back to the host default.
	if err := store.SaveSessionWorkspace(rt.Store.Dir, sid, filepath.Join(t.TempDir(), "gone")); err != nil {
		t.Fatal(err)
	}
	child2, err := NewSessionRuntime(rt, sid)
	if err != nil {
		t.Fatal(err)
	}
	defer child2.Close()
	if got := child2.WorkspaceDir(); got != rt.WorkspaceDir() {
		t.Fatalf("missing stored dir should keep default: got %q want %q", got, rt.WorkspaceDir())
	}
}
