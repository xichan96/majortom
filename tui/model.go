package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/atotto/clipboard"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbles/textarea"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbles/viewport"
	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/glamour"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/lipgloss"
	"github.com/xichan96/majortom/tui/styles"
)

const (
	defaultViewportWidth  = 80
	defaultViewportHeight = 18
)

type opEventMsg struct {
	ev agent.Event
}

type opDoneMsg struct {
	err error
}

type agentsTickMsg struct{}

type shellDoneMsg struct {
	command string
	output  string
	isErr   bool
}

func (m *model) agentsTick() tea.Cmd {
	return tea.Tick(400*time.Millisecond, func(time.Time) tea.Msg { return agentsTickMsg{} })
}

func (m *model) refreshAgents() {
	if m.rt.Toolbox != nil && m.rt.Toolbox.Subagents != nil {
		m.agentsTasks = m.rt.Toolbox.Subagents.Snapshot()
	} else {
		m.agentsTasks = nil
	}
	if m.agentsSel >= len(m.agentsTasks) {
		m.agentsSel = len(m.agentsTasks) - 1
	}
	if m.agentsSel < 0 {
		m.agentsSel = 0
	}
}

type approvalAskMsg struct {
	ar approvalReq
}

type pendingApproval struct {
	req        agent.ApprovalRequest
	resp       chan agent.ApprovalDecision
	selected   int
	showDetail bool
}

type model struct {
	rt             *agent.Runtime
	ctx            context.Context
	width          int
	height         int
	viewport       viewport.Model
	input          InputModel
	renderer       *glamour.TermRenderer
	messages       []chatMessage
	styles         styles.Styles
	thinking       bool
	running        bool
	turnCancel     context.CancelFunc
	send           func(tea.Msg)
	approvalCh     chan approvalReq
	autoApprove    bool
	pending        *pendingApproval
	mouseEnabled   bool
	picker         *sessionPicker
	printed        int
	statusText     string
	ctrlCAt        time.Time
	queued         []string
	questionCh     chan questionReq
	pendingQ       *pendingQuestionState
	pendingImages  []agent.Attachment
	streamText     strings.Builder
	pendingClear   bool
	turnStart      time.Time
	showShortcuts  bool
	expandTools    bool
	modelPicker    *modelPicker
	goal           *agent.GoalState
	agentsOpen     bool
	agentsTasks    []agent.SubagentInfo
	agentsSel      int
	agentsExpanded bool
	shellRunning   bool
}

// sessionPicker is the interactive session picker state used by /resume.
type sessionPicker struct {
	sessions  []agent.SessionMeta
	selected  int
	currentID string
	query     string
}

func (p *sessionPicker) visible() []agent.SessionMeta {
	if strings.TrimSpace(p.query) == "" {
		return p.sessions
	}
	return FuzzyFilter(p.sessions, p.query, func(sm agent.SessionMeta) string {
		return sm.ID + " " + sm.Preview + fmt.Sprintf(" %d", sm.Turns)
	})
}

func (p *sessionPicker) clamp() {
	n := len(p.visible())
	if n == 0 {
		p.selected = 0
		return
	}
	if p.selected < 0 {
		p.selected = 0
	}
	if p.selected >= n {
		p.selected = n - 1
	}
}

func (p *sessionPicker) selectedSession() (agent.SessionMeta, bool) {
	v := p.visible()
	if p.selected < 0 || p.selected >= len(v) {
		return agent.SessionMeta{}, false
	}
	return v[p.selected], true
}

// modelPicker is the searchable model picker used by /model.
type modelPicker struct {
	models          []agent.ModelInfo
	selected        int
	query           string
	currentProvider string
	currentModel    string
}

func (p *modelPicker) visible() []agent.ModelInfo {
	if strings.TrimSpace(p.query) == "" {
		return p.models
	}
	return FuzzyFilter(p.models, p.query, func(m agent.ModelInfo) string {
		return m.Provider + "/" + m.ID
	})
}

func (p *modelPicker) selectedModel() (agent.ModelInfo, bool) {
	v := p.visible()
	if p.selected < 0 || p.selected >= len(v) {
		return agent.ModelInfo{}, false
	}
	return v[p.selected], true
}

func newModelPicker(rt *agent.Runtime) *modelPicker {
	models := agent.ListModels(rt.Config)
	p := &modelPicker{models: models, currentProvider: rt.Config.Provider, currentModel: rt.Config.Model}
	for i, m := range models {
		if strings.EqualFold(m.Provider, rt.Config.Provider) && strings.EqualFold(m.ID, rt.Config.Model) {
			p.selected = i
			break
		}
	}
	return p
}

func newModel(ctx context.Context, rt *agent.Runtime, approvalCh chan approvalReq, autoApprove bool) *model {
	s := styles.DefaultStyles()
	vp := viewport.New(defaultViewportWidth, defaultViewportHeight)
	renderer := newMarkdownRenderer(defaultViewportWidth)

	input := NewInput(DefaultSuggestions())
	applyTextareaStyles(&input, s)
	input.Suggestions = buildSuggestions(rt.Skills, rt.Roles)
	m := &model{
		rt:           rt,
		ctx:          ctx,
		width:        defaultViewportWidth,
		height:       24,
		viewport:     vp,
		input:        input,
		renderer:     renderer,
		styles:       s,
		approvalCh:   approvalCh,
		autoApprove:  autoApprove,
		mouseEnabled: true,
		pendingClear: true, // clear the screen first, then print the welcome area on startup
	}
	m.messages = []chatMessage{welcomeMessageFor(rt, approvalModeFor(rt))}
	if rt.Goal != nil {
		m.goal = rt.Goal.Snapshot()
	}
	m.refresh()
	return m
}

func waitApprovalCmd(ch chan approvalReq) tea.Cmd {
	return func() tea.Msg {
		ar := <-ch
		return approvalAskMsg{ar: ar}
	}
}

// welcomeSubtitle composes the welcome subtitle: provider/model · approval mode.
func welcomeSubtitle(provider, model, mode string) string {
	provider = strings.TrimSpace(provider)
	model = strings.TrimSpace(model)
	var parts []string
	switch {
	case provider != "" && model != "":
		parts = append(parts, provider+"/"+model)
	case model != "":
		parts = append(parts, model)
	case provider != "":
		parts = append(parts, provider)
	}
	if mode = strings.TrimSpace(mode); mode != "" {
		parts = append(parts, mode)
	}
	return strings.Join(parts, " · ")
}

func approvalModeFor(rt *agent.Runtime) string {
	if rt != nil && rt.Policy != nil {
		return string(rt.Policy.Mode())
	}
	if rt != nil && rt.Config.ApprovalMode != "" {
		return rt.Config.ApprovalMode
	}
	return "manual"
}

func welcomeMessageFor(rt *agent.Runtime, mode string) chatMessage {
	provider, model := "", ""
	if rt != nil {
		provider, model = rt.Config.Provider, rt.Config.Model
	}
	return chatMessage{
		Role:     "welcome",
		Content:  welcomeLocationFor(rt),
		Subtitle: welcomeSubtitle(provider, model, mode),
	}
}

