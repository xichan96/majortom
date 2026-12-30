package tui

import (
	"fmt"
	"strings"

	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/tui/styles"
)

func (m *remoteModel) cycleApprovalMode() {
	next := string(agent.ApprovalAuto)
	if strings.EqualFold(m.mode, string(agent.ApprovalAuto)) {
		next = string(agent.ApprovalManual)
	}
	m.mode = next
	m.writeJSON(map[string]any{"type": "set_mode", "mode": next})
	_ = m.emit(chatMessage{Role: "system", Content: fmt.Sprintf("Approval mode switched: %s (shift+tab to cycle)", next)})
}

func (m *remoteModel) handleThemeCommand(t string) tea.Cmd {
	_, rest := agent.SplitSlashCommand(t)
	if strings.TrimSpace(rest) == "" {
		return m.emit(chatMessage{Role: "system", Content: fmt.Sprintf("Current theme: %s (available: %s)", styles.ThemeName(), strings.Join(styles.ThemeNames(), " / "))})
	}
	if err := applyTheme(rest); err != nil {
		return m.emit(chatMessage{Role: "error", Content: err.Error()})
	}
	// 需要刷新所有已打印历史：清屏后按新主题重绘
	m.transcript = append(m.transcript, chatMessage{Role: "system", Content: "Theme switched: " + styles.ThemeName()})
	return m.repaint()
}
