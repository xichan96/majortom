package handler

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	"github.com/xichan96/majortom/internal/app/agent"
)

type wsClient struct {
	conn    *websocket.Conn
	writeMu sync.Mutex
	pendMu  sync.Mutex
	pending map[string]chan json.RawMessage
}

func (c *wsClient) send(v any) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.conn.WriteJSON(v)
}

func (c *wsClient) wait(ctx context.Context, reqID string) (json.RawMessage, error) {
	ch := make(chan json.RawMessage, 1)
	c.pendMu.Lock()
	c.pending[reqID] = ch
	c.pendMu.Unlock()
	defer func() {
		c.pendMu.Lock()
		delete(c.pending, reqID)
		c.pendMu.Unlock()
	}()
	select {
	case raw := <-ch:
		return raw, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *wsClient) deliver(reqID string, raw json.RawMessage) {
	c.pendMu.Lock()
	ch := c.pending[reqID]
	c.pendMu.Unlock()
	if ch != nil {
		select {
		case ch <- raw:
		default:
		}
	}
}

func newReqID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "req_" + hex.EncodeToString(b[:])
}

type wsApprover struct{ c *wsClient }

func (a *wsApprover) Approve(ctx context.Context, req agent.ApprovalRequest) (bool, error) {
	d, err := a.ApproveScoped(ctx, req)
	return d.Allowed, err
}
func (a *wsApprover) ApproveScoped(ctx context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
	id := newReqID()
	a.c.send(map[string]any{
		"type": "approval_request", "request_id": id,
		"title": req.Title, "device": req.Device, "detail": req.Detail,
		"default_deny": req.DefaultDeny, "allow_remember": req.AllowRemember,
	})
	raw, err := a.c.wait(ctx, id)
	if err != nil {
		return agent.ApprovalDecision{}, err
	}
	var resp struct {
		Decision agent.ApprovalDecision `json:"decision"`
	}
	_ = json.Unmarshal(raw, &resp)
	return resp.Decision, nil
}

type wsQuestioner struct{ c *wsClient }

func (q *wsQuestioner) Ask(ctx context.Context, req agent.QuestionRequest) (map[string]string, error) {
	id := newReqID()
	q.c.send(map[string]any{"type": "question_request", "request_id": id, "questions": req.Questions})
	raw, err := q.c.wait(ctx, id)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Answers map[string]string `json:"answers"`
	}
	_ = json.Unmarshal(raw, &resp)
	return resp.Answers, nil
}

func (h *Handler) readyMsg(sessionID string) map[string]any {
	cfg := h.rt.Config
	mode := cfg.ApprovalMode
	if h.rt.Policy != nil {
		mode = string(h.rt.Policy.Mode())
	}
	skills := make([]map[string]string, 0, len(h.rt.Skills))
	for _, sk := range h.rt.Skills {
		skills = append(skills, map[string]string{"name": sk.Name, "description": sk.Description})
	}
	roles := make([]map[string]string, 0, len(h.rt.Roles))
	for _, r := range h.rt.Roles {
		roles = append(roles, map[string]string{"name": r.Name, "description": r.Description})
	}
	cwd, _ := os.Getwd()
	pt, ct, ctxTokens, ctxWindow := 0, 0, 0, h.rt.ContextWindow()
	costUSD := 0.0
	if h.rt.Agent != nil {
		pt, ct, ctxTokens = h.rt.Agent.PromptTokens, h.rt.Agent.CompletionTokens, h.rt.Agent.LastPromptTokens
		costUSD = h.rt.Agent.CostUSD
	}
	var goal *agent.GoalState
	if h.rt.Goal != nil {
		goal = h.rt.Goal.Snapshot()
	}
	agentsRunning := 0
	if h.rt.Toolbox != nil && h.rt.Toolbox.Subagents != nil {
		for _, it := range h.rt.Toolbox.Subagents.Snapshot() {
			if it.Status == "running" {
				agentsRunning++
			}
		}
	}
	return map[string]any{
		"type": "ready", "session_id": sessionID,
		"provider": cfg.Provider, "model": cfg.Model, "role": h.rt.ActiveRole,
		"approval_mode": mode, "data_dir": h.rt.Store.Dir,
		"usage":  h.rt.Agent.UsageSummary(),
		"skills": skills, "roles": roles,
		"cwd": cwd, "branch": agent.GitBranch(cwd),
		"prompt_tokens": pt, "completion_tokens": ct,
		"context_tokens": ctxTokens, "context_window": ctxWindow,
		"cost_usd": costUSD, "reasoning": cfg.ReasoningEffort,
		"permission": h.rt.EffectivePermissionProfile(),
		"models":     agent.ListModels(cfg),
		"plan_mode":  h.rt.PlanMode(), "goal": goal, "agents_running": agentsRunning,
	}
}

