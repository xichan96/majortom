package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/xichan96/majortom/internal/app/agent"
	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"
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

func TestBackgroundTasksPanelInteractive(t *testing.T) {
	st := stylesFromDefault()
	now := time.Now()
	tasks := []agent.BackgroundTaskRecord{
		{ID: "aaaa1111bbbb2222", Status: "running", PermissionProfile: "auto", Workspace: "/repo/app", StartedAt: now.Add(-2 * time.Second), Instruction: "run the test suite", Output: "line one\nline two"},
		{ID: "cccc3333dddd4444", Status: "done", PermissionProfile: "readonly", DurationMS: 3200, FinishedAt: now, Output: "all good", TotalTokens: 1200, ToolCalls: 3, CostUSD: 0.0123},
	}
	// 关闭状态保持紧凑只读列表。
	closed := renderBackgroundTasksPanelWithState(tasks, bgTaskPanelState{}, 70, st)
	if strings.Contains(closed, "↑/↓ select") || strings.Contains(closed, "›") {
		t.Fatalf("closed panel should be read-only:\n%s", closed)
	}
	// 打开状态显示操作提示、选中标记与详情。
	open := renderBackgroundTasksPanelWithState(tasks, bgTaskPanelState{open: true, sel: 0, expanded: true}, 70, st)
	for _, want := range []string{"↑/↓ select", "enter details", "esc close", "›", "run the test suite", "line one", "line two"} {
		if !strings.Contains(open, want) {
			t.Fatalf("open panel missing %q:\n%s", want, open)
		}
	}
	for _, ln := range strings.Split(open, "\n") {
		if lipgloss.Width(ln) > 70 {
			t.Fatalf("open panel line exceeds width 70: %q", ln)
		}
	}
	// 选中第二项时详情跟随切换。
	second := renderBackgroundTasksPanelWithState(tasks, bgTaskPanelState{open: true, sel: 1, expanded: true}, 70, st)
	for _, want := range []string{"cccc3333", "tokens 1200", "tool calls 3", "cost $0.0123"} {
		if !strings.Contains(second, want) {
			t.Fatalf("second selection missing %q:\n%s", want, second)
		}
	}
}

func TestBackgroundTaskPanelKeys(t *testing.T) {
	now := time.Now()
	rt := newSteerTestRuntime(t, "http://127.0.0.1:1/v1")
	m := newModel(context.Background(), rt, make(chan approvalReq), false)
	m.width, m.height = 80, 24
	m.bgTasks = []agent.BackgroundTaskRecord{
		{ID: "t1", Status: "running", StartedAt: now},
		{ID: "t2", Status: "done", FinishedAt: now},
	}
	m.bgPanel = bgTaskPanelState{open: true}

	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.bgPanel.sel != 1 {
		t.Fatalf("sel after down = %d, want 1", m.bgPanel.sel)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if m.bgPanel.sel != 0 {
		t.Fatalf("sel after up = %d, want 0", m.bgPanel.sel)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.bgPanel.expanded {
		t.Fatal("enter should expand the selected task")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	if m.bgPanel.open || m.bgPanel.expanded {
		t.Fatalf("q should close the panel: %+v", m.bgPanel)
	}
}

func TestBackgroundTaskPanelStateNavigation(t *testing.T) {
	now := time.Now()
	tasks := []agent.BackgroundTaskRecord{
		{ID: "t1", Status: "running", StartedAt: now},
		{ID: "t2", Status: "done", FinishedAt: now},
	}
	var st bgTaskPanelState
	st.move(tasks, 1)
	if st.sel != 1 {
		t.Fatalf("sel = %d, want 1", st.sel)
	}
	st.move(tasks, 5) // 越界钳制
	if st.sel != 1 {
		t.Fatalf("sel = %d, want 1 after clamp", st.sel)
	}
	st.move(tasks, -5)
	if st.sel != 0 {
		t.Fatalf("sel = %d, want 0 after clamp", st.sel)
	}
	it, ok := st.selectedTask(tasks)
	if !ok || it.ID != "t1" {
		t.Fatalf("selectedTask = %+v ok=%v, want t1", it, ok)
	}
	st.sel = 9
	st.clamp(tasks)
	if st.sel != 1 {
		t.Fatalf("clamp sel = %d, want 1", st.sel)
	}
	st.clamp(nil)
	if st.sel != 0 || st.expanded {
		t.Fatalf("clamp on empty list = %+v", st)
	}
}
