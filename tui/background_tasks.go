package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/lipgloss"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/tui/styles"
)

type bgTasksTickMsg struct{}

const bgTaskRecentWindow = 5 * time.Minute

func hasActiveBackgroundTasks(tasks []agent.BackgroundTaskRecord) bool {
	for _, t := range tasks {
		if t.Status == "running" || t.Status == "queued" {
			return true
		}
	}
	return false
}

// visibleBackgroundTasks keeps active tasks plus recently finished ones so the
// panel below the input stays compact and disappears when nothing is happening.
func visibleBackgroundTasks(tasks []agent.BackgroundTaskRecord) []agent.BackgroundTaskRecord {
	now := time.Now()
	out := make([]agent.BackgroundTaskRecord, 0, len(tasks))
	for _, t := range tasks {
		if t.Status == "running" || t.Status == "queued" {
			out = append(out, t)
			continue
		}
		if !t.FinishedAt.IsZero() && now.Sub(t.FinishedAt) <= bgTaskRecentWindow {
			out = append(out, t)
		}
	}
	return out
}

func bgTaskStatusMark(status string) (string, lipgloss.Style) {
	switch status {
	case "running":
		return "↻", lipgloss.NewStyle().Foreground(renderStyles.Primary).Bold(true)
	case "queued":
		return "○", lipgloss.NewStyle().Foreground(renderStyles.Warning)
	case "done":
		return "✓", lipgloss.NewStyle().Foreground(renderStyles.Success)
	case "failed", "timeout":
		return "✗", lipgloss.NewStyle().Foreground(renderStyles.Error)
	default:
		return "×", renderStyles.Muted
	}
}

// renderBackgroundTasksPanel renders the compact background task panel shown
// below the input box (Claude Code style).
func renderBackgroundTasksPanel(tasks []agent.BackgroundTaskRecord, width int, s styles.Styles) string {
	visible := visibleBackgroundTasks(tasks)
	if len(visible) == 0 {
		return ""
	}
	contentWidth := width - 4
	if contentWidth > 92 {
		contentWidth = 92
	}
	if contentWidth < 20 {
		contentWidth = 20
	}
	pad := "  "
	active := 0
	for _, t := range visible {
		if t.Status == "running" || t.Status == "queued" {
			active++
		}
	}
	icon := lipgloss.NewStyle().Foreground(s.Primary).Bold(true).Render("●")
	header := pad + icon + " " + s.Dialog.Title.Render("Background tasks") +
		s.Subtle.Render(fmt.Sprintf("  %d active / %d shown", active, len(visible)))
	lines := []string{header}
	const limit = 5
	for i, t := range visible {
		if i >= limit {
			lines = append(lines, pad+s.Subtle.Render(fmt.Sprintf("… %d more", len(visible)-limit)))
			break
		}
		mark, style := bgTaskStatusMark(t.Status)
		id := t.ID
		if len(id) > 8 {
			id = id[:8]
		}
		dur := t.DurationMS
		if (t.Status == "running" || t.Status == "queued") && !t.StartedAt.IsZero() {
			dur = time.Since(t.StartedAt).Milliseconds()
		}
		meta := fmt.Sprintf("%s %-9s", id, t.Status)
		if dur > 0 {
			meta += " " + (time.Duration(dur) * time.Millisecond).Round(100*time.Millisecond).String()
		}
		if t.PermissionProfile != "" {
			meta += " · " + t.PermissionProfile
		}
		if ws := strings.TrimSpace(t.Workspace); ws != "" {
			meta += " · " + filepath.Base(ws)
		}
		if t.Worktree {
			meta += " · worktree"
		}
		preview := strings.TrimSpace(t.Error)
		if preview == "" {
			preview = strings.TrimSpace(t.Output)
		}
		if preview != "" {
			meta += " · " + strings.ReplaceAll(clipTaskLine(preview, 60), "\n", " ")
		}
		row := mark + " " + meta
		lines = append(lines, pad+style.Render(truncateDisplay(row, contentWidth-2)))
	}
	return strings.Join(lines, "\n")
}

func clipTaskLine(s string, max int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= max {
		return string(r)
	}
	return string(r[:max]) + "…"
}

func (m *model) refreshBackgroundTasks() {
	if m == nil || m.rt == nil {
		return
	}
	m.bgTasks = m.rt.BackgroundTasks(m.rt.ActiveSessionID(), "")
}

func (m *model) backgroundTasksTick() tea.Cmd {
	if m == nil || m.bgTickScheduled || !hasActiveBackgroundTasks(m.bgTasks) {
		return nil
	}
	m.bgTickScheduled = true
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return bgTasksTickMsg{} })
}

func (m *remoteModel) requestBackgroundTasks() {
	if m == nil || m.conn == nil {
		return
	}
	m.writeJSON(map[string]any{"type": "background_tasks_list"})
}

func (m *remoteModel) backgroundTasksTick() tea.Cmd {
	if m == nil || m.bgTickScheduled || !hasActiveBackgroundTasks(m.bgTasks) {
		return nil
	}
	m.bgTickScheduled = true
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return bgTasksTickMsg{} })
}