func (h *Handler) AgentWSAPI(gc *gin.Context) {
	sessionID := gc.Query("session_id")
	if sessionID == "" {
		h.runMu.Lock()
		id, err := agent.NewEmptySession(h.rt.Store)
		h.runMu.Unlock()
		if err != nil {
			gc.String(http.StatusInternalServerError, err.Error())
			return
		}
		sessionID = id
	}
	conn, err := h.up.Upgrade(gc.Writer, gc.Request, nil)
	if err != nil {
		return
	}
	c := &wsClient{conn: conn, pending: map[string]chan json.RawMessage{}}
	h.rt.RunHook(context.Background(), agent.HookSessionStart, map[string]any{"platform": "server", "session": sessionID})
	if h.rt.Audit != nil {
		h.rt.Audit.Log(agent.AuditEntry{Event: "session_start", Session: sessionID, Role: h.rt.ActiveRole, Detail: "server"})
	}
	defer func() {
		h.rt.RunHook(context.Background(), agent.HookSessionEnd, map[string]any{"platform": "server", "session": sessionID})
		if h.rt.Audit != nil {
			h.rt.Audit.Log(agent.AuditEntry{Event: "session_end", Session: sessionID, Role: h.rt.ActiveRole, Detail: "server"})
		}
		conn.Close()
	}()
	c.send(h.readyMsg(sessionID))

	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var msg struct {
			Type        string             `json:"type"`
			Text        string             `json:"text"`
			RequestID   string             `json:"request_id"`
			Decision    json.RawMessage    `json:"decision"`
			Answers     map[string]string  `json:"answers"`
			Attachments []agent.Attachment `json:"attachments"`
			TaskID      string             `json:"task_id"`
			InContext   bool               `json:"in_context"`
		}
		if json.Unmarshal(raw, &msg) != nil {
			continue
		}
		switch msg.Type {
		case "approval_response":
			c.deliver(msg.RequestID, raw)
		case "question_response":
			c.deliver(msg.RequestID, raw)
		case "chat":
			go h.processInput(c, sessionID, msg.Text, msg.Attachments)
		case "shell":
			ctxFlag := msg.InContext
			if !ctxFlag && !strings.Contains(string(raw), `"in_context"`) {
				ctxFlag = true
			}
			go h.processShell(c, sessionID, msg.Text, ctxFlag)
		case "command":
			go h.processInput(c, sessionID, msg.Text, nil)
		case "interrupt":
			go h.interruptRun()
		case "agents_list":
			go h.sendAgents(c)
		case "agents_cancel":
			if h.rt.Toolbox != nil && h.rt.Toolbox.Subagents != nil {
				_, _ = h.rt.Toolbox.Subagents.Cancel(msg.TaskID)
			}
			go h.sendAgents(c)
		case "resume":
			go h.processResume(c, sessionID, msg.Text)
		}
	}
}

func (h *Handler) processShell(c *wsClient, sessionID, command string, inContext bool) {
	command = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(command), "!"))
	if command == "" {
		return
	}
	if !h.runMu.TryLock() {
		c.send(map[string]any{"type": "message", "role": "system", "content": "A task is currently running; ! commands cannot run right now. Wait or interrupt the task first."})
		return
	}
	defer h.runMu.Unlock()
	if _, err := h.rt.ResumeSession(sessionID); err != nil {
		c.send(map[string]any{"type": "message", "role": "error", "content": err.Error()})
		return
	}
	h.rt.Toolbox.Approver = &wsApprover{c: c}
	h.rt.Toolbox.Questioner = &wsQuestioner{c: c}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	out, isErr := h.rt.RunShell(ctx, command)
	if inContext {
		h.rt.RecordShellContext(command, out, isErr)
	}
	c.send(map[string]any{
		"type": "event", "kind": "shell_result", "content": out,
		"tool_name": "Bash", "summary": "! " + command, "is_error": isErr,
		"in_context": inContext,
	})
	c.send(h.readyMsg(sessionID))
}

