package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/atotto/clipboard"
	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"

	"github.com/xichan96/majortom/internal/app/agent"
)

func (m *model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) { //nolint:gocognit,gocyclo,funlen // moved verbatim from model.go; pre-existing complexity
	// shift+tab 切换审批模式必须在最前面处理：恢复 session 后 m.pending / m.picker / 建议列表
	// 等状态都可能残留，放在后面会被这些分支提前 return 吞掉（表现为按键完全没反应）。
	if msg.String() == "shift+tab" {
		m.cycleApprovalMode()
		return m, nil
	}
	if m.setup != nil {
		m.handleSetupKey(msg)
		return m, nil
	}
	if m.showShortcuts {
		switch msg.String() {
		case "esc", "escape", "?", "enter", "q":
			m.showShortcuts = false
			m.refreshBottom()
		}
		return m, nil
	}
	if m.bgPanel.open {
		m.handleBackgroundTaskKey(msg)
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
			m.input, _ = m.input.Update(tea.KeyMsg{Type: tea.KeyBackspace})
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

// slashCommandName reports whether the input starts with a slash command (such as /attach),
// to distinguish "/attach /path/a.png" from a dragged absolute path "/Users/me/a.png".
// It returns the bare command name (without the leading slash) and whether the input is a command.
func slashCommandName(text string) (string, bool) {
	if !strings.HasPrefix(text, "/") {
		return "", false
	}
	head := text
	if i := strings.IndexAny(head, " \t\n"); i >= 0 {
		head = head[:i]
	}
	rest := strings.TrimPrefix(head, "/")
	if rest == "" || strings.Contains(rest, "/") {
		return "", false
	}
	return rest, true
}

// looksLikeSlashCommand reports whether the input starts with a slash command (such as /attach).
func looksLikeSlashCommand(text string) bool {
	_, ok := slashCommandName(text)
	return ok
}
