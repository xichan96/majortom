package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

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
	rt              *agent.Runtime
	ctx             context.Context
	width           int
	height          int
	viewport        viewport.Model
	input           InputModel
	renderer        *glamour.TermRenderer
	messages        []chatMessage
	styles          styles.Styles
	thinking        bool
	running         bool
	turnCancel      context.CancelFunc
	send            func(tea.Msg)
	approvalCh      chan approvalReq
	autoApprove     bool
	pending         *pendingApproval
	mouseEnabled    bool
	picker          *sessionPicker
	search          *sessionSearchState
	printed         int
	statusText      string
	ctrlCAt         time.Time
	queued          []string
	questionCh      chan questionReq
	pendingQ        *pendingQuestionState
	pendingImages   []agent.Attachment
	streamText      strings.Builder
	thinkingText    strings.Builder
	pendingClear    bool
	turnStart       time.Time
	showShortcuts   bool
	expandTools     bool
	modelPicker     *modelPicker
	setup           *setupWizard
	goal            *agent.GoalState
	todo            *agent.TodoState
	agentsOpen      bool
	agentsTasks     []agent.SubagentInfo
	agentsSel       int
	agentsExpanded  bool
	bgTasks         []agent.BackgroundTaskRecord
	bgShells        []agent.BackgroundShellInfo
	bgPanel         bgTaskPanelState
	bgTickScheduled bool
	shellRunning    bool
	intro           welcomeIntroState
	// pendingPresetConfirm is the needs-confirmation preset armed by one shift+tab press;
	// the next press confirms it (see cyclePermissionPreset).
	pendingPresetConfirm string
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
		return sm.ID + " " + sm.DisplayTitle() + fmt.Sprintf(" %d", sm.Turns)
	})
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
	if strings.TrimSpace(rt.Config.Model) == "" {
		// Fresh install: let the user configure the LLM right here instead of editing config.toml.
		m.setup = newSetupWizard(rt)
	}
	if rt.Goal != nil {
		m.goal = rt.Goal.Snapshot()
	}
	m.refreshBackgroundTasks()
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
	if rt == nil {
		return "manual"
	}
	return rt.ApprovalMode()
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
	if rt != nil {
		cwd = rt.WorkspaceDir()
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
	if !m.intro.played {
		m.intro.played = true
		if !welcomeIntroSeen() {
			m.intro.active = true
			m.intro.started = time.Now()
			markWelcomeIntroSeen()
			if m.pendingClear {
				m.pendingClear = false
				cmds = append(cmds, introWithClear())
			} else {
				cmds = append(cmds, introTick())
			}
		}
	}
	return tea.Batch(cmds...)
}

func (m *model) approvalMode() string {
	return approvalModeFor(m.rt)
}

// cycleApprovalMode cycles the approval mode (manual → auto → manual).
func (m *model) cycleApprovalMode() {
	if m.rt == nil || m.rt.Policy == nil {
		m.messages = append(m.messages, chatMessage{Role: "error", Content: "Approval policy is not enabled"})
		m.refresh()
		return
	}
	next := agent.ApprovalAuto
	if m.rt.ApprovalMode() == string(agent.ApprovalAuto) {
		next = agent.ApprovalManual
	}
	if _, err := m.rt.SetApprovalMode(string(next)); err != nil {
		m.messages = append(m.messages, chatMessage{Role: "error", Content: err.Error()})
		m.refresh()
		return
	}
	m.messages = append(m.messages, chatMessage{Role: "system", Content: fmt.Sprintf("Approval mode switched: %s (shift+tab to cycle)", next)})
	m.refresh()
}

// permissionPresetNames returns the selectable preset names in catalog order.
func permissionPresetNames(rt *agent.Runtime) []string {
	if rt == nil {
		return nil
	}
	cat := rt.PermissionCatalog()
	names := make([]string, 0, len(cat.Presets))
	for _, p := range cat.Presets {
		names = append(names, p.Name)
	}
	return names
}

