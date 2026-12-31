package tui

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/xichan96/majortom/internal/pkg/charmbracelet/lipgloss"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/tui/styles"
)

// applyPlanEvent stores the goal snapshot carried by a remote "plan" event.
func (m *remoteModel) applyPlanEvent(raw any) {
	if raw == nil {
		return
	}
	var goal agent.GoalState
	if b, err := json.Marshal(raw); err == nil && json.Unmarshal(b, &goal) == nil {
		m.goal = &goal
	}
}

// applyTodoEvent stores the task list carried by a remote "todo" event. A
// payload that cannot be decoded leaves the previous list untouched.
func (m *remoteModel) applyTodoEvent(raw any) {
	if raw == nil {
		return
	}
	var state agent.TodoState
	if b, err := json.Marshal(raw); err == nil && json.Unmarshal(b, &state) == nil {
		m.todo = &state
	}
}

// applyReadyGoal restores the goal snapshot carried by a remote "ready" event;
// a missing payload clears it.
func (m *remoteModel) applyReadyGoal(raw any) {
	if raw == nil {
		m.goal = nil
		return
	}
	m.applyPlanEvent(raw)
}

// applyReadyTodo restores the persisted checklist carried by a remote "ready"
// snapshot; a missing payload clears the panel (docs/designs/harness-borrowing.md §3.9).
func (m *remoteModel) applyReadyTodo(raw any) {
	if raw == nil {
		m.todo = nil
		return
	}
	m.applyTodoEvent(raw)
}

// todoHasOpenTasks reports whether the checklist still has work to show; a list
// whose tasks are all completed or cancelled is hidden from the panel.
func todoHasOpenTasks(state agent.TodoState) bool {
	for _, t := range state.Tasks {
		if t.State != "completed" && t.State != "cancelled" {
			return true
		}
	}
	return false
}

// renderTodoPanel renders the session's task list as a compact checklist panel.
// It is shown while the list has at least one pending or in-progress task and
// disappears once everything is completed or cancelled.
func renderTodoPanel(state agent.TodoState, width int, s styles.Styles) string {
	if len(state.Tasks) == 0 {
		return ""
	}
	contentWidth := width - 4
	if contentWidth > 88 {
		contentWidth = 88
	}
	if contentWidth < 20 {
		contentWidth = 20
	}
	pad := "  "
	rule := pad + s.Subtle.Render(strings.Repeat("─", contentWidth))
	done := 0
	for _, t := range state.Tasks {
		if t.State == "completed" || t.State == "cancelled" {
			done++
		}
	}
	header := pad + s.Dialog.Title.Render("Todo") + s.Subtle.Render(fmt.Sprintf("  %d/%d", done, len(state.Tasks)))
	lines := []string{rule, header}
	for _, t := range state.Tasks {
		mark, style := todoTaskMark(t.State, s)
		text := t.Content
		if t.State == "in_progress" && t.ActiveForm != "" && t.ActiveForm != t.Content {
			text = t.ActiveForm
		}
		lines = append(lines, pad+mark+" "+style.Render(truncateDisplay(text, contentWidth-4)))
	}
	lines = append(lines, rule)
	return strings.Join(lines, "\n")
}

func todoTaskMark(state string, s styles.Styles) (string, lipgloss.Style) {
	switch state {
	case "completed":
		return lipgloss.NewStyle().Foreground(s.Success).Render("✓"), s.Muted
	case "in_progress":
		return lipgloss.NewStyle().Foreground(s.Primary).Bold(true).Render("↻"), lipgloss.NewStyle().Foreground(s.Primary)
	case "cancelled":
		return s.Muted.Render("×"), s.Muted
	default:
		return s.Subtle.Render("○"), s.Muted
	}
}