func (h *Handler) processResume(c *wsClient, sessionID, target string) {
	// Rebind the WS session when the client supplies a session (reconnecting over HTTP is simpler; kept as a placeholder here)
	_ = sessionID
	_ = target
}

func (h *Handler) processInput(c *wsClient, sessionID, text string, atts []agent.Attachment) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	h.runMu.Lock()
	defer h.runMu.Unlock()
	if _, err := h.rt.ResumeSession(sessionID); err != nil {
		c.send(map[string]any{"type": "message", "role": "error", "content": err.Error()})
		c.send(map[string]any{"type": "done", "error": err.Error()})
		return
	}
	h.rt.Toolbox.Approver = &wsApprover{c: c}
	h.rt.Toolbox.Questioner = &wsQuestioner{c: c}

	// Slash command or skill expansion
	runText := text
	if strings.HasPrefix(text, "/") && !strings.HasPrefix(text, "/dev") {
		cmdName, cmdRest := agent.SplitSlashCommand(text)
		if strings.EqualFold(cmdName, "init") {
			if notice := h.rt.InitNotice(); notice != "" {
				c.send(map[string]any{"type": "message", "role": "system", "content": notice})
			}
			runText = h.rt.InitPrompt()
		} else if strings.EqualFold(cmdName, "plan") {
			out, cont := h.rt.PlanCommand(cmdRest)
			if out != "" {
				c.send(map[string]any{"type": "message", "role": "system", "content": out})
			}
			if cont == "" {
				c.send(h.readyMsg(sessionID))
				return
			}
			runText = cont
		} else if handled, out := h.handleCommand(text); handled {
			if strings.EqualFold(cmdName, "clear") {
				c.send(map[string]any{"type": "event", "kind": "cleared"})
			}
			if out != "" {
				c.send(map[string]any{"type": "message", "role": "system", "content": out})
			}
			c.send(h.readyMsg(sessionID))
			return
		} else {
			h.rt.RefreshSkills()
			if expanded, skillName, ok := h.rt.ExpandSlash(text); ok {
				c.send(map[string]any{"type": "message", "role": "system", "content": "loaded skill /" + skillName})
				runText = expanded
			} else {
				c.send(map[string]any{"type": "message", "role": "error", "content": fmt.Sprintf("unknown command %q (/help for help, /skills for skills)", text)})
				c.send(h.readyMsg(sessionID))
				return
			}
		}
	}
	// @role
	if name, rest, ok := agent.SplitRoleMention(runText); ok {
		if err := h.rt.SetRole(name); err != nil {
			c.send(map[string]any{"type": "message", "role": "error", "content": err.Error()})
			c.send(h.readyMsg(sessionID))
			return
		}
		note := "switched to role @" + h.rt.ActiveRole
		if r, ok := h.rt.ActiveRoleInfo(); ok && r.Description != "" {
			note += " — " + r.Description
		}
		c.send(map[string]any{"type": "message", "role": "system", "content": note})
		c.send(h.readyMsg(sessionID))
		if strings.TrimSpace(rest) == "" {
			return
		}
		runText = rest
	}

	ctx, cancel := context.WithCancel(context.Background())
	h.setRunCancel(cancel)
	defer func() {
		h.clearRunCancel()
		cancel()
	}()
	h.rt.Agent.OnEvent = func(ev agent.Event) {
		msg := map[string]any{
			"type": "event", "kind": ev.Type, "content": ev.Content,
			"tool_call_id": ev.ToolCallID, "tool_name": ev.ToolName,
			"summary": ev.Summary, "is_error": ev.IsError,
		}
		if ev.Type == "plan" && h.rt.Goal != nil {
			msg["goal"] = h.rt.Goal.Snapshot()
		}
		c.send(msg)
	}
	err := h.rt.Agent.RunTurnWithAttachments(ctx, runText, atts)
	h.rt.Agent.OnEvent = nil
	errStr := ""
	if err != nil {
		errStr = err.Error()
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			c.send(map[string]any{"type": "message", "role": "system", "content": "Interrupted this turn."})
		} else {
			c.send(map[string]any{"type": "message", "role": "error", "content": "error: " + errStr})
		}
	}
	c.send(map[string]any{"type": "done", "error": errStr})
	c.send(h.readyMsg(sessionID))
}