// cyclePermissionPreset advances to the next selectable preset, wrapping around.
// Presets that require confirmation (yolo) are part of the cycle, but switching to
// them needs an explicit second shift+tab: the first press only arms the switch and
// prints the risk note, so a quick toggle can never silently grant blanket-allow.
// This is the single shift+tab cycle: presets carry both the permission profile
// and the approval mode, so there is no separate manual/auto toggle.
func (m *model) cyclePermissionPreset() {
	if m.rt == nil {
		return
	}
	names := permissionPresetNames(m.rt)
	if len(names) == 0 {
		return
	}
	cur := m.rt.CurrentPermissionPreset()
	idx := 0
	for i, n := range names {
		if n == cur {
			idx = i
			break
		}
	}
	for step := 1; step <= len(names); step++ {
		name := names[(idx+step)%len(names)]
		preset, ok := m.rt.PermissionPresetOption(name)
		if !ok {
			continue
		}
		confirm := false
		if preset.RequiresConfirmation && !m.rt.Config.PermissionSkipConfirmations {
			if m.pendingPresetConfirm != name {
				m.pendingPresetConfirm = name
				m.messages = append(m.messages, chatMessage{Role: "system", Content: fmt.Sprintf("Permission preset %s grants blanket allow (%s). Press shift+tab again to confirm, or use /permission %s.", name, preset.Description, name)})
				m.refresh()
				return
			}
			confirm = true
		}
		m.pendingPresetConfirm = ""
		if err := m.rt.SetPermissionPreset(name, confirm); err != nil {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: err.Error()})
			m.refresh()
			return
		}
		m.messages = append(m.messages, chatMessage{Role: "system", Content: fmt.Sprintf("Permission preset switched: %s (shift+tab to cycle)", name)})
		m.refresh()
		return
	}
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
	cwd := m.rt.WorkspaceDir()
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
		PermissionPreset: m.rt.CurrentPermissionPreset(),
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
	if m.intro.active {
		return m.welcomeIntroView()
	}
	var parts []string
	if m.thinkingText.Len() > 0 {
		// Collapsed one-line hint: the full reasoning is never dumped into the
		// dynamic area, only a running indicator with its last line.
		parts = append(parts, renderThinkingHint(m.thinkingText.String(), m.width, &m.styles))
	}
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
	if m.search != nil {
		parts = append(parts, renderSessionSearch(*m.search, m.width, m.styles))
	}
	if m.modelPicker != nil {
		parts = append(parts, renderModelPicker(*m.modelPicker, m.width, m.styles))
	}
	if m.setup != nil {
		parts = append(parts, renderSetupWizard(*m.setup, m.width, m.styles))
	}
	if m.showShortcuts {
		parts = append(parts, renderShortcutOverlay(m.width, m.styles))
	}
	if m.goal != nil && m.goal.Goal != "" && (m.goal.Status == "awaiting_approval" || m.goal.Status == "blocked" || m.goal.Status == "planning") {
		parts = append(parts, renderPlanPanel(*m.goal, m.width, m.styles))
	}
	if m.todo != nil && todoHasOpenTasks(*m.todo) {
		parts = append(parts, renderTodoPanel(*m.todo, m.width, m.styles))
	}
	if m.agentsOpen {
		parts = append(parts, renderAgentsPanel(m.agentsTasks, m.agentsSel, m.agentsExpanded, m.width, m.styles))
	}
	if len(m.pendingImages) > 0 {
		parts = append(parts, renderPendingImages(m.pendingImages, m.width, m.styles))
	}
	parts = append(parts, m.inputAreaView())
	if panel := renderBackgroundTasksPanelWithItems(m.bgTasks, m.bgShells, m.bgPanel, m.width, m.styles); panel != "" {
		parts = append(parts, panel)
	}
	return strings.Join(parts, "\n")
}

// Update wraps update: after every state change, newly appended messages are printed to the terminal scrollback.
func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	nm, cmd := m.update(msg)
	mm := nm.(*model)
	if mm.intro.active {
		return mm, cmd
	}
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
		m.input.SetWidth(tw)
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

	case searchResumedMsg:
		m.applySearchResume(msg)
		m.refresh()
		return m, nil

	case agentsTickMsg:
		if m.agentsOpen {
			m.refreshAgents()
			m.refreshBottom()
			return m, m.agentsTick()
		}
		return m, nil

	case bgTasksTickMsg:
		m.bgTickScheduled = false
		m.refreshBackgroundTasks()
		return m, m.backgroundTasksTick()

	case opEventMsg:
		m.handleOpEvent(msg.ev)
		m.refreshBackgroundTasks()
		m.refresh()
		return m, m.backgroundTasksTick()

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
		m.refreshBackgroundTasks()
		if tick := m.backgroundTasksTick(); tick != nil {
			if rearm != nil {
				rearm = tea.Batch(rearm, tick)
			} else {
				rearm = tick
			}
		}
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

	case introTickMsg:
		if m.intro.active {
			if welcomeIntroFinished(m.intro.started) {
				m.intro.active = false
				return m, nil
			}
			return m, introTick()
		}
		return m, nil

	case tea.KeyMsg:
		if m.intro.active {
			m.intro.active = false
			return m, nil
		}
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
	case "thinking_delta":
		// Thinking is rendered as a collapsed one-line hint in the dynamic area; it
		// never enters the assistant body or the scrollback transcript.
		m.thinkingText.WriteString(ev.Content)
	case "assistant":
		m.streamText.Reset()
		m.thinkingText.Reset()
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
