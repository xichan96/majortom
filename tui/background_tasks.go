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

// bgTaskPanelState is the interaction state of the background-task panel shown
// below the input box. It is shared by the local model and the remote client so
// both render and navigate identically.
type bgTaskPanelState struct {
	open     bool
	sel      int
	expanded bool
}

// clamp keeps the selection inside the visible task list.
func (p *bgTaskPanelState) clamp(tasks []agent.BackgroundTaskRecord) {
	visible := visibleBackgroundTasks(tasks)
	if p.sel >= len(visible) {
		p.sel = len(visible) - 1
	}
	if p.sel < 0 {
		p.sel = 0
	}
	if len(visible) == 0 {
		p.expanded = false
	}
}

// move shifts the selection by delta, clamped to the visible list.
func (p *bgTaskPanelState) move(tasks []agent.BackgroundTaskRecord, delta int) {
	p.sel += delta
	p.clamp(tasks)
}

// selectedTask returns the task under the cursor, if any.
func (p *bgTaskPanelState) selectedTask(tasks []agent.BackgroundTaskRecord) (agent.BackgroundTaskRecord, bool) {
	visible := visibleBackgroundTasks(tasks)
	if p.sel < 0 || p.sel >= len(visible) {
		return agent.BackgroundTaskRecord{}, false
	}
	return visible[p.sel], true
}

// renderBackgroundTasksPanel renders the compact read-only background task panel
// shown below the input box when the panel is closed.
func renderBackgroundTasksPanel(tasks []agent.BackgroundTaskRecord, width int, s styles.Styles) string {
	return renderBackgroundTasksPanelWithState(tasks, bgTaskPanelState{}, width, s)
}

func renderBackgroundTasksPanelWithState(tasks []agent.BackgroundTaskRecord, st bgTaskPanelState, width int, s styles.Styles) string {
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
	if st.open {
		lines = append(lines, pad+s.Subtle.Render(truncateDisplay("↑/↓ select · enter details · c cancel · esc close", contentWidth)))
	}
	limit := 5
	if st.open {
		limit = 8
	}
	if st.open {
		st.clamp(tasks)
	}
	start := 0
	if st.sel >= limit {
		start = st.sel - limit + 1
	}
	if start+limit > len(visible) {
		start = len(visible) - limit
	}
	if start < 0 {
		start = 0
	}
	for i := start; i < len(visible) && i < start+limit; i++ {
		t := visible[i]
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
		if st.open && i == st.sel {
			marker := lipgloss.NewStyle().Foreground(s.Primary).Bold(true).Render("› ")
			lines = append(lines, pad+marker+style.Render(truncateDisplay(row, contentWidth-4)))
			if st.expanded {
				lines = append(lines, renderBackgroundTaskDetail(t, contentWidth, pad, s)...)
			}
			continue
		}
		lines = append(lines, pad+style.Render(truncateDisplay(row, contentWidth-2)))
	}
	if len(visible) > limit {
		lines = append(lines, pad+s.Subtle.Render(fmt.Sprintf("… %d more", len(visible)-limit)))
	}
	return strings.Join(lines, "\n")
}

// renderBackgroundTaskDetail renders the expanded detail block for the selected
// task: instruction, full output/error and usage counters.
func renderBackgroundTaskDetail(t agent.BackgroundTaskRecord, contentWidth int, pad string, s styles.Styles) []string {
	var out []string
	add := func(style lipgloss.Style, text string) {
		text = strings.TrimSpace(text)
		if text == "" {
			return
		}
		for _, w := range wrapTextWidth(text, contentWidth-8) {
			out = append(out, pad+"    "+style.Render(truncateDisplay(w, contentWidth-6)))
		}
	}
	if ins := strings.TrimSpace(t.Instruction); ins != "" {
		add(s.Subtle, "instruction: "+ins)
	}
	detail := strings.TrimSpace(t.Output)
	if errText := strings.TrimSpace(t.Error); errText != "" {
		if detail != "" {
			detail += "\n"
		}
		detail += "error: " + errText
	}
	if detail == "" {
		detail = "(no output yet)"
	}
	add(s.Muted, detail)
	var usage []string
	if t.TotalTokens > 0 {
		usage = append(usage, fmt.Sprintf("tokens %d", t.TotalTokens))
	}
	if t.ToolCalls > 0 {
		usage = append(usage, fmt.Sprintf("tool calls %d", t.ToolCalls))
	}
	if t.CostUSD > 0 {
		usage = append(usage, fmt.Sprintf("cost $%.4f", t.CostUSD))
	}
	if len(usage) > 0 {
		add(s.Subtle, strings.Join(usage, " · "))
	}
	return out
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
	m.bgPanel.clamp(m.bgTasks)
}

// handleBackgroundTaskKey handles keys while the background task panel is open.
// Unknown keys are ignored by the caller.
func (m *model) handleBackgroundTaskKey(msg tea.KeyMsg) {
	switch msg.String() {
	case "up", "k":
		m.bgPanel.move(m.bgTasks, -1)
		m.refreshBottom()
	case "down", "j":
		m.bgPanel.move(m.bgTasks, 1)
		m.refreshBottom()
	case "enter":
		m.bgPanel.expanded = !m.bgPanel.expanded
		m.refreshBottom()
	case "c":
		if t, ok := m.bgPanel.selectedTask(m.bgTasks); ok && m.rt != nil && (t.Status == "running" || t.Status == "queued") {
			_, _ = m.rt.CancelBackgroundTask(m.rt.ActiveSessionID(), t.ID)
		}
		m.refreshBackgroundTasks()
		m.refreshBottom()
	case "r":
		m.refreshBackgroundTasks()
		m.refreshBottom()
	case "esc", "escape", "q", "ctrl+c":
		m.bgPanel.open = false
		m.bgPanel.expanded = false
		m.refreshBottom()
	}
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
