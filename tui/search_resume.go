package tui

import (
	"fmt"

	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"

	"github.com/xichan96/majortom/internal/app/agent"
)

// resumeSession switches the local runtime to a saved session and repaints the transcript.
// It is shared by the /resume picker and the /search panel so both restore a session the
// same way.
func (m *model) resumeSession(id string) {
	if m.rt == nil {
		return
	}
	data, err := m.rt.ResumeSession(id)
	if err != nil {
		m.messages = append(m.messages, chatMessage{Role: "error", Content: err.Error()})
		return
	}
	m.applyResumedSession(data)
}

// applyResumedSession repaints the transcript from a resumed session.
func (m *model) applyResumedSession(data agent.SessionData) {
	restored := messagesFromHistory(data.Messages)
	for i := range restored {
		if restored[i].Role == "tool" {
			restored[i].Expanded = m.expandTools
		}
	}
	m.messages = append([]chatMessage{welcomeMessageFor(m.rt, m.approvalMode())}, restored...)
	m.messages = append(m.messages, chatMessage{Role: "system", Content: fmt.Sprintf("Resumed session %s (%d messages)", data.ID, len(data.Messages))})
	if m.rt != nil && m.rt.Goal != nil {
		m.goal = m.rt.Goal.Snapshot()
	}
	m.printed = 0
	m.pendingClear = true
}

// searchResumedMsg carries the result of resuming a session picked from the /search panel.
type searchResumedMsg struct {
	data agent.SessionData
	err  error
}

// resumeSessionCmd resumes a session from a bubbletea command, so the /search panel can close
// before the session loads.
func (m *model) resumeSessionCmd(id string) tea.Cmd {
	rt := m.rt
	return func() tea.Msg {
		if rt == nil {
			return searchResumedMsg{err: fmt.Errorf("runtime not initialized")}
		}
		data, err := rt.ResumeSession(id)
		return searchResumedMsg{data: data, err: err}
	}
}

// applySearchResume repaints the transcript after a session picked from /search was resumed.
func (m *model) applySearchResume(msg searchResumedMsg) {
	if msg.err != nil {
		m.messages = append(m.messages, chatMessage{Role: "error", Content: msg.err.Error()})
		return
	}
	m.applyResumedSession(msg.data)
}