// welcomeLocation returns the current path shown in the welcome area (including the git branch).
func welcomeLocationFor(rt *agent.Runtime) string {
	cwd := ""
	if rt != nil && rt.Toolbox != nil {
		cwd = rt.Toolbox.Workspace
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	if cwd == "" {
		return ""
	}
	loc := shortenHomePath(cwd)
	if br := agent.GitBranch(cwd); br != "" {
		loc += " (" + br + ")"
	}
	return loc
}

func (m *model) Init() tea.Cmd {
	cmds := []tea.Cmd{textarea.Blink}
	if !m.autoApprove {
		cmds = append(cmds, waitApprovalCmd(m.approvalCh))
	}
	if m.questionCh != nil {
		cmds = append(cmds, waitQuestionCmd(m.questionCh))
	}
	return tea.Batch(cmds...)
}

func (m *model) approvalMode() string {
	return approvalModeFor(m.rt)
}

func (m *model) cycleApprovalMode() {
	if m.rt.Policy == nil {
		m.messages = append(m.messages, chatMessage{Role: "error", Content: "Approval policy is not enabled"})
		m.refresh()
		return
	}
	next := agent.ApprovalAuto
	if m.rt.Policy.Mode() == agent.ApprovalAuto {
		next = agent.ApprovalManual
	}
	m.rt.Policy.SetMode(string(next))
	m.rt.Config.ApprovalMode = string(next)
	m.messages = append(m.messages, chatMessage{Role: "system", Content: fmt.Sprintf("Approval mode switched: %s (shift+tab to cycle)", next)})
	m.refresh()
}

func (m *model) loaderMode() dotMatrixMode {
	if m.pending != nil {
		return dotMatrixApproval
	}
	if strings.HasPrefix(strings.TrimSpace(m.statusText), "Running ") {
		return dotMatrixPending
	}
	return dotMatrixThinking
}

func (m *model) loaderSpinner(working bool) string {
	if !working {
		return ""
	}
	mode := m.loaderMode()
	var elapsed time.Duration
	if !m.turnStart.IsZero() {
		elapsed = time.Since(m.turnStart)
	}
	return renderDotMatrix(mode, dotMatrixPhaseAt(elapsed, dotMatrixPeriodFor(mode)), m.styles)
}

func (m *model) inputAreaView() string {
	cwd := ""
	if m.rt.Toolbox != nil {
		cwd = m.rt.Toolbox.Workspace
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	working := (m.thinking || m.running || m.shellRunning) && m.pendingQ == nil
	var elapsed time.Duration
	if working && !m.turnStart.IsZero() {
		elapsed = time.Since(m.turnStart)
	}
	pt, ct, ctxTokens := 0, 0, 0
	if m.rt.Agent != nil {
		pt, ct, ctxTokens = m.rt.Agent.PromptTokens, m.rt.Agent.CompletionTokens, m.rt.Agent.LastPromptTokens
	}
	ctxWindow := m.rt.ContextWindow()
	costUSD := 0.0
	if m.rt.Agent != nil {
		costUSD = m.rt.Agent.CostUSD
	}
	return RenderInputArea(InputAreaOptions{
		Width:            m.width,
		InputView:        m.input.View(),
		Suggestions:      m.input.SuggestionList(),
		SuggestionIdx:    m.input.SuggestionIdx,
		Provider:         m.rt.Config.Provider,
		Model:            m.rt.Config.Model,
		DataDir:          m.rt.Store.Dir,
		Role:             m.rt.ActiveRole,
		ApprovalMode:     m.approvalMode(),
		Permission:       m.rt.EffectivePermissionProfile(),
		Cwd:              cwd,
		Branch:           agent.GitBranch(cwd),
		PromptTokens:     pt,
		CompletionTokens: ct,
		ContextTokens:    ctxTokens,
		ContextWindow:    ctxWindow,
		Reasoning:        m.rt.Config.ReasoningEffort,
		CostUSD:          costUSD,
		PlanMode:         m.rt.PlanMode(),
		Goal:             m.goal,
		Working:          working,
		Spinner:          m.loaderSpinner(working),
		StatusText:       m.statusText,
		Elapsed:          elapsed,
		Queued:           m.queued,
	}, m.styles)
}

// updateLayout: classic inline mode needs no full-screen viewport height bookkeeping.
func (m *model) updateLayout() {}

// flushPrints renders pending messages into the terminal scrollback (printed once, never repainted).
func (m *model) flushPrints() tea.Cmd {
	if m.printed > len(m.messages) {
		m.printed = 0
	}
	if m.printed >= len(m.messages) {
		return nil
	}
	var b strings.Builder
	for ; m.printed < len(m.messages); m.printed++ {
		msg := m.messages[m.printed]
		txt := renderSingleMessage(msg, m.width, m.renderer, "", &renderStyles)
		if strings.TrimSpace(txt) == "" {
			continue
		}
		if b.Len() > 0 {
			// Keep one blank line between message blocks
			b.WriteString("\n\n")
		}
		b.WriteString(txt)
	}
	if b.Len() == 0 {
		return nil
	}
	out := b.String()
	// Hard-wrap by terminal display width so over-wide lines are not auto-wrapped and break inline line positioning.
	return tea.Println(wrapTerminalLines(out, m.width))
}

func (m *model) refresh()       {}
func (m *model) refreshBottom() {}

// View renders only the bottom dynamic area (approval box / session picker / thinking status / input area);
// history messages already live in the scrollback and are not repainted.
func (m *model) View() string {
	var parts []string
	if m.streamText.Len() > 0 {
		txt := strings.TrimSpace(m.streamText.String())
		if txt != "" {
			parts = append(parts, trimRenderedLines(lipgloss.NewStyle().PaddingLeft(2).Width(max(20, m.width-4)).Render(txt)))
		}
	}
	if m.pendingQ != nil {
		parts = append(parts, renderQuestionPanel(*m.pendingQ, m.width, m.styles))
	}
	if m.pending != nil {
		parts = append(parts, renderApproval(*m.pending, m.width, m.styles))
	}
	if m.picker != nil {
		parts = append(parts, renderSessionPicker(*m.picker, m.width, m.styles))
	}
	if m.modelPicker != nil {
		parts = append(parts, renderModelPicker(*m.modelPicker, m.width, m.styles))
	}
	if m.showShortcuts {
		parts = append(parts, renderShortcutOverlay(m.width, m.styles))
	}
	if m.goal != nil && m.goal.Goal != "" && (m.goal.Status == "awaiting_approval" || m.goal.Status == "blocked" || m.goal.Status == "planning") {
		parts = append(parts, renderPlanPanel(*m.goal, m.width, m.styles))
	}
	if m.agentsOpen {
		parts = append(parts, renderAgentsPanel(m.agentsTasks, m.agentsSel, m.agentsExpanded, m.width, m.styles))
	}
	if len(m.pendingImages) > 0 {
		parts = append(parts, renderPendingImages(m.pendingImages, m.width, m.styles))
	}
	parts = append(parts, m.inputAreaView())
	return strings.Join(parts, "\n")
}

// Update wraps update: after every state change, newly appended messages are printed to the terminal scrollback.
func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	nm, cmd := m.update(msg)
	mm := nm.(*model)
	if pcmd := mm.flushPrints(); pcmd != nil {
		if mm.pendingClear {
			mm.pendingClear = false
			pcmd = tea.Sequence(func() tea.Msg { return tea.ClearScreen() }, pcmd)
		}
		if cmd != nil {
			return mm, tea.Batch(cmd, pcmd)
		}
		return mm, pcmd
	}
	if mm.pendingClear {
		mm.pendingClear = false
		return mm, tea.ClearScreen
	}
	return mm, cmd
}

func (m *model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		// Some ptys report 0x0; ignore invalid sizes so the layout does not collapse
		oldWidth := m.width
		if msg.Width > 0 {
			m.width = msg.Width
		}
		if m.width != oldWidth && m.printed > 0 {
			// After a terminal width change, re-render the history at the new width so old lines do not wrap/overflow.
			m.printed = 0
			m.pendingClear = true
		}
		if msg.Height > 0 {
			m.height = msg.Height
		}
		m.renderer = newMarkdownRenderer(m.width)
		tw := m.width - 12
		if tw < 20 {
			tw = 20
		}
		m.input.TextInput.SetWidth(tw)
		setInputPlaceholder(&m.input, m.width)
		m.refresh()
		return m, nil

	case dotMatrixTickMsg:
		if m.thinking || m.running || m.shellRunning {
			m.refresh()
			return m, dotMatrixTick()
		}
		return m, nil

	case shellDoneMsg:
		m.shellRunning = false
		m.statusText = ""
		m.turnStart = time.Time{}
		m.messages = append(m.messages, chatMessage{Role: "shell_result", Content: msg.output, IsError: msg.isErr})
		m.refresh()
		return m, nil

	case agentsTickMsg:
		if m.agentsOpen {
			m.refreshAgents()
			m.refreshBottom()
			return m, m.agentsTick()
		}
		return m, nil

	case opEventMsg:
		m.handleOpEvent(msg.ev)
		m.refresh()
		return m, nil

	case opDoneMsg:
		m.running = false
		m.thinking = false
		m.statusText = ""
		m.turnStart = time.Time{}
		m.streamText.Reset()
		if m.rt.Goal != nil {
			m.goal = m.rt.Goal.Snapshot()
		}
		if m.turnCancel != nil {
			m.turnCancel()
			m.turnCancel = nil
		}
		var rearm tea.Cmd
		if m.pending != nil {
			m.pending = nil
			if !m.autoApprove {
				rearm = waitApprovalCmd(m.approvalCh)
			}
		}
		if msg.err != nil {
			if errors.Is(msg.err, context.Canceled) || errors.Is(msg.err, context.DeadlineExceeded) {
				m.messages = append(m.messages, chatMessage{Role: "system", Content: "Turn interrupted."})
			} else {
				m.messages = append(m.messages, chatMessage{Role: "error", Content: msg.err.Error()})
			}
		}
		m.input.TextInput.Focus()
		m.refresh()
		return m, m.drainQueue(rearm)

	case questionAskMsg:
		m.pendingQ = &pendingQuestionState{req: msg.r.req, idx: 0, answers: map[string]string{}, resp: msg.r.resp}
		m.refreshBottom()
		return m, nil

	case approvalAskMsg:
		opts := approvalOptions(msg.ar.req)
		selected := 0
		if msg.ar.req.DefaultDeny {
			selected = len(opts) - 1 // forbidden/dangerous operations default to "deny"
		}
		m.pending = &pendingApproval{req: msg.ar.req, resp: msg.ar.resp, selected: selected}
		m.refreshBottom()
		return m, nil

	case tea.MouseMsg:
		var cmd tea.Cmd
		m.viewport, cmd = m.viewport.Update(msg)
		return m, cmd

	case tea.KeyMsg:
		return m.handleKey(msg)
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.updateLayout()
	return m, cmd
}

// flushStreamText appends streamed text that has not been committed yet as an assistant message to the history,
// keeping the display order of text and later tool cards the same as the real order of events.
func (m *model) flushStreamText() {
	if m.streamText.Len() == 0 {
		return
	}
	txt := strings.TrimSpace(m.streamText.String())
	m.streamText.Reset()
	if txt == "" {
		return
	}
	m.messages = append(m.messages, chatMessage{Role: "assistant", Content: txt})
}

func (m *model) handleOpEvent(ev agent.Event) {
	switch ev.Type {
	case "assistant_delta":
		m.streamText.WriteString(ev.Content)
	case "assistant":
		m.streamText.Reset()
		m.messages = append(m.messages, chatMessage{Role: "assistant", Content: ev.Content})
	case "notice":
		m.messages = append(m.messages, chatMessage{Role: "system", Content: ev.Content})
	case "tool_call":
		// Fallback: if the host event stream did not emit an explicit assistant segment before the tool call,
		// commit the text still streaming in the bottom dynamic area to the scrollback first so it is not
		// pushed below the tool cards.
		m.flushStreamText()
		// Running tools show only in the bottom dynamic status line; the tool card is printed once the result arrives
		if strings.EqualFold(ev.ToolName, "question") || strings.HasPrefix(ev.Summary, "question(") {
			m.statusText = ""
			return
		}
		if ev.Summary != "" {
			m.statusText = "Running " + ev.Summary
		} else {
			m.statusText = "Running " + ev.ToolName
		}
	case "plan":
		if m.rt.Goal != nil {
			m.goal = m.rt.Goal.Snapshot()
		}
		if m.goal != nil && m.goal.Status == "awaiting_approval" {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: "Plan ready for approval: /plan approve to execute · /plan cancel to discard · /plan show for details"})
		}
	case "tool_result":
		status := "success"
		if ev.IsError {
			status = "error"
		}
		m.statusText = ""
		m.messages = append(m.messages, chatMessage{
			Role:        "tool",
			ToolID:      ev.ToolCallID,
			ToolName:    ev.ToolName,
			ToolSummary: ev.Summary,
			Content:     ev.Content,
			ToolStatus:  status,
			IsError:     ev.IsError,
			Expanded:    m.expandTools,
		})
	}
}

