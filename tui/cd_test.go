package tui

import (
	"context"
	"strings"
	"testing"
)

func TestCDCommandSwitchesWorkspace(t *testing.T) {
	rt := newSteerTestRuntime(t, "http://127.0.0.1:1/v1")
	m := newModel(context.Background(), rt, make(chan approvalReq), false)

	if handled, _ := m.handleLocalCommand("/cd"); !handled {
		t.Fatal("/cd should be handled")
	}
	if last := m.messages[len(m.messages)-1].Content; !strings.Contains(last, rt.WorkspaceDir()) {
		t.Fatalf("/cd without args should show the working directory: %q", last)
	}

	target := t.TempDir()
	m.handleLocalCommand("/cd " + target)
	if got := rt.WorkspaceDir(); got != target {
		t.Fatalf("workspace = %q, want %q", got, target)
	}
	if last := m.messages[len(m.messages)-1].Content; !strings.Contains(last, target) {
		t.Fatalf("confirmation missing the new directory: %q", last)
	}

	// A task is running: the directory must not change under it.
	m.running = true
	m.handleLocalCommand("/cd " + t.TempDir())
	if got := rt.WorkspaceDir(); got != target {
		t.Fatalf("busy runtime should keep the workspace: %q", got)
	}
	m.running = false

	if handled, _ := m.handleLocalCommand("/cd /no/such/dir-xyz"); !handled {
		t.Fatal("/cd with a bad path should be handled")
	}
	if last := m.messages[len(m.messages)-1]; last.Role != "error" {
		t.Fatalf("bad path should report an error, got %+v", last)
	}
	if got := rt.WorkspaceDir(); got != target {
		t.Fatalf("failed switch changed the workspace: %q", got)
	}
}
