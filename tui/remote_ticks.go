package tui

import (
	"time"

	"github.com/xichan96/majortom/internal/app/agent"
	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"
)

// Periodic ticks and out-of-band replies for the remote TUI client. They live
// apart from remote.go's message pump so the pump stays readable.

func (m *remoteModel) remoteAgentsTick() tea.Cmd {
	return tea.Tick(400*time.Millisecond, func(time.Time) tea.Msg { return agentsTickMsg{} })
}

func (m *remoteModel) spinnerTick() tea.Cmd {
	return tea.Tick(dotMatrixTickInterval, func(time.Time) tea.Msg { return remoteTickMsg{} })
}

type remoteTickMsg struct{}

func (m *remoteModel) sendApproval(dec agent.ApprovalDecision) tea.Cmd {
	if m.approval == nil {
		return nil
	}
	m.writeJSON(map[string]any{"type": "approval_response", "request_id": m.approval.id, "decision": dec})
	m.approval = nil
	return nil
}
