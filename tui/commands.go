package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/atotto/clipboard"
	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/appdto"
	"github.com/xichan96/majortom/tui/styles"
)

// isLocalCommand reports whether text names a built-in slash command handled by
// handleLocalCommand. Inputs that merely start with "/" (absolute paths such as
// /Users/me/project, or /dev/null) are not commands and stay plain chat text.
func isLocalCommand(text string) bool {
	name, ok := slashCommandName(text)
	if !ok {
		return false
	}
	switch strings.ToLower(name) {
	case "exit", "quit", "help", "init", "clear", "attach", "image", "detach", "unattach",
		"trace", "notes", "skills", "extensions", "tools", "rules", "trust", "permission", "reasoning",
		"compact", "summary", "policy", "mouse", "plan", "agents", "subagents", "tasks", "theme", "cd", "cwd",
		"mode", "roles", "role", "config", "usage", "copy", "resume", "search", "model", "provider", "setup", "key", "baseurl":
		return true
	}
	return false
}

func (m *model) handleLocalCommand(text string) (bool, tea.Cmd) { //nolint:gocognit,gocyclo,funlen // moved verbatim from model.go; pre-existing complexity
	cmdName, rest := agent.SplitSlashCommand(text)
	switch strings.ToLower(cmdName) {
	case "exit", "quit":
		return true, tea.Quit
	case "help":
		m.messages = append(m.messages, chatMessage{Role: "system", Content: strings.TrimSpace(`Commands:
  /help                    Show help
  /skills                  List available skills (invoke via /<skill> <task>)
  /extensions              List installed extensions and their tools
  /skill <name> <task>     Invoke a skill
  /model [name]            View or switch model (also /model <provider> <model>)
  /provider [name] [model] View or switch provider (openai / anthropic)
  /setup                   Configure the LLM interactively (provider / base_url / model / api_key)
  /key [api_key]           View or set the API key (saved to config.toml)
  /baseurl [url]           View or set the provider base URL (saved to config.toml)
  /tools                   List available tools
  /config                  View current config (keys masked)
  /trace                   Show last turn tool-chain profile
  /clear                   Clear current conversation context (keeps saved notes)
  /compact [focus]         Compact conversation history into a structured summary
  /summary [clear]         Show the current compaction summary, or drop it (history kept)
  /plan [status|show|on|off|approve|cancel] Plan mode & goal plan approval
  /agents                  Open subagent tasks panel (list/cancel supported)
  /tasks                   Open background tasks panel (list/cancel supported)
  /resume [index|id]       Resume a saved session (filter supported)
  /search [query]          Full-text search across saved sessions
  /model                   Open searchable model picker
  /reasoning [level]       View/set reasoning effort (off/low/medium/high/xhigh)
  /permission [profile]    View/switch permission profile (readonly/ask/auto/full)
  /rules                   View loaded global/project rules
  /init                    Analyze project and create/update rules (.mjt/AGENTS.md)
  /trust [status|on|off]   Trust/untrust current project rules
  /cd [dir]                Show or switch the working directory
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
  ctrl+p Cycle permission preset (readonly / ask / auto)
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
	case "extensions":
		m.messages = append(m.messages, chatMessage{Role: "system", Content: m.rt.ExtensionsSummary()})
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
	case "summary":
		sub := strings.ToLower(strings.TrimSpace(rest))
		if sub == "clear" || sub == "reset" || sub == "drop" {
			if m.running {
				m.messages = append(m.messages, chatMessage{Role: "error", Content: "A task is running; cannot change the compaction summary"})
				return true, nil
			}
			if m.rt.ClearSummaryNow(context.Background()) {
				m.messages = append(m.messages, chatMessage{Role: "system", Content: "Compaction summary cleared (conversation history kept)."})
			} else {
				m.messages = append(m.messages, chatMessage{Role: "error", Content: "Could not clear the compaction summary."})
			}
			return true, nil
		}
		sum, ok := m.rt.SummaryNow(context.Background())
		if !ok {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: "Could not read the compaction summary."})
			return true, nil
		}
		sum = strings.TrimSpace(sum)
		if sum == "" {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: "(no compaction summary)"})
		} else {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: "Current compaction summary:\n" + sum})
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
	case "tasks":
		f := strings.Fields(rest)
		if len(f) >= 2 && strings.EqualFold(f[0], "cancel") {
			sessionID := m.rt.ActiveSessionID()
			rec, err := m.rt.CancelBackgroundTask(sessionID, f[1])
			role := "system"
			content := fmt.Sprintf("background task %s: %s", rec.ID, rec.Status)
			if err != nil {
				if shellErr := m.rt.CancelBackgroundShell(sessionID, f[1]); shellErr == nil {
					content = fmt.Sprintf("background shell %s: killed", f[1])
				} else {
					role = "error"
					content = err.Error()
				}
			}
			m.messages = append(m.messages, chatMessage{Role: role, Content: content})
			return true, nil
		}
		if trimmed := strings.TrimSpace(rest); trimmed != "" && !strings.EqualFold(trimmed, "list") {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: "Usage: /tasks | /tasks list | /tasks cancel <task_id>"})
			return true, nil
		}
		if strings.EqualFold(strings.TrimSpace(rest), "list") {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: m.rt.FormatBackgroundTasks(m.rt.ActiveSessionID())})
			return true, nil
		}
		m.refreshBackgroundTasks()
		m.bgPanel.open = true
		m.bgPanel.expanded = false
		m.bgPanel.sel = 0
		m.bgPanel.clamp(m.bgItems())
		return true, m.backgroundTasksTick()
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
	case "cd", "cwd":
		if strings.TrimSpace(rest) == "" {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: "Working directory: " + m.rt.WorkspaceDir() + "\nUsage: /cd <dir> (relative paths resolve against the current directory)"})
			return true, nil
		}
		if m.running {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: "A task is running; cannot switch the working directory"})
			return true, nil
		}
		abs, err := m.rt.SetWorkspace(rest)
		if err != nil {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: err.Error()})
			return true, nil
		}
		m.syncSuggestions()
		m.messages = append(m.messages, chatMessage{Role: "system", Content: "Working directory switched to: " + abs})
		return true, nil
	case "mode":
		if m.rt.Policy == nil {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: "Approval policy is not enabled"})
			return true, nil
		}
		if strings.TrimSpace(rest) == "" {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: fmt.Sprintf("Current approval mode: %s\nUsage: /mode manual|auto\n  manual: allow runs automatically; prompt/forbidden asks for confirmation (forbidden defaults to deny)\n  auto: allow/prompt run automatically; forbidden is denied", m.rt.ApprovalMode())})
			return true, nil
		}
		mode := strings.ToLower(strings.TrimSpace(rest))
		if mode != "manual" && mode != "auto" {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: fmt.Sprintf("Unknown approval mode %q (manual / auto)", rest)})
			return true, nil
		}
		if _, err := m.rt.SetApprovalMode(mode); err != nil {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: err.Error()})
			return true, nil
		}
		m.messages = append(m.messages, chatMessage{Role: "system", Content: fmt.Sprintf("Approval mode switched to: %s", m.rt.ApprovalMode())})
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
	case "search":
		if m.running {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: "A task is running; cannot search sessions"})
			return true, nil
		}
		m.search = &sessionSearchState{query: strings.TrimSpace(rest)}
		if m.search.query != "" {
			m.runSearch()
		} else {
			m.refreshBottom()
		}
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
	case "setup":
		if m.running {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: "A task is running; cannot configure the LLM"})
			return true, nil
		}
		m.setup = newSetupWizard(m.rt)
		m.refreshBottom()
		return true, nil
	case "key":
		if strings.TrimSpace(rest) == "" {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: m.rt.ConfigSummary()})
			return true, nil
		}
		if err := m.rt.SetAPIKey(rest); err != nil {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: err.Error()})
			return true, nil
		}
		m.persistLLMField("api_key", func(up *appdto.SettingsUpdate, v string) { up.APIKey = &v }, strings.TrimSpace(rest))
		return true, nil
	case "baseurl":
		if strings.TrimSpace(rest) == "" {
			m.messages = append(m.messages, chatMessage{Role: "system", Content: "Current base URL: " + m.rt.Config.BaseURL})
			return true, nil
		}
		if err := m.rt.SetBaseURL(rest); err != nil {
			m.messages = append(m.messages, chatMessage{Role: "error", Content: err.Error()})
			return true, nil
		}
		m.persistLLMField("base_url", func(up *appdto.SettingsUpdate, v string) { up.BaseURL = &v }, strings.TrimSpace(rest))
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
func messagesFromHistory(history []agent.Msg) []chatMessage { //nolint:gocognit,gocyclo,funlen // moved verbatim from model.go; pre-existing complexity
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
