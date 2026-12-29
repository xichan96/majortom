package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/lipgloss"
)

func TestRenderBackgroundTasksPanel(t *testing.T) {
	st := stylesFromDefault()
	now := time.Now()
	tasks := []agent.BackgroundTaskRecord{
		{ID: "6b302daed5a93a1d2257c56c55f07588", Status: "running", PermissionProfile: "auto", Workspace: "/repo/app", StartedAt: now.Add(-2 * time.Second)},
		{ID: "9f1a2c3d4e5f60718293a4b5c6d7e8f9", Status: "done", PermissionProfile: "readonly", Workspace: "/repo/app", DurationMS: 3200, FinishedAt: now, Output: "all good"},
		{ID: "00000000000000000000000000000000", Status: "done", PermissionProfile: "auto", FinishedAt: now.Add(-time.Hour)},
	}
	panel := renderBackgroundTasksPanel(tasks, 60, st)
	for _, want := range []string{"Background tasks", "1 active / 2 shown", "6b302dae", "running", "9f1a2c3d", "done", "all good"} {
		if !strings.Contains(panel, want) {
			t.Fatalf("background tasks panel missing %q:\n%s", want, panel)
		}
	}
	if strings.Contains(panel, "00000000") {
		t.Fatalf("old finished task should be hidden:\n%s", panel)
	}
	for _, ln := range strings.Split(panel, "\n") {
		if lipgloss.Width(ln) > 60 {
			t.Fatalf("panel line exceeds width 60: %q", ln)
		}
	}
	if renderBackgroundTasksPanel(nil, 60, st) != "" {
		t.Fatal("empty task list should render nothing")
	}
}
