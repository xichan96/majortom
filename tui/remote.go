package tui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbles/textarea"
	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/lipgloss"
	"github.com/xichan96/majortom/tui/styles"
)

// Remote TUI 客户端：通过 WebSocket 连接 majortom web 服务（与网页端共享会话）。
type remoteMsg map[string]any

type remoteSessionsMsg struct {
	sessions []agent.SessionMeta
	query    string
	err      error
}

type remoteApproval struct {
	id         string
	req        agent.ApprovalRequest
	selected   int
	showDetail bool
}

type remoteQuestion struct {
	id       string
	items    []agent.QuestionItem
	idx      int
	selected int
	checked  map[int]bool
	answers  map[string]string
}

type remoteModel struct {
	baseURL, sessionID                            string
	conn                                          *websocket.Conn
	sendMsg                                       func(tea.Msg)
	width, height                                 int
	provider, model, role, mode                   string
	dataDir, usage, cwd, branch                   string
	promptTok, completion, ctxTokens, ctxWindow   int
	turnStart                                     time.Time
	reasoning                                     string
	costUSD                                       float64
	permission                                    string
	models                                        []agent.ModelInfo
	ctrlCAt                                       time.Time
	showShortcuts, expandTools                    bool
	picker                                        *sessionPicker
	modelPicker                                   *modelPicker
	goal                                          *agent.GoalState
	planMode, agentsOpen                          bool
	agentsTasks                                   []agent.SubagentInfo
	agentsSel                                     int
	agentsExpanded                                bool
	input                                         InputModel
	stream                                        strings.Builder
	thinking                                      bool
	statusText                                    string
	history                                       []chatMessage
	transcript                                    []chatMessage
	sized, ready, welcomed, needsClear, skipPrint bool
	intro                                         welcomeIntroState
	approval                                      *remoteApproval
	question                                      *remoteQuestion
}

func newRemoteModel(baseURL, sessionID string) *remoteModel {
	// 复用 InputModel 与 render 样式
	m := &remoteModel{baseURL: strings.TrimRight(baseURL, "/"), sessionID: sessionID, width: 100, height: 30, needsClear: true}
	m.input = NewInput(DefaultSuggestions())
	applyTextareaStyles(&m.input, renderStyles)
	m.input.TextInput.SetWidth(80)
	setInputPlaceholder(&m.input, m.width)
	return m
}

func (m *remoteModel) writeJSON(v any) {
	if m.conn != nil {
		_ = m.conn.WriteJSON(v)
	}
}

func (m *remoteModel) Init() tea.Cmd {
	return tea.Batch(textarea.Blink, func() tea.Msg {
		return m.connect()
	})
}

func (m *remoteModel) connect() tea.Msg {
	// 默认连接最近会话，和网页端共享
	if m.sessionID == "" {
		if resp, err := http.Get(m.baseURL + "/api/sessions"); err == nil {
			defer resp.Body.Close()
			var out struct {
				Sessions []agent.SessionMeta `json:"sessions"`
			}
			if json.NewDecoder(resp.Body).Decode(&out) == nil && len(out.Sessions) > 0 {
				m.sessionID = out.Sessions[0].ID
			}
		}
	}
	if m.sessionID != "" {
		if resp, err := http.Get(m.baseURL + "/api/sessions/" + url.PathEscape(m.sessionID)); err == nil {
			defer resp.Body.Close()
			var data struct {
				Messages []agent.Msg `json:"messages"`
			}
			if json.NewDecoder(resp.Body).Decode(&data) == nil {
				m.history = messagesFromHistory(data.Messages)
			}
		}
	}
	conn, err := dialRemoteWS(m.baseURL, m.sessionID)
	if err != nil {
		return remoteMsg{"type": "connect_error", "error": err.Error()}
	}
	m.conn = conn
	m.startReader(conn)
	return remoteMsg{"type": "connected"}
}

func dialRemoteWS(baseURL, sessionID string) (*websocket.Conn, error) {
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, err
	}
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	u.Path = "/api/v1/ws"
	q := u.Query()
	if sessionID != "" {
		q.Set("session_id", sessionID)
	}
	u.RawQuery = q.Encode()
	conn, _, err := websocket.DefaultDialer.Dial(u.String(), nil)
	if err != nil {
		return nil, err
	}
	return conn, nil
}

