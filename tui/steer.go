package tui

import (
	"fmt"
	"strings"

	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"
)

// submitWhileRunning handles input submitted while a turn is running: plain
// chat is injected into the running turn (mid-turn steering) instead of waiting
// for it to finish. Commands, role switches, pending approvals and shell
// commands still fall back to the post-turn queue.
func (m *model) submitWhileRunning(text string) tea.Cmd {
	m.clearInput()
	if m.pending == nil && m.pendingQ == nil && !m.shellRunning &&
		!strings.HasPrefix(text, "@") &&
		(!strings.HasPrefix(text, "/") || (!strings.HasPrefix(text, "/dev") && !isLocalCommand(text))) {
		atts := m.pendingImages
		if err := m.rt.Agent.Steer(text, atts); err == nil {
			m.pendingImages = nil
			m.messages = append(m.messages, chatMessage{Role: "user", Content: text, Images: atts})
			m.messages = append(m.messages, chatMessage{Role: "system", Content: "Sent to the running turn"})
			return nil
		}
	}
	m.queued = append(m.queued, text)
	m.messages = append(m.messages, chatMessage{
		Role:    "system",
		Content: fmt.Sprintf("Queued (#%d): %s (sent after current task; ctrl+c to interrupt)", len(m.queued), truncateDisplay(text, 80)),
	})
	return nil
}