func (m *model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.showShortcuts {
		switch msg.String() {
		case "esc", "escape", "?", "enter", "q":
			m.showShortcuts = false
			m.refreshBottom()
		}
		return m, nil
	}
	if m.agentsOpen {
		switch msg.String() {
		case "up", "k":
			if m.agentsSel > 0 {
				m.agentsSel--
			}
			m.refreshBottom()
			return m, nil
		case "down", "j":
			if m.agentsSel < len(m.agentsTasks)-1 {
				m.agentsSel++
			}
			m.refreshBottom()
			return m, nil
		case "enter":
			m.agentsExpanded = !m.agentsExpanded
			m.refreshBottom()
			return m, nil
		case "c":
			if m.agentsSel >= 0 && m.agentsSel < len(m.agentsTasks) {
				it := m.agentsTasks[m.agentsSel]
				if it.Status == "running" && m.rt.Toolbox != nil && m.rt.Toolbox.Subagents != nil {
					_, _ = m.rt.Toolbox.Subagents.Cancel(it.TaskID)
				}
			}
			m.refreshAgents()
			m.refreshBottom()
			return m, nil
		case "r":
			m.refreshAgents()
			m.refreshBottom()
			return m, nil
		case "esc", "escape", "q", "ctrl+c":
			m.agentsOpen = false
			m.refreshBottom()
			return m, nil
		}
		return m, nil
	}
	if m.pendingQ != nil {
		switch msg.String() {
		case "esc", "escape", "ctrl+c":
			q := m.pendingQ
			m.pendingQ = nil
			select {
			case q.resp <- q.answers:
			default:
			}
			return m, waitQuestionCmd(m.questionCh)
		}
		if m.pendingQ.idx < len(m.pendingQ.req.Questions) {
			q := m.pendingQ.req.Questions[m.pendingQ.idx]
			if len(q.Options) > 0 {
				switch msg.Type {
				case tea.KeyUp:
					n := len(q.Options)
					m.pendingQ.selected = (clampQuestionSelected(m.pendingQ.selected, n) - 1 + n) % n
					m.refreshBottom()
					return m, nil
				case tea.KeyDown:
					n := len(q.Options)
					m.pendingQ.selected = (clampQuestionSelected(m.pendingQ.selected, n) + 1) % n
					m.refreshBottom()
					return m, nil
				case tea.KeySpace:
					if q.MultiSelect && strings.TrimSpace(m.input.Value()) == "" {
						if m.pendingQ.checked == nil {
							m.pendingQ.checked = map[int]bool{}
						}
						sel := clampQuestionSelected(m.pendingQ.selected, len(q.Options))
						m.pendingQ.checked[sel] = !m.pendingQ.checked[sel]
						m.refreshBottom()
						return m, nil
					}
				}
			}
		}
	}
	if msg.String() != "ctrl+c" {
		m.ctrlCAt = time.Time{}
	}
	// The write-operation confirmation box takes key priority
	if m.pending != nil {
		key := strings.ToLower(msg.String())
		opts := approvalOptions(m.pending.req)
		n := len(opts)
		switch key {
		case "up", "k":
			m.pending.selected = (m.pending.selected - 1 + n) % n
			m.refreshBottom()
			return m, nil
		case "down", "j", "tab":
			m.pending.selected = (m.pending.selected + 1) % n
			m.refreshBottom()
			return m, nil
		case "enter":
			return m, m.respondApproval(opts[m.pending.selected].Decision)
		case "d":
			m.pending.showDetail = !m.pending.showDetail
			m.refreshBottom()
			return m, nil
		case "1", "2", "3", "4", "5", "6", "7", "8", "9":
			if idx := parseOptionIndex(key, n); idx >= 0 {
				return m, m.respondApproval(opts[idx].Decision)
			}
			return m, nil
		case "y", "Y":
			return m, m.respondApproval(agent.ApprovalDecision{Allowed: true, Scope: "once"})
		case "s", "S":
			if m.pending.req.AllowRemember {
				return m, m.respondApproval(agent.ApprovalDecision{Allowed: true, Scope: "session"})
			}
			return m, nil
		case "a", "A":
			if m.pending.req.AllowRemember {
				return m, m.respondApproval(agent.ApprovalDecision{Allowed: true, Scope: "always"})
			}
			return m, nil
		case "n", "N", "esc", "escape":
			return m, m.respondApproval(agent.ApprovalDecision{Allowed: false, Scope: "once"})
		case "ctrl+c":
			cmd := m.respondApproval(agent.ApprovalDecision{Allowed: false, Scope: "once"})
			if m.running && m.turnCancel != nil {
				m.turnCancel()
				m.messages = append(m.messages, chatMessage{Role: "system", Content: "Interrupting current task…"})
				m.refresh()
			}
			return m, cmd
		}
		return m, nil
	}

	switch msg.String() {
	case "ctrl+c":
		if m.running && m.turnCancel != nil {
			m.turnCancel()
			m.messages = append(m.messages, chatMessage{Role: "system", Content: "Interrupting current task…"})
			m.refresh()
			return m, nil
		}
		if !m.ctrlCAt.IsZero() && time.Since(m.ctrlCAt) <= 2*time.Second {
			return m, tea.Quit
		}
		m.ctrlCAt = time.Now()
		m.messages = append(m.messages, chatMessage{Role: "system", Content: "Press Ctrl+C again to quit (or /exit)."})
		return m, nil
	case "ctrl+d":
		return m, tea.Quit
	case "ctrl+o":
		m.expandTools = !m.expandTools
		for i := range m.messages {
			if m.messages[i].Role == "tool" {
				m.messages[i].Expanded = m.expandTools
			}
		}
		m.printed = 0
		m.pendingClear = true
		m.refresh()
		return m, nil
	case "?":
		if strings.TrimSpace(m.input.Value()) == "" && m.picker == nil && m.pending == nil && m.pendingQ == nil {
			m.showShortcuts = true
			m.refreshBottom()
			return m, nil
		}
	case "shift+tab":
		m.cycleApprovalMode()
		return m, nil
	case "pgup", "pgdown":
		if msg.String() == "pgup" {
			m.viewport.PageUp()
		} else {
			m.viewport.PageDown()
		}
		return m, nil
	case "shift+up", "ctrl+up", "alt+up":
		m.viewport.ScrollUp(1)
		return m, nil
	case "shift+down", "ctrl+down", "alt+down":
		m.viewport.ScrollDown(1)
		return m, nil
	case "alt+enter", "ctrl+j", "shift+enter":
		key := tea.KeyMsg{Type: tea.KeyEnter}
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(key)
		m.refreshBottom()
		return m, cmd
	}

	// /model model picker (supports typing to filter)
	if m.modelPicker != nil {
		switch msg.Type {
		case tea.KeyUp:
			if m.modelPicker.selected > 0 {
				m.modelPicker.selected--
			}
			m.refreshBottom()
			return m, nil
		case tea.KeyDown:
			vis := m.modelPicker.visible()
			if m.modelPicker.selected < len(vis)-1 {
				m.modelPicker.selected++
			}
			m.refreshBottom()
			return m, nil
		case tea.KeyBackspace:
			if m.modelPicker.query != "" {
				r := []rune(m.modelPicker.query)
				m.modelPicker.query = string(r[:len(r)-1])
				m.modelPicker.selected = 0
			}
			m.refreshBottom()
			return m, nil
		case tea.KeyRunes:
			m.modelPicker.query += string(msg.Runes)
			m.modelPicker.selected = 0
			m.refreshBottom()
			return m, nil
		}
		switch msg.String() {
		case "ctrl+u":
			m.modelPicker.query = ""
			m.modelPicker.selected = 0
			m.refreshBottom()
			return m, nil
		case "enter":
			mi, ok := m.modelPicker.selectedModel()
			m.modelPicker = nil
			if !ok {
				m.refreshBottom()
				return m, nil
			}
			if err := m.rt.SetProvider(mi.Provider, mi.ID); err != nil {
				m.messages = append(m.messages, chatMessage{Role: "error", Content: err.Error()})
			} else {
				m.messages = append(m.messages, chatMessage{Role: "system", Content: fmt.Sprintf("Model switched: %s / %s", m.rt.Config.Provider, m.rt.Config.Model)})
			}
			m.refreshBottom()
			return m, nil
		case "esc", "escape", "ctrl+c":
			m.modelPicker = nil
			m.refreshBottom()
			return m, nil
		}
		return m, nil
	}

	// /resume session picker (supports typing to filter)
	if m.picker != nil {
		switch msg.Type {
		case tea.KeyUp:
			if m.picker.selected > 0 {
				m.picker.selected--
			}
			m.refreshBottom()
			return m, nil
		case tea.KeyDown:
			vis := m.picker.visible()
			if m.picker.selected < len(vis)-1 {
				m.picker.selected++
			}
			m.refreshBottom()
			return m, nil
		case tea.KeyBackspace:
			if m.picker.query != "" {
				r := []rune(m.picker.query)
				m.picker.query = string(r[:len(r)-1])
				m.picker.selected = 0
			}
			m.refreshBottom()
			return m, nil
		case tea.KeyRunes:
			m.picker.query += string(msg.Runes)
			m.picker.selected = 0
			m.refreshBottom()
			return m, nil
		}
		switch msg.String() {
		case "ctrl+u":
			m.picker.query = ""
			m.picker.selected = 0
			m.refreshBottom()
			return m, nil
		case "enter":
			sm, ok := m.picker.selectedSession()
			m.picker = nil
			if !ok {
				m.refreshBottom()
				return m, nil
			}
			data, err := m.rt.ResumeSession(sm.ID)
			if err != nil {
				m.messages = append(m.messages, chatMessage{Role: "error", Content: err.Error()})
			} else {
				restored := messagesFromHistory(data.Messages)
				for i := range restored {
					if restored[i].Role == "tool" {
						restored[i].Expanded = m.expandTools
					}
				}
				m.messages = append([]chatMessage{welcomeMessageFor(m.rt, m.approvalMode())}, restored...)
				m.messages = append(m.messages, chatMessage{Role: "system", Content: fmt.Sprintf("Resumed session %s (%d messages)", data.ID, len(data.Messages))})
				if m.rt.Goal != nil {
					m.goal = m.rt.Goal.Snapshot()
				}
				m.printed = 0
				m.pendingClear = true
			}
			m.refreshBottom()
			return m, nil
		case "esc", "escape", "ctrl+c":
			m.picker = nil
			m.messages = append(m.messages, chatMessage{Role: "system", Content: "Resume cancelled."})
			m.refreshBottom()
			return m, nil
		}
		return m, nil
	}

	// While command suggestions are open, Enter/Tab/up/down belong to the input box
	if m.input.ShowSuggestions && len(m.input.FilteredSuggestions) > 0 {
		switch msg.Type {
		case tea.KeyEnter:
			cur := strings.TrimSpace(m.input.Value())
			sel := m.input.FilteredSuggestions[m.input.SuggestionIdx].Command
			// When the typed text exactly matches a candidate command (for example /mode is also a prefix of /model), submit it directly
			// instead of letting an earlier, longer suggestion in the list complete it.
			for _, sg := range m.input.FilteredSuggestions {
				if strings.EqualFold(sg.Command, cur) {
					m.input.ShowSuggestions = false
					return m, m.submit()
				}
			}
			if strings.HasPrefix(sel, "@") {
				// Role selection: complete to "@role " and keep typing the task
				m.input.SetValue(sel + " ")
				m.input.ShowSuggestions = false
				m.refreshBottom()
				return m, nil
			}
			var cmd tea.Cmd
			m.input, cmd = m.input.Update(msg)
			m.refreshBottom()
			return m, cmd
		case tea.KeyTab, tea.KeyUp, tea.KeyDown, tea.KeyEsc:
			var cmd tea.Cmd
			m.input, cmd = m.input.Update(msg)
			m.refreshBottom()
			return m, cmd
		}
	}

	if msg.Type == tea.KeyUp && strings.TrimSpace(m.input.Value()) == "" {
		m.viewport.ScrollUp(1)
		return m, nil
	}
	if msg.Type == tea.KeyDown && strings.TrimSpace(m.input.Value()) == "" {
		m.viewport.ScrollDown(1)
		return m, nil
	}

	// Bracketed paste: if the pasted content (such as a file dragged into the terminal) is an image path, treat it as an attachment.
	if msg.Paste && len(msg.Runes) > 0 {
		if paths, rest := extractImagePaths(string(msg.Runes)); len(paths) > 0 {
			m.attachImageFiles(paths)
			if rest = strings.TrimSpace(rest); rest != "" {
				m.input.TextInput.InsertString(rest)
			}
			m.refreshBottom()
			return m, nil
		}
	}

	// Ctrl+V: prefer reading an image from the clipboard (screenshots / copied images), otherwise the clipboard text as an image path.
	if msg.String() == "ctrl+v" {
		if m.attachClipboardImage() {
			m.refreshBottom()
			return m, nil
		}
		if text, err := clipboard.ReadAll(); err == nil {
			if paths, rest := extractImagePaths(text); len(paths) > 0 && strings.TrimSpace(rest) == "" {
				if m.attachImageFiles(paths) > 0 {
					m.refreshBottom()
					return m, nil
				}
			}
		}
	}

	// With an empty input box, Backspace/Delete removes the most recently pasted image attachment.
	if (msg.Type == tea.KeyBackspace || msg.Type == tea.KeyDelete) && strings.TrimSpace(m.input.Value()) == "" {
		if m.removePendingImage() {
			m.refreshBottom()
			return m, nil
		}
	}

	if msg.Type == tea.KeyEnter {
		// Trailing backslash + Enter inserts a newline
		val := m.input.Value()
		if strings.HasSuffix(val, "\\") && !strings.HasSuffix(val, "\\\\") {
			// Strip the trailing backslash, then insert a newline via the textarea's newline key
			var cmd tea.Cmd
			m.input, cmd = m.input.Update(tea.KeyMsg{Type: tea.KeyBackspace})
			m.input, cmd = m.input.Update(tea.KeyMsg{Type: tea.KeyEnter})
			m.refreshBottom()
			return m, cmd
		}
		return m, m.submit()
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	// Some terminals (such as Dinotty) write the escaped path straight into the PTY when a file is dropped,
	// bypassing bracketed paste; once the input exactly matches an image path it becomes an attachment immediately.
	if m.tryAutoAttachInputPath() {
		m.refreshBottom()
		return m, nil
	}
	m.refreshBottom()
	return m, cmd
}

// tryAutoAttachInputPath checks whether the current input is exactly one or more image file paths.
func (m *model) tryAutoAttachInputPath() bool {
	val := strings.TrimSpace(m.input.Value())
	if val == "" || looksLikeSlashCommand(val) {
		return false
	}
	paths, rest := extractImagePaths(val)
	if len(paths) == 0 || strings.TrimSpace(rest) != "" {
		return false
	}
	if m.attachImageFiles(paths) == 0 {
		return false
	}
	m.clearInput()
	return true
}

// looksLikeSlashCommand reports whether the input starts with a slash command (such as /attach),
// to distinguish "/attach /path/a.png" from a dragged absolute path "/Users/me/a.png".
func looksLikeSlashCommand(text string) bool {
	if !strings.HasPrefix(text, "/") {
		return false
	}
	head := text
	if i := strings.IndexAny(head, " \t\n"); i >= 0 {
		head = head[:i]
	}
	rest := strings.TrimPrefix(head, "/")
	return rest != "" && !strings.Contains(rest, "/")
}

type approvalOption struct {
	Label    string
	Decision agent.ApprovalDecision
}

func approvalOptions(req agent.ApprovalRequest) []approvalOption {
	if req.AllowRemember {
		return []approvalOption{
			{"1. Allow once (y)", agent.ApprovalDecision{Allowed: true, Scope: "once"}},
			{"2. Allow for session (s)", agent.ApprovalDecision{Allowed: true, Scope: "session"}},
			{"3. Always allow (a)", agent.ApprovalDecision{Allowed: true, Scope: "always"}},
			{"4. Deny (n / esc)", agent.ApprovalDecision{Allowed: false, Scope: "once"}},
		}
	}
	return []approvalOption{
		{"1. Allow (y)", agent.ApprovalDecision{Allowed: true, Scope: "once"}},
		{"2. Deny (n / esc)", agent.ApprovalDecision{Allowed: false, Scope: "once"}},
	}
}

func (m *model) respondApproval(dec agent.ApprovalDecision) tea.Cmd {
	if m.pending == nil {
		return nil
	}
	select {
	case m.pending.resp <- dec:
	default:
	}
	m.pending = nil
	m.refresh()
	if m.autoApprove {
		return nil
	}
	// Re-arm and wait for the next approval request
	return waitApprovalCmd(m.approvalCh)
}

func buildSuggestions(skills []agent.Skill, roles []agent.Role) []Suggestion {
	out := make([]Suggestion, 0, len(skills)+len(roles)+len(DefaultSuggestions()))
	// Skills are offered first as /<skill> commands; typing / lets you pick one
	for _, sk := range skills {
		out = append(out, Suggestion{Command: "/" + sk.Name, Description: sk.Description})
	}
	// Roles are offered as @<role> commands; typing @ lets you pick one
	for _, r := range roles {
		out = append(out, Suggestion{Command: "@" + r.Name, Description: r.Description})
	}
	out = append(out, DefaultSuggestions()...)
	return out
}

func (m *model) syncSuggestions() {
	m.input.Suggestions = buildSuggestions(m.rt.Skills, m.rt.Roles)
}

func (m *model) clearInput() {
	m.input.SetValue("")
	m.input.TextInput.SetHeight(1)
	m.input.ShowSuggestions = false
}

func (m *model) submit() tea.Cmd {
	text := strings.TrimSpace(m.input.Value())
	if m.pendingQ != nil {
		q := m.pendingQ.req.Questions[m.pendingQ.idx]
		var answer string
		switch {
		case text != "":
			answer = resolveQuestionAnswer(q, text)
		case len(q.Options) > 0:
			answer = selectedQuestionAnswer(q, m.pendingQ.selected, m.pendingQ.checked)
		default:
			return nil
		}
		m.pendingQ.answers[q.ID] = answer
		m.pendingQ.idx++
		m.pendingQ.selected = 0
		m.pendingQ.checked = nil
		m.clearInput()
		if m.pendingQ.idx >= len(m.pendingQ.req.Questions) {
			st := m.pendingQ
			m.pendingQ = nil
			select {
			case st.resp <- st.answers:
			default:
			}
			return waitQuestionCmd(m.questionCh)
		}
		return nil
	}
	if text == "" {
		return nil
	}
	// When the input itself is an image path (dragged/pasted), turn it into an attachment instead of sending it as text.
	if !looksLikeSlashCommand(text) {
		if paths, rest := extractImagePaths(text); len(paths) > 0 {
			m.attachImageFiles(paths)
			m.clearInput()
			text = strings.TrimSpace(rest)
			if text == "" {
				return nil
			}
		}
	}
	if strings.HasPrefix(text, "!") {
		cmd := strings.TrimSpace(strings.TrimPrefix(text, "!"))
		inContext := true
		if strings.HasPrefix(cmd, "!") {
			inContext = false
			cmd = strings.TrimSpace(strings.TrimPrefix(cmd, "!"))
		}
		if cmd == "" {
			return nil
		}
		if m.running || m.shellRunning {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: "A task is running; wait for it to finish or press Ctrl+C before using !."})
			return nil
		}
		m.clearInput()
		m.messages = append(m.messages, chatMessage{Role: "shell", Content: cmd})
		m.shellRunning = true
		m.statusText = "Running !" + cmd
		m.turnStart = time.Now()
		rt := m.rt
		runCmd := func() tea.Msg {
			out, isErr := rt.RunShell(context.Background(), cmd)
			if inContext {
				rt.RecordShellContext(cmd, out, isErr)
			}
			return shellDoneMsg{command: cmd, output: out, isErr: isErr}
		}
		return tea.Batch(runCmd, dotMatrixTick())
	}
	if m.running {
		m.queued = append(m.queued, text)
		m.clearInput()
		m.messages = append(m.messages, chatMessage{
			Role:    "system",
			Content: fmt.Sprintf("Queued (#%d): %s (sent after current task; ctrl+c to interrupt)", len(m.queued), truncateDisplay(text, 80)),
		})
		return nil
	}
	m.clearInput()
	return m.submitText(text)
}

