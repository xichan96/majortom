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

// bgTaskItem is the unified row model for the bottom-left background panel. It
// merges async agent tasks (background_task tool) and Bash background shells
// (Bash run_in_background) so both render and navigate identically.
type bgTaskItem struct {
	ID                string
	Kind              string // "task" | "shell"
	Status            string
	StartedAt         time.Time
	FinishedAt        time.Time
	DurationMS        int64
	PermissionProfile string
	Workspace         string
	Worktree          bool
	Instruction       string
	Command           string
	Output            string
	Error             string
	ExitCode          int
	ToolCalls         int
	TotalTokens       int
	CostUSD           float64
}

func (it bgTaskItem) active() bool {
	return it.Status == "running" || it.Status == "queued"
}

func bgItemsFromTasks(tasks []agent.BackgroundTaskRecord) []bgTaskItem {
	out := make([]bgTaskItem, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, bgTaskItem{
			ID:                t.ID,
			Kind:              "task",
			Status:            t.Status,
			StartedAt:         t.StartedAt,
			FinishedAt:        t.FinishedAt,
			DurationMS:        t.DurationMS,
			PermissionProfile: t.PermissionProfile,
			Workspace:         t.Workspace,
			Worktree:          t.Worktree,
			Instruction:       t.Instruction,
			Output:            t.Output,
			Error:             t.Error,
			ToolCalls:         t.ToolCalls,
			TotalTokens:       t.TotalTokens,
			CostUSD:           t.CostUSD,
		})
	}
	return out
}

func bgItemsFromShells(shells []agent.BackgroundShellInfo) []bgTaskItem {
	out := make([]bgTaskItem, 0, len(shells))
	for _, sh := range shells {
		out = append(out, bgTaskItem{
			ID:         sh.ID,
			Kind:       "shell",
			Status:     sh.Status,
			StartedAt:  sh.StartedAt,
			FinishedAt: sh.FinishedAt,
			DurationMS: sh.DurationMS,
			Command:    sh.Command,
			Output:     sh.Output,
			Error:      sh.Error,
			ExitCode:   sh.ExitCode,
		})
	}
	return out
}

func combineBgItems(tasks []agent.BackgroundTaskRecord, shells []agent.BackgroundShellInfo) []bgTaskItem {
	items := bgItemsFromTasks(tasks)
	items = append(items, bgItemsFromShells(shells)...)
	return items
}

func hasActiveBgItems(items []bgTaskItem) bool {
	for _, it := range items {
		if it.active() {
			return true
		}
	}
	return false
}

