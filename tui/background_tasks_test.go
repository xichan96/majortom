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
	for _, want := range []string{"Background tasks", "1 active / 1 shown", "6b302dae", "running"} {
		if !strings.Contains(panel, want) {
			t.Fatalf("background tasks panel missing %q:\n%s", want, panel)
		}
	}
	for _, hidden := range []string{"9f1a2c3d", "all good", "00000000"} {
		if strings.Contains(panel, hidden) {
			t.Fatalf("finished task %q should be hidden:\n%s", hidden, panel)
		}
	}
	if renderBackgroundTasksPanel([]agent.BackgroundTaskRecord{{ID: "done1", Status: "done", FinishedAt: time.Now()}}, 60, st) != "" {
		t.Fatal("only finished tasks should render nothing")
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
		{ID: "cccc3333dddd4444", Status: "queued", PermissionProfile: "readonly", StartedAt: now, Output: "all good", TotalTokens: 1200, ToolCalls: 3, CostUSD: 0.0123},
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
		{ID: "t2", Status: "queued", StartedAt: now},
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

func TestBackgroundShellPanelInView(t *testing.T) {
	rt := newSteerTestRuntime(t, "http://127.0.0.1:1/v1")
	m := newModel(context.Background(), rt, make(chan approvalReq), false)
	m.width, m.height = 80, 24
	now := time.Now()
	m.bgShells = []agent.BackgroundShellInfo{
		{ID: "b05f13d8-4192-4348-ae8f-e0002fda5122", Command: "sleep 10 && echo hello", Status: "running", StartedAt: now},
	}
	view := m.View()
	for _, want := range []string{"Background tasks", "1 active / 1 shown", "shell b05f13d8", "running", "sleep 10 && echo hello"} {
		if !strings.Contains(view, want) {
			t.Fatalf("view missing %q:\n%s", want, view)
		}
	}
}

func TestBackgroundTaskPanelStateNavigation(t *testing.T) {
	now := time.Now()
	tasks := []agent.BackgroundTaskRecord{
		{ID: "t1", Status: "running", StartedAt: now},
		{ID: "t2", Status: "done", FinishedAt: now},
	}
	tasks = []agent.BackgroundTaskRecord{
		{ID: "t1", Status: "running", StartedAt: now},
		{ID: "t2", Status: "queued", StartedAt: now},
	}
	items := bgItemsFromTasks(tasks)
	var st bgTaskPanelState
	st.move(items, 1)
	if st.sel != 1 {
		t.Fatalf("sel = %d, want 1", st.sel)
	}
	st.move(items, 5) // 越界钳制
	if st.sel != 1 {
		t.Fatalf("sel = %d, want 1 after clamp", st.sel)
	}
	st.move(items, -5)
	if st.sel != 0 {
		t.Fatalf("sel = %d, want 0 after clamp", st.sel)
	}
	it, ok := st.selected(items)
	if !ok || it.ID != "t1" {
		t.Fatalf("selected = %+v ok=%v, want t1", it, ok)
	}
	st.sel = 9
	st.clamp(items)
	if st.sel != 1 {
		t.Fatalf("clamp sel = %d, want 1", st.sel)
	}
	st.clamp(nil)
	if st.sel != 0 || st.expanded {
		t.Fatalf("clamp on empty list = %+v", st)
	}
}

func TestRenderBackgroundShellsInPanel(t *testing.T) {
	st := stylesFromDefault()
	now := time.Now()
	shells := []agent.BackgroundShellInfo{
		{ID: "b05f13d8-4192-4348-ae8f-e0002fda5122", Command: "sleep 10 && echo hello", Status: "running", StartedAt: now.Add(-2 * time.Second)},
		{ID: "deadbeef-1111-2222-3333-444455556666", Command: "make test", Status: "running", StartedAt: now, Output: "FAIL"},
	}
	closed := renderBackgroundTasksPanelWithItems(nil, shells, bgTaskPanelState{}, 70, st)
	for _, want := range []string{"Background tasks", "2 active / 2 shown", "shell b05f13d8", "running", "sleep 10 && echo hello", "shell deadbeef", "make test"} {
		if !strings.Contains(closed, want) {
			t.Fatalf("shell panel missing %q:\n%s", want, closed)
		}
	}
	open := renderBackgroundTasksPanelWithItems(nil, shells, bgTaskPanelState{open: true, sel: 1, expanded: true}, 70, st)
	for _, want := range []string{"›", "command: make test", "FAIL"} {
		if !strings.Contains(open, want) {
			t.Fatalf("expanded shell detail missing %q:\n%s", want, open)
		}
	}
	finished := []agent.BackgroundShellInfo{{ID: "deadbeef", Command: "make test", Status: "done", DurationMS: 1500, FinishedAt: now, Output: "ok"}}
	if got := renderBackgroundTasksPanelWithItems(nil, finished, bgTaskPanelState{}, 70, st); got != "" {
		t.Fatalf("only finished shells should render nothing:\n%s", got)
	}
	// Shells and agent tasks share one ordered list: tasks first, then shells.
	mixed := renderBackgroundTasksPanelWithItems([]agent.BackgroundTaskRecord{{ID: "aaaa1111", Status: "running", StartedAt: now}}, shells[:1], bgTaskPanelState{}, 70, st)
	if !strings.Contains(mixed, "2 active / 2 shown") {
		t.Fatalf("mixed panel should count both kinds:\n%s", mixed)
	}
	if strings.Index(mixed, "aaaa1111") > strings.Index(mixed, "shell b05f13d8") {
		t.Fatalf("tasks should precede shells:\n%s", mixed)
	}
}