func (m *model) submitText(text string) tea.Cmd {
	promptText := text
	roleMention := false
	if strings.HasPrefix(text, "@") {
		if roleName, rest, ok := agent.SplitRoleMention(text); ok {
			if err := m.rt.SetRole(roleName); err != nil {
				m.messages = append(m.messages, chatMessage{Role: "error", Content: err.Error()})
				return nil
			}
			m.syncSuggestions()
			note := fmt.Sprintf("Role switched: @%s", m.rt.ActiveRole)
			if r, ok := m.rt.ActiveRoleInfo(); ok && r.Description != "" {
				note += " — " + r.Description
			}
			m.messages = append(m.messages, chatMessage{Role: "system", Content: note})
			if rest == "" {
				return nil
			}
			promptText = rest
			roleMention = true
		}
	}
	if !roleMention && strings.HasPrefix(text, "/") && !strings.HasPrefix(text, "/dev") {
		handled, cmd := m.handleLocalCommand(text)
		if handled {
			return cmd
		}
		m.rt.RefreshSkills()
		m.syncSuggestions()
		if expanded, skillName, ok := m.rt.ExpandSlash(text); ok {
			promptText = expanded
			m.messages = append(m.messages, chatMessage{Role: "system", Content: fmt.Sprintf("Skill loaded: /%s", skillName)})
		} else {
			cmdName, _ := agent.SplitSlashCommand(text)
			msg := fmt.Sprintf("Unknown command %q (/help for help, /skills for skills)", "/"+cmdName)
			if strings.EqualFold(cmdName, "skill") {
				msg = "Usage: /skill <name> <task> (/skills to list skills)"
			}
			m.messages = append(m.messages, chatMessage{Role: "system", Content: msg})
			return nil
		}
	}

	atts := m.pendingImages
	m.pendingImages = nil
	m.messages = append(m.messages, chatMessage{Role: "user", Content: text, Images: atts})
	return m.startTurn(promptText, atts)
}

