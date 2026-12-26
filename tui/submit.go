package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbles/textarea"
)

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

func (m *model) submit() tea.Cmd { //nolint:gocognit,gocyclo,funlen // moved verbatim from model.go; pre-existing complexity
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
		return m.submitWhileRunning(text)
	}
	m.clearInput()
	return m.submitText(text)
}

func (m *model) submitText(text string) tea.Cmd { //nolint:gocognit,gocyclo,funlen // moved verbatim from model.go; pre-existing complexity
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
		} else if looksLikeSlashCommand(text) {
			// 只有形如 /name 的输入才当作命令；/Users/me/a.txt 这类绝对路径按普通消息发送。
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