// visibleBgItems keeps only active items so the panel below the input
// disappears as soon as nothing is running or queued.
func visibleBgItems(items []bgTaskItem) []bgTaskItem {
	out := make([]bgTaskItem, 0, len(items))
	for _, it := range items {
		if it.active() {
			out = append(out, it)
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
	case "failed", "timeout", "timed_out":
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
func (p *bgTaskPanelState) clamp(items []bgTaskItem) {
	visible := visibleBgItems(items)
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
func (p *bgTaskPanelState) move(items []bgTaskItem, delta int) {
	p.sel += delta
	p.clamp(items)
}

// selected returns the item under the cursor, if any.
func (p *bgTaskPanelState) selected(items []bgTaskItem) (bgTaskItem, bool) {
	visible := visibleBgItems(items)
	if p.sel < 0 || p.sel >= len(visible) {
		return bgTaskItem{}, false
	}
	return visible[p.sel], true
}

// renderBackgroundTasksPanel renders the compact read-only background task panel
// shown below the input box when the panel is closed.
func renderBackgroundTasksPanel(tasks []agent.BackgroundTaskRecord, width int, s styles.Styles) string {
	return renderBackgroundTasksPanelWithItems(tasks, nil, bgTaskPanelState{}, width, s)
}

func renderBackgroundTasksPanelWithState(tasks []agent.BackgroundTaskRecord, st bgTaskPanelState, width int, s styles.Styles) string {
	return renderBackgroundTasksPanelWithItems(tasks, nil, st, width, s)
}

func renderBackgroundTasksPanelWithItems(tasks []agent.BackgroundTaskRecord, shells []agent.BackgroundShellInfo, st bgTaskPanelState, width int, s styles.Styles) string {
	items := combineBgItems(tasks, shells)
	visible := visibleBgItems(items)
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
	for _, it := range visible {
		if it.active() {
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
		st.clamp(items)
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
		it := visible[i]
		mark, style := bgTaskStatusMark(it.Status)
		id := it.ID
		if len(id) > 8 {
			id = id[:8]
		}
		dur := it.DurationMS
		if it.active() && !it.StartedAt.IsZero() {
			dur = time.Since(it.StartedAt).Milliseconds()
		}
		var meta string
		if it.Kind == "shell" {
			meta = fmt.Sprintf("shell %s %-9s", id, it.Status)
			if dur > 0 {
				meta += " " + (time.Duration(dur) * time.Millisecond).Round(100*time.Millisecond).String()
			}
			if cmd := strings.TrimSpace(it.Command); cmd != "" {
				meta += " · " + clipTaskLine(cmd, 60)
			}
		} else {
			meta = fmt.Sprintf("%s %-9s", id, it.Status)
			if dur > 0 {
				meta += " " + (time.Duration(dur) * time.Millisecond).Round(100*time.Millisecond).String()
			}
			if it.PermissionProfile != "" {
				meta += " · " + it.PermissionProfile
			}
			if ws := strings.TrimSpace(it.Workspace); ws != "" {
				meta += " · " + filepath.Base(ws)
			}
			if it.Worktree {
				meta += " · worktree"
			}
			preview := strings.TrimSpace(it.Error)
			if preview == "" {
				preview = strings.TrimSpace(it.Output)
			}
			if preview != "" {
				meta += " · " + strings.ReplaceAll(clipTaskLine(preview, 60), "\n", " ")
			}
		}
		row := mark + " " + meta
		if st.open && i == st.sel {
			marker := lipgloss.NewStyle().Foreground(s.Primary).Bold(true).Render("› ")
			lines = append(lines, pad+marker+style.Render(truncateDisplay(row, contentWidth-4)))
			if st.expanded {
				lines = append(lines, renderBgItemDetail(it, contentWidth, pad, s)...)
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

// renderBgItemDetail renders the expanded detail block for the selected item:
// instruction/command, full output/error and usage counters.
func renderBgItemDetail(it bgTaskItem, contentWidth int, pad string, s styles.Styles) []string {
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
	if ins := strings.TrimSpace(it.Instruction); ins != "" {
		add(s.Subtle, "instruction: "+ins)
	}
	if cmd := strings.TrimSpace(it.Command); cmd != "" {
		add(s.Subtle, "command: "+cmd)
	}
	detail := strings.TrimSpace(it.Output)
	if errText := strings.TrimSpace(it.Error); errText != "" {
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
	if it.Kind == "shell" && it.ExitCode != 0 {
		usage = append(usage, fmt.Sprintf("exit code %d", it.ExitCode))
	}
	if it.TotalTokens > 0 {
		usage = append(usage, fmt.Sprintf("tokens %d", it.TotalTokens))
	}
	if it.ToolCalls > 0 {
		usage = append(usage, fmt.Sprintf("tool calls %d", it.ToolCalls))
	}
	if it.CostUSD > 0 {
		usage = append(usage, fmt.Sprintf("cost $%.4f", it.CostUSD))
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

func (m *model) bgItems() []bgTaskItem {
	if m == nil {
		return nil
	}
	return combineBgItems(m.bgTasks, m.bgShells)
}

func (m *model) refreshBackgroundTasks() {
	if m == nil || m.rt == nil {
		return
	}
	sessionID := m.rt.ActiveSessionID()
	m.bgTasks = m.rt.BackgroundTasks(sessionID, "")
	m.bgShells = m.rt.BackgroundShells(sessionID)
	m.bgPanel.clamp(m.bgItems())
}

// handleBackgroundTaskKey handles keys while the background task panel is open.
// Unknown keys are ignored by the caller.
func (m *model) handleBackgroundTaskKey(msg tea.KeyMsg) {
	items := m.bgItems()
	switch msg.String() {
	case "up", "k":
		m.bgPanel.move(items, -1)
		m.refreshBottom()
	case "down", "j":
		m.bgPanel.move(items, 1)
		m.refreshBottom()
	case "enter":
		m.bgPanel.expanded = !m.bgPanel.expanded
		m.refreshBottom()
	case "c":
		if it, ok := m.bgPanel.selected(items); ok && m.rt != nil && it.active() {
			if it.Kind == "shell" {
				_ = m.rt.CancelBackgroundShell(m.rt.ActiveSessionID(), it.ID)
			} else {
				_, _ = m.rt.CancelBackgroundTask(m.rt.ActiveSessionID(), it.ID)
			}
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
	if m == nil || m.bgTickScheduled || !hasActiveBgItems(m.bgItems()) {
		return nil
	}
	m.bgTickScheduled = true
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return bgTasksTickMsg{} })
}

func (m *remoteModel) bgItems() []bgTaskItem {
	if m == nil {
		return nil
	}
	return combineBgItems(m.bgTasks, m.bgShells)
}

func (m *remoteModel) requestBackgroundTasks() {
	if m == nil || m.conn == nil {
		return
	}
	m.writeJSON(map[string]any{"type": "background_tasks_list"})
}

func (m *remoteModel) backgroundTasksTick() tea.Cmd {
	if m == nil || m.bgTickScheduled || !hasActiveBgItems(m.bgItems()) {
		return nil
	}
	m.bgTickScheduled = true
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return bgTasksTickMsg{} })
}