func (m *remoteModel) startReader(conn *websocket.Conn) {
	go func() {
		for {
			var msg map[string]any
			if err := conn.ReadJSON(&msg); err != nil {
				m.sendMsg(remoteMsg{"type": "connect_error", "conn": conn, "error": "Connection closed: " + err.Error()})
				return
			}
			msg["conn"] = conn
			m.sendMsg(remoteMsg(msg))
		}
	}()
}

func (m *remoteModel) fetchSessionsCmd(query string) tea.Cmd {
	return func() tea.Msg {
		resp, err := http.Get(m.baseURL + "/api/sessions")
		if err != nil {
			return remoteSessionsMsg{err: err, query: query}
		}
		defer resp.Body.Close()
		var out struct {
			Sessions []agent.SessionMeta `json:"sessions"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			return remoteSessionsMsg{err: err, query: query}
		}
		return remoteSessionsMsg{sessions: out.Sessions, query: query}
	}
}

func (m *remoteModel) switchSessionCmd(id string) tea.Cmd {
	return func() tea.Msg {
		var hist []chatMessage
		if resp, err := http.Get(m.baseURL + "/api/sessions/" + url.PathEscape(id)); err != nil {
			return remoteMsg{"type": "message", "role": "error", "content": "Failed to resume session: " + err.Error()}
		} else {
			defer resp.Body.Close()
			var data struct {
				Messages []agent.Msg `json:"messages"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&data); err == nil {
				hist = messagesFromHistory(data.Messages)
			}
		}
		conn, err := dialRemoteWS(m.baseURL, id)
		if err != nil {
			return remoteMsg{"type": "connect_error", "error": err.Error()}
		}
		old := m.conn
		m.conn = conn
		m.sessionID = id
		m.history = hist
		m.transcript = nil
		m.welcomed = false
		m.ready = false
		m.needsClear = true
		m.skipPrint = true
		m.picker = nil
		if old != nil {
			_ = old.Close()
		}
		m.startReader(conn)
		return remoteMsg{"type": "resumed"}
	}
}