func (m *model) startTurn(promptText string, atts []agent.Attachment) tea.Cmd {
	m.running = true
	m.thinking = true
	m.turnStart = time.Now()
	ctx, cancel := context.WithCancel(m.ctx)
	m.turnCancel = cancel

	rt := m.rt
	send := m.send
	go func() {
		rt.Agent.OnEvent = func(ev agent.Event) {
			send(opEventMsg{ev: ev})
		}
		err := rt.Agent.RunTurnWithAttachments(ctx, promptText, atts)
		rt.Agent.OnEvent = nil
		send(opDoneMsg{err: err})
	}()
	return tea.Batch(textarea.Blink, dotMatrixTick())
}

// drainQueue processes queued messages one by one after the current task finishes.
func (m *model) drainQueue(extra tea.Cmd) tea.Cmd {
	for !m.running && len(m.queued) > 0 && m.pending == nil && m.picker == nil {
		next := m.queued[0]
		m.queued = m.queued[1:]
		if c := m.submitText(next); c != nil {
			if extra != nil {
				extra = tea.Batch(extra, c)
			} else {
				extra = c
			}
		}
	}
	return extra
}

func (m *model) handleLocalCommand(text string) (bool, tea.Cmd) {
	cmdName, rest := agent.SplitSlashCommand(text)
	switch strings.ToLower(cmdName) {
	case "exit", "quit":
		return true, tea.Quit
	case "help":
		m.messages = append(m.messages, chatMessage{Role: "system", Content: strings.TrimSpace(`Commands:
  /help                    Show help
  /skills                  List available skills (invoke via /<skill> <task>)
  /skill <name> <task>     Invoke a skill
  /model [name]            View or switch model (also /model <provider> <model>)
  /provider [name] [model] View or switch provider (openai / anthropic)
  /tools                   List available tools
  /config                  View current config (keys masked)
  /trace                   Show last turn tool-chain profile
  /clear                   Clear current conversation context (keeps saved notes)
  /compact [focus]         Compact conversation history into a structured summary
  /plan [status|show|on|off|approve|cancel] Plan mode & goal plan approval
  /agents                  Open subagent tasks panel (list/cancel supported)
  /resume [index|id]       Resume a saved session (filter supported)
  /model                   Open searchable model picker
  /reasoning [level]       View/set reasoning effort (off/low/medium/high/xhigh)
  /permission [profile]    View/switch permission profile (readonly/ask/auto/full)
  /rules                   View loaded global/project rules
  /init                    Analyze project and create/update rules (AGENTS.md)
  /trust [status|on|off]   Trust/untrust current project rules
  /theme [tokyo|amber|light] View or switch theme

Shell mode:
  !command                 Run local shell directly (policy/approval; output added to context)
  !!command                Run local shell directly (output not added to context)
  /notes                   List saved runbooks/notes
  /exit                    Exit

Skills & roles:
  majortom home: ~/.majortom (override with MAJORTOM_HOME), containing config.toml, AGENTS.md,
  skills/, agents/, rules/, hooks/ and sessions/ data.
  Skill dirs: ~/.majortom/skills, ./.majortom/skills, ./.claude/skills, ~/.claude/skills
  and $MAJORTOM_SKILLS; each skill is <name>/SKILL.md.
  Role dirs: ~/.majortom/agents, ~/.majortom/roles, ./.majortom/agents, ./.claude/agents,
  ~/.claude/agents or $MAJORTOM_ROLES (~/.majortom/agents/<name>.md).

Keys:
  enter Send (completes command when suggestions are open)
  alt+enter / ctrl+j / shift+enter Newline (or trailing \ + enter)
  pgup / pgdown, shift+↑/↓ Scroll history (↑/↓ also scrolls when input is empty)
  Type + enter while a task is running: message is queued and sent after the task
  ctrl+c Interrupt current task; double-press when idle to quit
  ctrl+o Expand / collapse tool output
  shift+tab Cycle approval mode (manual / auto)
  ? Show keybindings overlay
  Approval: ↑/↓ select, enter confirm, y allow once, s session, a always, n/esc deny`)})
		return true, nil
	case "init":
		if m.running {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: "A task is running; cannot run /init"})
			return true, nil
		}
		if notice := m.rt.InitNotice(); notice != "" {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: notice})
		}
		atts := m.pendingImages
		m.pendingImages = nil
		m.messages = append(m.messages, chatMessage{Role: "user", Content: "/init", Images: atts})
		return true, m.startTurn(m.rt.InitPrompt(), atts)
	case "clear":
		if m.running {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: "A task is running; interrupt it before clearing context."})
			return true, nil
		}
		m.rt.Agent.ClearHistory()
		if m.rt.Goal != nil {
			m.rt.Goal.Clear()
		}
		m.rt.SetPlanMode(false)
		m.goal = nil
		m.messages = []chatMessage{welcomeMessageFor(m.rt, m.approvalMode()), {Role: "system", Content: "Conversation context cleared (saved notes kept)."}}
		m.printed = 0
		m.pendingClear = true
		return true, nil
	case "attach", "image":
		p := strings.TrimSpace(rest)
		if p == "" {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: "Usage: /attach <image path> (png/jpg/jpeg/gif/webp, ≤5MB)\nTip: drag an image file into the terminal or press Ctrl+V after copying an image."})
			return true, nil
		}
		m.attachImageFile(p)
		return true, nil
	case "detach", "unattach":
		if len(m.pendingImages) == 0 {
			return true, nil
		}
		if strings.EqualFold(strings.TrimSpace(rest), "all") {
			m.pendingImages = nil
			return true, nil
		}
		m.removePendingImage()
		return true, nil
	case "trace":
		m.messages = append(m.messages, chatMessage{Role: "system", Content: m.rt.TraceSummary()})
		return true, nil
	case "notes":
		notes, err := m.rt.Store.List("")
		if err != nil {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: err.Error()})
		} else {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: "Saved notes:\n" + agent.FormatNoteList(notes)})
		}
		return true, nil
	case "skills":
		if !m.running {
			m.rt.RefreshSkills()
			m.syncSuggestions()
		}
		msg := agent.FormatSkillList(m.rt.Skills, m.rt.SkillDirs()) + "\n\nUse /<skill> <task> or /skill <name> <task> to invoke."
		m.messages = append(m.messages, chatMessage{Role: "system", Content: msg})
		return true, nil
	case "tools":
		m.messages = append(m.messages, chatMessage{Role: "system", Content: "Available tools:\n" + m.rt.ToolSummary()})
		return true, nil
	case "rules":
		m.messages = append(m.messages, chatMessage{Role: "system", Content: m.rt.InstructionsSummary()})
		return true, nil
	case "trust":
		m.messages = append(m.messages, chatMessage{Role: "system", Content: m.rt.TrustCommand(rest)})
		return true, nil
	case "permission":
		m.messages = append(m.messages, chatMessage{Role: "system", Content: m.rt.PermissionCommand(rest)})
		return true, nil
	case "reasoning":
		m.messages = append(m.messages, chatMessage{Role: "system", Content: m.rt.ReasoningCommand(rest)})
		return true, nil
	case "compact":
		if m.running {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: "A task is running; cannot compact history"})
			return true, nil
		}
		if m.rt.CompactNow(context.Background(), rest) {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: "Conversation history compacted (structured summary)."})
		} else {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: "History is too short or could not be compacted."})
		}
		return true, nil
	case "policy":
		content := "(approval policy not enabled)"
		if m.rt.Policy != nil {
			content = m.rt.Policy.ExportRulesSummary()
		}
		m.messages = append(m.messages, chatMessage{Role: "system", Content: content})
		return true, nil
	case "mouse":
		m.messages = append(m.messages, chatMessage{Role: "system", Content: "Classic inline mode: native terminal scrolling/copy works directly; no mouse capture toggle needed."})
		return true, nil
	case "plan":
		if m.running {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: "A task is running; cannot change plan mode or approve plan"})
			return true, nil
		}
		out, cont := m.rt.PlanCommand(rest)
		if out != "" {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: out})
		}
		if m.rt.Goal != nil {
			m.goal = m.rt.Goal.Snapshot()
		}
		if cont != "" {
			atts := m.pendingImages
			m.pendingImages = nil
			m.messages = append(m.messages, chatMessage{Role: "user", Content: "Execute the approved plan", Images: atts})
			return true, m.startTurn(cont, atts)
		}
		return true, nil
	case "agents", "subagents":
		if m.rt.Toolbox == nil || m.rt.Toolbox.Subagents == nil {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: "(subagents not enabled)"})
			return true, nil
		}
		f := strings.Fields(rest)
		if len(f) >= 2 && strings.EqualFold(f[0], "cancel") {
			out, isErr := m.rt.Toolbox.Subagents.Cancel(f[1])
			role := "system"
			if isErr {
				role = "error"
			}
			m.messages = append(m.messages, chatMessage{Role: role, Content: out})
			return true, nil
		}
		if strings.EqualFold(strings.TrimSpace(rest), "list") || strings.EqualFold(strings.TrimSpace(rest), "show") {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: m.rt.Toolbox.Subagents.FormatText()})
			return true, nil
		}
		if strings.TrimSpace(rest) != "" {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: "Usage: /agents | /agents list | /agents cancel <task_id>"})
			return true, nil
		}
		m.agentsOpen = true
		m.agentsExpanded = false
		m.agentsSel = 0
		m.refreshAgents()
		return true, m.agentsTick()
	case "theme":
		if strings.TrimSpace(rest) == "" {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: fmt.Sprintf("Current theme: %s (available: %s)\nUsage: /theme <name>", styles.ThemeName(), strings.Join(styles.ThemeNames(), " / "))})
			return true, nil
		}
		if err := applyTheme(rest); err != nil {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: err.Error()})
			return true, nil
		}
		m.styles = renderStyles
		m.renderer = newMarkdownRenderer(m.width)
		m.messages = append(m.messages, chatMessage{Role: "system", Content: "Theme switched: " + styles.ThemeName()})
		m.printed = 0
		m.pendingClear = true
		return true, nil
	case "mode":
		if m.rt.Policy == nil {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: "Approval policy is not enabled"})
			return true, nil
		}
		if strings.TrimSpace(rest) == "" {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: fmt.Sprintf("Current approval mode: %s\nUsage: /mode manual|auto\n  manual: allow runs automatically; prompt/forbidden asks for confirmation (forbidden defaults to deny)\n  auto: allow/prompt run automatically; forbidden is denied", m.rt.Policy.Mode())})
			return true, nil
		}
		mode := strings.ToLower(strings.TrimSpace(rest))
		if mode != "manual" && mode != "auto" {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: fmt.Sprintf("Unknown approval mode %q (manual / auto)", rest)})
			return true, nil
		}
		m.rt.Policy.SetMode(mode)
		m.rt.Config.ApprovalMode = mode
		m.messages = append(m.messages, chatMessage{Role: "system", Content: fmt.Sprintf("Approval mode switched to: %s", m.rt.Policy.Mode())})
		return true, nil
	case "roles":
		if !m.running {
			m.rt.RefreshRoles()
			m.syncSuggestions()
		}
		m.messages = append(m.messages, chatMessage{Role: "system", Content: agent.FormatRoleList(m.rt.Roles, m.rt.ActiveRole)})
		return true, nil
	case "role":
		if strings.TrimSpace(rest) == "" {
			r, ok := m.rt.ActiveRoleInfo()
			desc := ""
			if ok {
				desc = r.Description
			}
			content := fmt.Sprintf("Current role: @%s", m.rt.ActiveRole)
			if desc != "" {
				content += " — " + desc
			}
			content += "\nUsage: /role <name>, or type @<name> <task>"
			m.messages = append(m.messages, chatMessage{Role: "system", Content: content})
			return true, nil
		}
		if m.running {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: "A task is running; cannot switch role"})
			return true, nil
		}
		if err := m.rt.SetRole(rest); err != nil {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: err.Error()})
		} else {
			m.syncSuggestions()
			note := fmt.Sprintf("Role switched: @%s", m.rt.ActiveRole)
			if r, ok := m.rt.ActiveRoleInfo(); ok && r.Description != "" {
				note += " — " + r.Description
			}
			m.messages = append(m.messages, chatMessage{Role: "system", Content: note})
		}
		return true, nil
	case "config":
		m.messages = append(m.messages, chatMessage{Role: "system", Content: m.rt.ConfigSummary()})
		return true, nil
	case "usage":
		m.messages = append(m.messages, chatMessage{Role: "system", Content: m.rt.Agent.UsageSummary()})
		return true, nil
	case "copy":
		var content string
		for i := len(m.messages) - 1; i >= 0; i-- {
			if m.messages[i].Role == "assistant" && strings.TrimSpace(m.messages[i].Content) != "" {
				content = m.messages[i].Content
				break
			}
		}
		if content == "" {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: "No assistant reply to copy."})
			return true, nil
		}
		if err := clipboard.WriteAll(content); err != nil {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: fmt.Sprintf("Copy failed: %v", err)})
		} else {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: fmt.Sprintf("Copied last assistant reply (%d chars) to clipboard.", len([]rune(content)))})
		}
		return true, nil
	case "resume":
		if m.running {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: "A task is running; cannot resume session"})
			return true, nil
		}
		if strings.TrimSpace(rest) == "" {
			sessions := agent.ListSessions(m.rt.Store, 20)
			if len(sessions) == 0 {
				m.messages = append(m.messages, chatMessage{Role: "system", Content: "(no saved sessions)"})
				return true, nil
			}
			currentID := ""
			if m.rt.SessionLog != nil {
				currentID = m.rt.SessionLog.ID()
			}
			m.picker = &sessionPicker{sessions: sessions, selected: 0, currentID: currentID}
			m.refreshBottom()
			return true, nil
		}
		id, err := agent.ResolveSessionRef(m.rt.Store, rest)
		if err != nil {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: err.Error()})
			return true, nil
		}
		data, err := m.rt.ResumeSession(id)
		if err != nil {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: err.Error()})
			return true, nil
		}
		restored := messagesFromHistory(data.Messages)
		for i := range restored {
			if restored[i].Role == "tool" {
				restored[i].Expanded = m.expandTools
			}
		}
		m.messages = append([]chatMessage{welcomeMessageFor(m.rt, m.approvalMode())}, restored...)
		m.messages = append(m.messages, chatMessage{Role: "system", Content: fmt.Sprintf("Resumed session %s (%d messages)", data.ID, len(data.Messages))})
		if m.rt.Goal != nil {
			m.goal = m.rt.Goal.Snapshot()
		}
		m.printed = 0
		m.pendingClear = true
		m.refreshBottom()
		return true, nil
	case "model":
		if strings.TrimSpace(rest) == "" {
			if m.running {
				m.messages = append(m.messages, chatMessage{Role: "system", Content: m.rt.ModelSummary()})
				return true, nil
			}
			m.modelPicker = newModelPicker(m.rt)
			m.refreshBottom()
			return true, nil
		}
		if m.running {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: "A task is running; cannot switch model"})
			return true, nil
		}
		fields := strings.Fields(rest)
		var err error
		if len(fields) >= 2 {
			err = m.rt.SetProvider(fields[0], fields[1])
		} else {
			err = m.rt.SetModel(fields[0])
		}
		if err != nil {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: err.Error()})
		} else {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: fmt.Sprintf("Model switched: %s / %s", m.rt.Config.Provider, m.rt.Config.Model)})
		}
		return true, nil
	case "provider":
		if strings.TrimSpace(rest) == "" {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: fmt.Sprintf("Current provider: %s (%s)\nUsage: /provider openai|anthropic [model]", m.rt.Config.Provider, m.rt.Config.BaseURL)})
			return true, nil
		}
		if m.running {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: "A task is running; cannot switch provider"})
			return true, nil
		}
		fields := strings.Fields(rest)
		model := ""
		if len(fields) >= 2 {
			model = fields[1]
		}
		if err := m.rt.SetProvider(fields[0], model); err != nil {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: err.Error()})
		} else {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: fmt.Sprintf("Provider switched: %s (%s), model: %s", m.rt.Config.Provider, m.rt.Config.BaseURL, m.rt.Config.Model)})
		}
		return true, nil
	}
	return false, nil
}

