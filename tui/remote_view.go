package tui

import (
	"strings"
	"time"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/lipgloss"
)

func (m *remoteModel) View() string {
	if m.intro.active {
		return m.introView()
	}
	var parts []string
	if hint := m.remoteThinkingHint(); hint != "" {
		parts = append(parts, hint)
	}
	if m.stream.Len() > 0 {
		txt := strings.TrimSpace(m.stream.String())
		parts = append(parts, trimRenderedLines(lipgloss.NewStyle().PaddingLeft(2).Width(max(20, m.width-4)).Render(txt)))
	}
	if m.approval != nil {
		parts = append(parts, renderApproval(pendingApproval{req: m.approval.req, selected: m.approval.selected, showDetail: m.approval.showDetail}, m.width, m.stylesVal()))
	}
	if m.question != nil && m.question.idx < len(m.question.items) {
		parts = append(parts, renderQuestionPanel(pendingQuestionState{
			req:      agent.QuestionRequest{Questions: m.question.items},
			idx:      m.question.idx,
			selected: m.question.selected,
			checked:  m.question.checked,
		}, m.width, m.stylesVal()))
	}
	if m.picker != nil {
		parts = append(parts, renderSessionPicker(*m.picker, m.width, m.stylesVal()))
	}
	if m.search != nil {
		parts = append(parts, renderSessionSearch(*m.search, m.width, m.stylesVal()))
	}
	if m.modelPicker != nil {
		parts = append(parts, renderModelPicker(*m.modelPicker, m.width, m.stylesVal()))
	}
	if m.showShortcuts {
		parts = append(parts, renderShortcutOverlay(m.width, m.stylesVal()))
	}
	if m.goal != nil && m.goal.Goal != "" && (m.goal.Status == "awaiting_approval" || m.goal.Status == "blocked" || m.goal.Status == "planning") {
		parts = append(parts, renderPlanPanel(*m.goal, m.width, m.stylesVal()))
	}
	if m.todo != nil && todoHasOpenTasks(*m.todo) {
		parts = append(parts, renderTodoPanel(*m.todo, m.width, m.stylesVal()))
	}
	if m.agentsOpen {
		parts = append(parts, renderAgentsPanel(m.agentsTasks, m.agentsSel, m.agentsExpanded, m.width, m.stylesVal()))
	}
	var elapsed time.Duration
	if m.thinking && !m.turnStart.IsZero() {
		elapsed = time.Since(m.turnStart)
	}
	spin := ""
	if m.thinking && m.question == nil {
		mode := dotMatrixThinking
		if m.approval != nil {
			mode = dotMatrixApproval
		} else if strings.HasPrefix(strings.TrimSpace(m.statusText), "Running ") {
			mode = dotMatrixPending
		}
		spin = renderDotMatrix(mode, dotMatrixPhaseAt(elapsed, dotMatrixPeriodFor(mode)), renderStyles)
	}
	parts = append(parts, RenderInputArea(InputAreaOptions{
		Width:            m.width,
		InputView:        m.input.View(),
		Suggestions:      m.input.SuggestionList(),
		SuggestionIdx:    m.input.SuggestionIdx,
		Provider:         m.provider,
		Model:            m.model,
		DataDir:          m.dataDir,
		Role:             m.role,
		ApprovalMode:     m.mode,
		Permission:       m.permission,
		PermissionPreset: m.permissionPreset,
		Cwd:              m.cwd,
		Branch:           m.branch,
		PromptTokens:     m.promptTok,
		CompletionTokens: m.completion,
		ContextTokens:    m.ctxTokens,
		ContextWindow:    m.ctxWindow,
		Reasoning:        m.reasoning,
		CostUSD:          m.costUSD,
		PlanMode:         m.planMode,
		Goal:             m.goal,
		Working:          m.thinking && m.question == nil,
		Spinner:          spin,
		StatusText:       m.statusText,
		Elapsed:          elapsed,
	}, renderStyles))
	if panel := renderBackgroundTasksPanelWithItems(m.bgTasks, m.bgShells, m.bgPanel, m.width, renderStyles); panel != "" {
		parts = append(parts, panel)
	}
	return strings.Join(parts, "\n")
}