func (m *remoteModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case remoteTickMsg:
		if m.thinking {
			return m, m.spinnerTick()
		}
		return m, nil
	case remoteMsg:
		return m.handleRemote(msg)
	case agentsTickMsg:
		if m.agentsOpen {
			m.writeJSON(map[string]any{"type": "agents_list"})
			return m, m.remoteAgentsTick()
		}
		return m, nil
	case remoteSessionsMsg:
		if msg.err != nil {
			return m, m.emit(chatMessage{Role: "error", Content: "Failed to list sessions: " + msg.err.Error()})
		}
		if len(msg.sessions) == 0 {
			return m, m.emit(chatMessage{Role: "system", Content: "(no saved sessions)"})
		}
		sel := 0
		for i, sm := range msg.sessions {
			if sm.ID == m.sessionID {
				sel = i
				break
			}
		}
		m.picker = &sessionPicker{sessions: msg.sessions, selected: sel, currentID: m.sessionID, query: msg.query}
		return m, nil
	case tea.WindowSizeMsg:
		// 忽略部分 pty 上报的 0x0 尺寸
		oldWidth := m.width
		if msg.Width > 0 {
			m.width = msg.Width
			m.sized = true
		}
		if msg.Height > 0 {
			m.height = msg.Height
		}
		tw := m.width - 12
		if tw < 20 {
			tw = 20
		}
		m.input.SetWidth(tw)
		setInputPlaceholder(&m.input, m.width)
		if m.ready && !m.welcomed {
			return m, m.welcomeCmd()
		}
		if m.welcomed && m.width != oldWidth {
			// 手机竖屏/旋转或窗口缩放后，按新宽度重绘历史，避免旧行溢出。
			return m, m.repaint()
		}
		return m, nil
	case introTickMsg:
		return m.handleIntroTick()
	case tea.KeyMsg:
		if m.intro.active {
			m.intro.active = false
			return m, m.welcomeCmd()
		}
		return m.handleKey(msg)
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

func (m *remoteModel) handleRemote(msg remoteMsg) (tea.Model, tea.Cmd) {
	if conn, ok := msg["conn"].(*websocket.Conn); ok && m.conn != nil && conn != m.conn {
		return m, nil // 旧连接关闭产生的迟到消息
	}
	typ, _ := msg["type"].(string)
	str := func(k string) string { v, _ := msg[k].(string); return v }
	switch typ {
	case "connected", "resumed":
		return m, nil
	case "connect_error":
		return m, m.emit(chatMessage{Role: "error", Content: str("error")})
	case "ready":
		m.sessionID = str("session_id")
		m.provider, m.model, m.role, m.mode, m.dataDir, m.usage = str("provider"), str("model"), str("role"), str("approval_mode"), str("data_dir"), str("usage")
		if v := str("cwd"); v != "" {
			m.cwd = v
		}
		m.branch = str("branch")
		if v, ok := msg["prompt_tokens"].(float64); ok {
			m.promptTok = int(v)
		}
		if v, ok := msg["completion_tokens"].(float64); ok {
			m.completion = int(v)
		}
		if v, ok := msg["context_tokens"].(float64); ok {
			m.ctxTokens = int(v)
		}
		if v, ok := msg["context_window"].(float64); ok {
			m.ctxWindow = int(v)
		}
		if v, ok := msg["cost_usd"].(float64); ok {
			m.costUSD = v
		}
		m.reasoning = str("reasoning")
		m.permission = str("permission")
		if raw, ok := msg["models"]; ok {
			var models []agent.ModelInfo
			if b, err := json.Marshal(raw); err == nil {
				_ = json.Unmarshal(b, &models)
				m.models = models
			}
		}
		if v, ok := msg["plan_mode"].(bool); ok {
			m.planMode = v
		}
		if raw, ok := msg["goal"]; ok && raw != nil {
			var goal agent.GoalState
			if b, err := json.Marshal(raw); err == nil && json.Unmarshal(b, &goal) == nil {
				m.goal = &goal
			}
		} else {
			m.goal = nil
		}
		if _, ok := msg["skills"]; ok {
			var skills []agent.Skill
			if raw, err := json.Marshal(msg["skills"]); err == nil {
				_ = json.Unmarshal(raw, &skills)
			}
			var roles []agent.Role
			if raw, err := json.Marshal(msg["roles"]); err == nil {
				_ = json.Unmarshal(raw, &roles)
			}
			m.input.Suggestions = buildSuggestions(skills, roles)
		}
		m.ready = true
		if m.sized && !m.welcomed {
			return m, m.welcomeCmd()
		}
		return m, nil
	case "event":
		kind := str("kind")
		switch kind {
		case "assistant_delta":
			m.stream.WriteString(str("content"))
			return m, nil
		case "assistant":
			m.stream.Reset()
			return m, m.emit(chatMessage{Role: "assistant", Content: str("content")})
		case "cleared":
			m.transcript = nil
			m.history = nil
			m.welcomed = false
			m.needsClear = true
			m.skipPrint = true
			m.intro.played = true
			return m, nil
		case "notice":
			return m, m.emit(chatMessage{Role: "system", Content: str("content")})
		case "plan":
			if raw, ok := msg["goal"]; ok && raw != nil {
				var goal agent.GoalState
				if b, err := json.Marshal(raw); err == nil && json.Unmarshal(b, &goal) == nil {
					m.goal = &goal
				}
			}
			if m.goal != nil && m.goal.Status == "awaiting_approval" {
				return m, m.emit(chatMessage{Role: "system", Content: "Plan ready for approval: /plan approve to execute · /plan cancel to discard · /plan show for details"})
			}
			return m, nil
		case "tool_call":
			// 兜底：工具调用开始前先把仍在流式显示的文本固化到滚动区，
			// 保持文本与工具卡片的真实先后顺序。
			var flushCmd tea.Cmd
			if m.stream.Len() > 0 {
				if txt := strings.TrimSpace(m.stream.String()); txt != "" {
					flushCmd = m.emit(chatMessage{Role: "assistant", Content: txt})
				}
				m.stream.Reset()
			}
			if strings.EqualFold(str("tool_name"), "question") || strings.HasPrefix(str("summary"), "question(") {
				m.statusText = ""
				return m, flushCmd
			}
			if str("summary") != "" {
				m.statusText = "Running " + str("summary")
			} else {
				m.statusText = "Running " + str("tool_name")
			}
			return m, flushCmd
		case "shell_result":
			isErr, _ := msg["is_error"].(bool)
			return m, m.emit(chatMessage{Role: "shell_result", Content: str("content"), IsError: isErr})
		case "tool_result":
			m.statusText = ""
			status := "success"
			if b, _ := msg["is_error"].(bool); b {
				status = "error"
			}
			return m, m.emit(chatMessage{Role: "tool", ToolName: str("tool_name"), ToolSummary: str("summary"), Content: str("content"), ToolStatus: status, IsError: status == "error", Expanded: m.expandTools})
		}
	case "agents":
		if raw, ok := msg["tasks"]; ok {
			var tasks []agent.SubagentInfo
			if b, err := json.Marshal(raw); err == nil {
				_ = json.Unmarshal(b, &tasks)
				m.agentsTasks = tasks
			}
			if m.agentsSel >= len(m.agentsTasks) {
				m.agentsSel = len(m.agentsTasks) - 1
			}
			if m.agentsSel < 0 {
				m.agentsSel = 0
			}
		}
		return m, nil
	case "message":
		role := "system"
		if str("role") == "error" {
			role = "error"
		}
		return m, m.emit(chatMessage{Role: role, Content: str("content")})
	case "done":
		m.thinking = false
		m.turnStart = time.Time{}
		m.stream.Reset()
		m.statusText = ""
		return m, nil
	case "approval_request":
		req := agent.ApprovalRequest{Title: str("title"), Device: str("device"), Detail: str("detail")}
		dd, _ := msg["default_deny"].(bool)
		ar, _ := msg["allow_remember"].(bool)
		req.DefaultDeny, req.AllowRemember = dd, ar
		sel := 0
		if dd {
			sel = len(approvalOptions(req)) - 1
		}
		m.approval = &remoteApproval{id: str("request_id"), req: req, selected: sel}
		return m, nil
	case "question_request":
		raw, _ := json.Marshal(msg["questions"])
		var qs []agent.QuestionItem
		_ = json.Unmarshal(raw, &qs)
		m.question = &remoteQuestion{id: str("request_id"), items: qs, answers: map[string]string{}}
		return m, nil
	}
	return m, nil
}

// printCmd 将历史消息写入终端滚动区，并按当前终端宽度硬换行。
func (m *remoteModel) printCmd(txt string) tea.Cmd {
	if strings.TrimSpace(txt) == "" {
		return nil
	}
	return tea.Println(wrapTerminalLines(txt, m.width))
}

// emit 记录并打印一条消息；记录用于终端宽度变化时按新宽度重绘。
func (m *remoteModel) emit(msg chatMessage) tea.Cmd {
	m.transcript = append(m.transcript, msg)
	if m.skipPrint || m.intro.active {
		return nil
	}
	txt := renderSingleMessage(msg, m.width, newMarkdownRenderer(m.width), "", &renderStyles)
	if strings.TrimSpace(txt) == "" {
		return nil
	}
	// 消息块之间保留一个空行
	return m.printCmd("\n" + txt)
}

func (m *remoteModel) welcomeSubtitle() string {
	return welcomeSubtitle(m.provider, m.model, m.mode)
}

// renderScrollback 渲染欢迎框与完整历史（按当前终端宽度）。
func (m *remoteModel) renderScrollback() string {
	loc := shortenHomePath(m.cwd)
	if loc != "" && m.branch != "" {
		loc += " (" + m.branch + ")"
	}
	parts := []string{renderWelcomeBanner(m.welcomeSubtitle(), loc, m.width, &renderStyles)}
	for _, msg := range m.transcript {
		txt := renderSingleMessage(msg, m.width, newMarkdownRenderer(m.width), "", &renderStyles)
		if strings.TrimSpace(txt) == "" {
			continue
		}
		sep := "\n\n"
		parts = append(parts, sep+txt)
	}
	return strings.Join(parts, "")
}

// printWelcome 在拿到真实终端宽度后再打印欢迎框和历史消息，避免窄屏下按默认宽度渲染。
func (m *remoteModel) printWelcome() tea.Cmd {
	if !m.ready || !m.sized || m.welcomed {
		return nil
	}
	m.welcomed = true
	if len(m.transcript) == 0 && len(m.history) > 0 {
		m.transcript = append([]chatMessage(nil), m.history...)
	}
	return m.printCmd(m.renderScrollback())
}

// welcomeCmd 打印欢迎与历史；/clear 后需要先清屏+清 scrollback。
func (m *remoteModel) welcomeCmd() tea.Cmd {
	if !m.ready || !m.sized || m.welcomed || m.intro.active {
		return nil
	}
	if !m.intro.played && !welcomeIntroSeen() {
		return m.startIntro()
	}
	m.intro.played = true
	cmd := m.printWelcome()
	if cmd == nil {
		return nil
	}
	m.skipPrint = false
	if m.needsClear {
		m.needsClear = false
		return tea.Sequence(func() tea.Msg { return tea.ClearScreen() }, cmd)
	}
	return cmd
}

// repaint 清屏并清空 scrollback 后按新宽度重绘历史。
func (m *remoteModel) repaint() tea.Cmd {
	if !m.sized || !m.ready {
		return nil
	}
	printCmd := m.printCmd(m.renderScrollback())
	if printCmd == nil {
		return nil
	}
	return tea.Sequence(func() tea.Msg { return tea.ClearScreen() }, printCmd)
}

func (m *remoteModel) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.approval != nil {
		opts := approvalOptions(m.approval.req)
		n := len(opts)
		key := strings.ToLower(msg.String())
		switch key {
		case "up", "k":
			m.approval.selected = (m.approval.selected - 1 + n) % n
			return m, nil
		case "down", "j", "tab":
			m.approval.selected = (m.approval.selected + 1) % n
			return m, nil
		case "enter":
			return m, m.sendApproval(opts[m.approval.selected].Decision)
		case "d":
			m.approval.showDetail = !m.approval.showDetail
			return m, nil
		case "1", "2", "3", "4", "5", "6", "7", "8", "9":
			if idx := parseOptionIndex(key, n); idx >= 0 {
				return m, m.sendApproval(opts[idx].Decision)
			}
			return m, nil
		case "y":
			return m, m.sendApproval(agent.ApprovalDecision{Allowed: true, Scope: "once"})
		case "s":
			if m.approval.req.AllowRemember {
				return m, m.sendApproval(agent.ApprovalDecision{Allowed: true, Scope: "session"})
			}
		case "a":
			if m.approval.req.AllowRemember {
				return m, m.sendApproval(agent.ApprovalDecision{Allowed: true, Scope: "always"})
			}
		case "n", "esc":
			return m, m.sendApproval(agent.ApprovalDecision{Allowed: false, Scope: "once"})
		case "ctrl+c":
			return m, m.sendApproval(agent.ApprovalDecision{Allowed: false, Scope: "once"})
		}
		return m, nil
	}
	if m.showShortcuts {
		switch msg.String() {
		case "esc", "escape", "?", "enter", "q":
			m.showShortcuts = false
		}
		return m, nil
	}
	if m.agentsOpen {
		switch msg.String() {
		case "up", "k":
			if m.agentsSel > 0 {
				m.agentsSel--
			}
			return m, nil
		case "down", "j":
			if m.agentsSel < len(m.agentsTasks)-1 {
				m.agentsSel++
			}
			return m, nil
		case "enter":
			m.agentsExpanded = !m.agentsExpanded
			return m, nil
		case "c":
			if m.agentsSel >= 0 && m.agentsSel < len(m.agentsTasks) {
				it := m.agentsTasks[m.agentsSel]
				if it.Status == "running" {
					m.writeJSON(map[string]any{"type": "agents_cancel", "task_id": it.TaskID})
				}
			}
			return m, nil
		case "r":
			m.writeJSON(map[string]any{"type": "agents_list"})
			return m, nil
		case "esc", "escape", "q", "ctrl+c":
			m.agentsOpen = false
			return m, nil
		}
		return m, nil
	}
	if m.modelPicker != nil {
		switch msg.Type {
		case tea.KeyUp:
			if m.modelPicker.selected > 0 {
				m.modelPicker.selected--
			}
			return m, nil
		case tea.KeyDown:
			vis := m.modelPicker.visible()
			if m.modelPicker.selected < len(vis)-1 {
				m.modelPicker.selected++
			}
			return m, nil
		case tea.KeyBackspace:
			if m.modelPicker.query != "" {
				r := []rune(m.modelPicker.query)
				m.modelPicker.query = string(r[:len(r)-1])
				m.modelPicker.selected = 0
			}
			return m, nil
		case tea.KeyRunes:
			m.modelPicker.query += string(msg.Runes)
			m.modelPicker.selected = 0
			return m, nil
		}
		switch msg.String() {
		case "ctrl+u":
			m.modelPicker.query = ""
			m.modelPicker.selected = 0
			return m, nil
		case "enter":
			mi, ok := m.modelPicker.selectedModel()
			m.modelPicker = nil
			if ok {
				m.writeJSON(map[string]any{"type": "command", "text": "/model " + mi.Provider + " " + mi.ID})
			}
			return m, nil
		case "esc", "escape", "ctrl+c":
			m.modelPicker = nil
			return m, nil
		}
		return m, nil
	}
	if m.picker != nil {
		switch msg.Type {
		case tea.KeyUp:
			if m.picker.selected > 0 {
				m.picker.selected--
			}
			return m, nil
		case tea.KeyDown:
			vis := m.picker.visible()
			if m.picker.selected < len(vis)-1 {
				m.picker.selected++
			}
			return m, nil
		case tea.KeyBackspace:
			if m.picker.query != "" {
				r := []rune(m.picker.query)
				m.picker.query = string(r[:len(r)-1])
				m.picker.selected = 0
			}
			return m, nil
		case tea.KeyRunes:
			m.picker.query += string(msg.Runes)
			m.picker.selected = 0
			return m, nil
		}
		switch msg.String() {
		case "ctrl+u":
			m.picker.query = ""
			m.picker.selected = 0
			return m, nil
		case "enter":
			sm, ok := m.picker.selectedSession()
			if !ok {
				return m, nil
			}
			m.picker = nil
			return m, m.switchSessionCmd(sm.ID)
		case "esc", "escape", "ctrl+c":
			m.picker = nil
			return m, nil
		}
		return m, nil
	}
	if msg.String() != "ctrl+c" {
		m.ctrlCAt = time.Time{}
	}
	switch msg.String() {
	case "ctrl+c":
		if m.question != nil {
			m.writeJSON(map[string]any{"type": "question_response", "request_id": m.question.id, "answers": map[string]string{}})
			m.question = nil
			return m, nil
		}
		if m.thinking {
			m.writeJSON(map[string]any{"type": "interrupt"})
			m.statusText = "Interrupting…"
			return m, nil
		}
		if !m.ctrlCAt.IsZero() && time.Since(m.ctrlCAt) <= 2*time.Second {
			return m, tea.Quit
		}
		m.ctrlCAt = time.Now()
		return m, m.emit(chatMessage{Role: "system", Content: "Press Ctrl+C again to quit (or /exit)."})
	case "ctrl+d":
		return m, tea.Quit
	case "ctrl+o":
		m.expandTools = !m.expandTools
		for i := range m.transcript {
			if m.transcript[i].Role == "tool" {
				m.transcript[i].Expanded = m.expandTools
			}
		}
		for i := range m.history {
			if m.history[i].Role == "tool" {
				m.history[i].Expanded = m.expandTools
			}
		}
		return m, m.repaint()
	case "?":
		if strings.TrimSpace(m.input.Value()) == "" && m.question == nil {
			m.showShortcuts = true
			return m, nil
		}
	case "esc":
		if m.question != nil {
			m.writeJSON(map[string]any{"type": "question_response", "request_id": m.question.id, "answers": map[string]string{}})
			m.question = nil
			return m, nil
		}
	case "alt+enter", "ctrl+j", "shift+enter":
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(tea.KeyMsg{Type: tea.KeyEnter})
		return m, cmd
	}
	if m.question != nil {
		if m.question.idx < len(m.question.items) {
			q := m.question.items[m.question.idx]
			if len(q.Options) > 0 {
				switch msg.Type {
				case tea.KeyUp:
					n := len(q.Options)
					m.question.selected = (clampQuestionSelected(m.question.selected, n) - 1 + n) % n
					return m, nil
				case tea.KeyDown:
					n := len(q.Options)
					m.question.selected = (clampQuestionSelected(m.question.selected, n) + 1) % n
					return m, nil
				case tea.KeySpace:
					if q.MultiSelect && strings.TrimSpace(m.input.Value()) == "" {
						if m.question.checked == nil {
							m.question.checked = map[int]bool{}
						}
						sel := clampQuestionSelected(m.question.selected, len(q.Options))
						m.question.checked[sel] = !m.question.checked[sel]
						return m, nil
					}
				}
			}
		}
		if msg.Type == tea.KeyEnter {
			q := m.question.items[m.question.idx]
			val := strings.TrimSpace(m.input.Value())
			if val != "" {
				val = resolveQuestionAnswer(q, val)
			} else if len(q.Options) > 0 {
				val = selectedQuestionAnswer(q, m.question.selected, m.question.checked)
			}
			m.question.answers[q.ID] = val
			m.input.SetValue("")
			m.question.idx++
			m.question.selected = 0
			m.question.checked = nil
			if m.question.idx >= len(m.question.items) {
				m.writeJSON(map[string]any{"type": "question_response", "request_id": m.question.id, "answers": m.question.answers})
				m.question = nil
			}
			return m, nil
		}
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	}
	if msg.Type == tea.KeyEnter {
		t := strings.TrimSpace(m.input.Value())
		if t == "" {
			return m, nil
		}
		m.input.SetValue("")
		m.input.TextInput.SetHeight(1)
		if t == "/exit" || t == "/quit" {
			return m, tea.Quit
		}
		if strings.HasPrefix(t, "!") {
			cmd := strings.TrimSpace(strings.TrimPrefix(t, "!"))
			inContext := true
			if strings.HasPrefix(cmd, "!") {
				inContext = false
				cmd = strings.TrimSpace(strings.TrimPrefix(cmd, "!"))
			}
			if cmd == "" {
				return m, nil
			}
			m.writeJSON(map[string]any{"type": "shell", "text": cmd, "in_context": inContext})
			return m, m.emit(chatMessage{Role: "shell", Content: cmd})
		}
		if strings.HasPrefix(t, "/") && !strings.HasPrefix(t, "/dev") && looksLikeSlashCommand(t) {
			lower := strings.ToLower(t)
			if strings.EqualFold(t, "/theme") || strings.HasPrefix(lower, "/theme ") {
				return m, m.handleThemeCommand(t)
			}
			if lower == "/agents" || lower == "/subagents" {
				m.agentsOpen = true
				m.agentsExpanded = false
				m.agentsSel = 0
				m.writeJSON(map[string]any{"type": "agents_list"})
				return m, m.remoteAgentsTick()
			}
			if lower == "/model" {
				if len(m.models) == 0 {
					return m, m.emit(chatMessage{Role: "system", Content: "Model list not ready yet; try again or use /model <name>."})
				}
				sel := 0
				for i, mi := range m.models {
					if strings.EqualFold(mi.Provider, m.provider) && strings.EqualFold(mi.ID, m.model) {
						sel = i
						break
					}
				}
				m.modelPicker = &modelPicker{models: m.models, selected: sel, currentProvider: m.provider, currentModel: m.model}
				return m, nil
			}
			if lower == "/resume" || strings.HasPrefix(lower, "/resume ") {
				_, rest := agent.SplitSlashCommand(t)
				return m, m.fetchSessionsCmd(strings.TrimSpace(rest))
			}
			m.writeJSON(map[string]any{"type": "command", "text": t})
		} else {
			m.thinking = true
			m.turnStart = time.Now()
			cmd := m.emit(chatMessage{Role: "user", Content: t})
			m.writeJSON(map[string]any{"type": "chat", "text": t})
			return m, tea.Batch(cmd, m.spinnerTick())
		}
		return m, nil
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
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

func (m *remoteModel) View() string {
	if m.intro.active {
		return m.introView()
	}
	var parts []string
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
	if m.modelPicker != nil {
		parts = append(parts, renderModelPicker(*m.modelPicker, m.width, m.stylesVal()))
	}
	if m.showShortcuts {
		parts = append(parts, renderShortcutOverlay(m.width, m.stylesVal()))
	}
	if m.goal != nil && m.goal.Goal != "" && (m.goal.Status == "awaiting_approval" || m.goal.Status == "blocked" || m.goal.Status == "planning") {
		parts = append(parts, renderPlanPanel(*m.goal, m.width, m.stylesVal()))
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
	return strings.Join(parts, "\n")
}

func (m *remoteModel) stylesVal() styles.Styles { return renderStyles }

// RunRemote 启动连接远端 majortom web 服务的 TUI 客户端。
func RunRemote(baseURL, sessionID string) error {
	m := newRemoteModel(baseURL, sessionID)
	p := tea.NewProgram(m)
	m.sendMsg = p.Send
	_, err := p.Run()
	return err
}