// messagesFromHistory converts persisted conversation history into the TUI message list.
func messagesFromHistory(history []agent.Msg) []chatMessage {
	var out []chatMessage
	for _, m := range history {
		switch m.Role {
		case "user":
			out = append(out, chatMessage{Role: "user", Content: displayUserContent(m.Content), Images: m.Attachments})
		case "assistant":
			if strings.TrimSpace(m.Content) != "" {
				out = append(out, chatMessage{Role: "assistant", Content: m.Content})
			}
			for _, tc := range m.ToolCalls {
				out = append(out, chatMessage{
					Role:        "tool",
					ToolID:      tc.ID,
					ToolName:    tc.Name,
					ToolSummary: agent.SummarizeToolCall(tc),
					ToolStatus:  "pending",
				})
			}
		case "tool":
			idx := -1
			for i := len(out) - 1; i >= 0; i-- {
				if out[i].Role == "tool" && out[i].ToolStatus == "pending" && (out[i].ToolID == m.ToolCallID || m.ToolCallID == "") {
					idx = i
					break
				}
			}
			status := "success"
			if m.IsError {
				status = "error"
			}
			if idx >= 0 {
				out[idx].Content = m.Content
				out[idx].ToolStatus = status
				out[idx].IsError = m.IsError
			} else {
				out = append(out, chatMessage{
					Role:       "tool",
					ToolID:     m.ToolCallID,
					ToolName:   m.ToolName,
					Content:    m.Content,
					ToolStatus: status,
					IsError:    m.IsError,
				})
			}
		}
	}
	return out
}

// displayUserContent renders an expanded skill prompt back as /skill task.
func displayUserContent(content string) string {
	const marker = `<skill name="`
	idx := strings.Index(content, marker)
	if idx < 0 {
		return content
	}
	rest := content[idx+len(marker):]
	end := strings.Index(rest, `"`)
	if end <= 0 {
		return content
	}
	name := rest[:end]
	out := "/" + name
	if a := strings.Index(content, "User request: "); a >= 0 {
		if args := strings.TrimSpace(content[a+len("User request: "):]); args != "" {
			out += " " + args
		}
	}
	return out
}
