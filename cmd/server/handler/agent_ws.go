package handler

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/app/agent/telemetry"
)

type wsClient struct {
	conn    *websocket.Conn
	writeMu sync.Mutex
	pendMu  sync.Mutex
	pending map[string]chan json.RawMessage
	// turnID returns the turn id of the turn currently running in this
	// connection's session (empty when idle). It is set by runTurn so
	// approval_request / question_request carry the turn identity even when
	// telemetry is off.
	turnID func() string
	// closeOnce guards the write-failure teardown: a timed-out trace write
	// closes the connection once, without blocking the turn.
	closeOnce sync.Once
}

// turnIDOrEmpty returns the active turn id, tolerating a client without one.
func (c *wsClient) turnIDOrEmpty() string {
	if c == nil || c.turnID == nil {
		return ""
	}
	return c.turnID()
}

// wsWriteTimeout bounds one WebSocket write so a slow or dead connection cannot
// stall the turn teardown (docs/internals/inspector.md §4.3).
const wsWriteTimeout = 5 * time.Second

func (c *wsClient) send(v any) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
	if err := c.conn.WriteJSON(v); err != nil {
		c.closeConn()
	}
}

// closeConn tears the connection down once (a write timeout must not leave a
// dead socket behind).
func (c *wsClient) closeConn() {
	c.closeOnce.Do(func() { _ = c.conn.Close() })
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
		"turn_id": a.c.turnIDOrEmpty(),
		"call_id": req.CallID,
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
	q.c.send(map[string]any{"type": "question_request", "request_id": id, "questions": req.Questions, "turn_id": q.c.turnIDOrEmpty()})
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

// readyMsg builds the per-connection snapshot of the session's runtime (provider/model, role,
// skills, usage, goal, plan mode, running subagents).
func readyMsg(rt *agent.Runtime, sessionID string) map[string]any {
	cfg := rt.Config
	mode := rt.ApprovalMode()
	skills := make([]map[string]string, 0, len(rt.Skills))
	for _, sk := range rt.Skills {
		skills = append(skills, map[string]string{"name": sk.Name, "description": sk.Description})
	}
	roles := make([]map[string]string, 0, len(rt.Roles))
	for _, r := range rt.Roles {
		roles = append(roles, map[string]string{"name": r.Name, "description": r.Description})
	}
	cwd := rt.WorkspaceDir()
	pt, ct, ctxTokens, ctxWindow := 0, 0, 0, rt.ContextWindow()
	costUSD := 0.0
	if rt.Agent != nil {
		pt, ct, ctxTokens = rt.Agent.PromptTokens, rt.Agent.CompletionTokens, rt.Agent.LastPromptTokens
		costUSD = rt.Agent.CostUSD
	}
	var goal *agent.GoalState
	if rt.Goal != nil {
		goal = rt.Goal.Snapshot()
	}
	// The todo checklist is persisted on the session file, so a reopened session
	// gets it back with the ready snapshot (docs/designs/harness-borrowing.md §3.9).
	var todo *agent.TodoState
	if st := rt.StoredTodoState(); st != nil {
		todo = st
	}
	agentsRunning := 0
	if rt.Toolbox != nil && rt.Toolbox.Subagents != nil {
		for _, it := range rt.Toolbox.Subagents.Snapshot() {
			if it.Status == "running" {
				agentsRunning++
			}
		}
	}
	return map[string]any{
		"type": "ready", "session_id": sessionID,
		"provider": cfg.Provider, "model": cfg.Model, "role": rt.ActiveRole,
		"approval_mode": mode, "data_dir": rt.Store.Dir,
		"usage":  rt.Agent.UsageSummary(),
		"skills": skills, "roles": roles,
		"cwd": cwd, "branch": agent.GitBranch(cwd),
		"prompt_tokens": pt, "completion_tokens": ct,
		"context_tokens": ctxTokens, "context_window": ctxWindow,
		"cost_usd": costUSD, "reasoning": cfg.ReasoningEffort,
		"permission":                    rt.EffectivePermissionProfile(),
		"permission_preset":             rt.PermissionCatalog().Current,
		"permission_presets":            rt.PermissionCatalog().Presets,
		"permission_skip_confirmations": rt.Config.PermissionSkipConfirmations,
		"models":                        agent.ListModels(cfg),
		"plan_mode":                     rt.PlanMode(), "goal": goal, "agents_running": agentsRunning,
		"todo": todo,
		// active_turn_id is the turn running in this session (empty when idle).
		"active_turn_id": rt.CurrentTurnID(),
	}
}

func (h *Handler) AgentWSAPI(gc *gin.Context) {
	sessionID := gc.Query("session_id")
	if sessionID == "" {
		id, err := agent.NewEmptySession(h.rt.Store)
		if err != nil {
			gc.String(http.StatusInternalServerError, err.Error())
			return
		}
		sessionID = id
	}
	// Bind the connection to the session's own runtime; it stays alive while at least one
	// connection or running turn references it.
	slot, release, err := h.hold(sessionID)
	if err != nil {
		gc.String(http.StatusBadRequest, err.Error())
		return
	}
	defer release()
	conn, err := h.up.Upgrade(gc.Writer, gc.Request, nil)
	if err != nil {
		return
	}
	c := &wsClient{conn: conn, pending: map[string]chan json.RawMessage{}, turnID: slot.rt.CurrentTurnID}
	// Trace subscriptions are connection-scoped and survive across turns: the
	// writer goroutine starts on subscribe_trace and is torn down when the
	// connection goes away (docs/internals/inspector.md §4.3).
	var sub *agent.TraceSubscriber
	defer func() {
		if sub != nil {
			slot.rt.TraceHub().Unsubscribe(sub)
		}
	}()
	// Turn events are broadcast on the session's live event hub rather than
	// installed as the single Agent.OnEvent callback: a turn may outlive the
	// connection that started it (browser refresh, WS reconnect), and the next
	// connection must keep receiving the rest of that turn's stream.
	liveSub := slot.rt.LiveEvents().Subscribe(sessionID)
	go writeLiveEvents(c, slot.rt, liveSub)
	defer liveSub.Close()
	slot.rt.RunHook(context.Background(), agent.HookSessionStart, map[string]any{"platform": "server", "session": sessionID})
	if slot.rt.Audit != nil {
		slot.rt.Audit.Log(agent.AuditEntry{Event: "session_start", Session: sessionID, Role: slot.rt.ActiveRole, Detail: "server"})
	}
	defer func() {
		slot.rt.RunHook(context.Background(), agent.HookSessionEnd, map[string]any{"platform": "server", "session": sessionID})
		if slot.rt.Audit != nil {
			slot.rt.Audit.Log(agent.AuditEntry{Event: "session_end", Session: sessionID, Role: slot.rt.ActiveRole, Detail: "server"})
		}
		conn.Close()
	}()
	c.send(readyMsg(slot.rt, sessionID))
	// A turn may already be running (the browser was refreshed mid-turn):
	// announce it so the client can rebuild its streaming state, and replay the
	// assistant text produced so far.
	if lt := slot.rt.LiveTurn(); lt != nil {
		c.send(map[string]any{
			"type": "turn_active", "session_id": sessionID,
			"turn_id": lt.TurnID, "turn": lt.Turn,
			"started_at_us": lt.StartedAt.UnixMicro(),
			"content":       slot.rt.LiveTurnText(),
		})
	}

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
			Mode        string             `json:"mode"`
			Preset      string             `json:"preset"`
			Confirm     bool               `json:"confirm"`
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
			h.goSession(slot, func() { h.processInput(slot, c, msg.Text, msg.Attachments) })
		case "shell":
			ctxFlag := msg.InContext
			if !ctxFlag && !strings.Contains(string(raw), `"in_context"`) {
				ctxFlag = true
			}
			h.goSession(slot, func() { h.processShell(slot, c, msg.Text, ctxFlag) })
		case "command":
			h.goSession(slot, func() { h.processInput(slot, c, msg.Text, nil) })
		case "interrupt":
			h.goSession(slot, slot.interrupt)
		case "set_mode":
			// 网页控制台的审批模式开关：直接改会话策略并回一帧 ready，不进对话记录。
			h.goSession(slot, func() {
				if _, err := slot.rt.SetApprovalMode(msg.Mode); err != nil {
					c.send(map[string]any{"type": "message", "role": "error", "content": err.Error()})
				}
				c.send(readyMsg(slot.rt, sessionID))
			})
		case "set_permission_preset":
			// 网页控制台的权限预设选择器：切换 profile + approval mode 并持久化到会话。
			h.goSession(slot, func() {
				if err := slot.rt.SetPermissionPreset(msg.Preset, msg.Confirm); err != nil {
					c.send(map[string]any{"type": "message", "role": "error", "content": err.Error()})
				}
				c.send(readyMsg(slot.rt, sessionID))
			})
		case "agents_list":
			h.goSession(slot, func() { sendAgents(slot.rt, c) })
		case "agents_cancel":
			h.goSession(slot, func() {
				if rt := slot.rt; rt.Toolbox != nil && rt.Toolbox.Subagents != nil {
					_, _ = rt.Toolbox.Subagents.Cancel(msg.TaskID)
				}
				sendAgents(slot.rt, c)
			})
		case "background_tasks_list":
			h.goSession(slot, func() { sendBackgroundTasks(slot.rt, slot.id, c) })
		case "background_tasks_cancel":
			h.goSession(slot, func() {
				if _, err := slot.rt.CancelBackgroundTask(slot.id, msg.TaskID); err != nil {
					_ = slot.rt.CancelBackgroundShell(slot.id, msg.TaskID)
				}
				sendBackgroundTasks(slot.rt, slot.id, c)
			})
		case "resume":
			go h.processResume(c, sessionID, msg.Text)
		case "subscribe_trace":
			if sub != nil {
				slot.rt.TraceHub().Unsubscribe(sub)
			}
			sub = slot.rt.TraceHub().Subscribe(sessionID)
			go writeTraceOutbox(c, sub)
			c.send(traceSubscribedMsg(slot.rt, sessionID, sub))
		case "unsubscribe_trace":
			if sub != nil {
				slot.rt.TraceHub().Unsubscribe(sub)
				sub = nil
			}
		}
	}
}

func (h *Handler) processShell(slot *sessionSlot, c *wsClient, command string, inContext bool) {
	rt := slot.rt
	command = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(command), "!"))
	if command == "" {
		return
	}
	if !slot.mu.TryLock() {
		c.send(map[string]any{"type": "message", "role": "system", "content": "A task is currently running in this session; ! commands cannot run right now. Wait or interrupt the task first."})
		return
	}
	defer slot.mu.Unlock()
	rt.Toolbox.Approver = &wsApprover{c: c}
	rt.Toolbox.Questioner = &wsQuestioner{c: c}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	out, isErr := rt.RunShell(ctx, command)
	if inContext {
		rt.RecordShellContext(command, out, isErr)
	}
	c.send(map[string]any{
		"type": "event", "kind": "shell_result", "content": out,
		"tool_name": "Bash", "summary": "! " + command, "is_error": isErr,
		"in_context": inContext,
	})
	c.send(readyMsg(rt, slot.id))
}

func (h *Handler) processResume(c *wsClient, sessionID, target string) {
	// Rebind the WS session when the client supplies a session (reconnecting over HTTP is simpler; kept as a placeholder here)
	_ = sessionID
	_ = target
}

func (h *Handler) processInput(slot *sessionSlot, c *wsClient, text string, atts []agent.Attachment) {
	rt := slot.rt
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	// Mid-turn steering: when another turn holds the slot lock, a plain chat
	// message is injected into the running turn instead of queueing behind
	// the lock until it finishes. Slash commands and @role switches need a
	// turn boundary and still wait for the slot as before.
	if !slot.mu.TryLock() {
		if isSteerableChat(text) {
			if err := rt.Agent.Steer(text, atts); err == nil {
				return
			}
		}
		slot.mu.Lock()
	}
	defer slot.mu.Unlock()
	rt.Toolbox.Approver = &wsApprover{c: c}
	rt.Toolbox.Questioner = &wsQuestioner{c: c}

	runText, ok := resolveInput(rt, slot.id, c, text)
	if !ok {
		return
	}
	// A turn's messages land in the session cache before they are flushed to disk, so mark the
	// session updated now: the session list then shows this session while the turn is running.
	_ = agent.TouchSession(rt.Store, slot.id)
	runTurn(rt, slot, c, runText, atts)
}

// looksLikeSlashCommand reports whether text starts with a slash command name (/help,
// /attach /tmp/a.png) rather than an absolute path (/Users/me/project, /dev/null).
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

// isSteerableChat reports whether text can be injected into a running turn:
// plain chat text only. Slash commands (/dev prompts excepted) and @role
// switches need a turn boundary.
func isSteerableChat(text string) bool {
	if strings.HasPrefix(text, "@") || strings.HasPrefix(text, "!") {
		return false
	}
	return !strings.HasPrefix(text, "/") || strings.HasPrefix(text, "/dev") || !looksLikeSlashCommand(text)
}

// resolveInput turns the raw input into the prompt text of the turn: a leading "/" is resolved as
// a built-in command or a skill invocation, and "@role" switches the session's role. ok=false
// means the input was fully answered already and no turn must run.
func resolveInput(rt *agent.Runtime, sessionID string, c *wsClient, text string) (string, bool) {
	runText := text
	if strings.HasPrefix(text, "/") && !strings.HasPrefix(text, "/dev") && looksLikeSlashCommand(text) {
		expanded, ok := expandSlash(rt, sessionID, c, text)
		if !ok {
			return "", false
		}
		runText = expanded
	}
	if name, rest, ok := agent.SplitRoleMention(runText); ok {
		if err := rt.SetRole(name); err != nil {
			c.send(map[string]any{"type": "message", "role": "error", "content": err.Error()})
			c.send(readyMsg(rt, sessionID))
			return "", false
		}
		note := "switched to role @" + rt.ActiveRole
		if r, ok := rt.ActiveRoleInfo(); ok && r.Description != "" {
			note += " — " + r.Description
		}
		c.send(map[string]any{"type": "message", "role": "system", "content": note})
		c.send(readyMsg(rt, sessionID))
		if strings.TrimSpace(rest) == "" {
			return "", false
		}
		runText = rest
	}
	return runText, true
}

// expandSlash handles a "/…" input: /init and /plan rewrite the prompt, other built-in commands
// (/help, /clear, /model …) are answered directly, and anything else must be a skill invocation.
func expandSlash(rt *agent.Runtime, sessionID string, c *wsClient, text string) (string, bool) {
	cmdName, cmdRest := agent.SplitSlashCommand(text)
	switch {
	case strings.EqualFold(cmdName, "init"):
		if notice := rt.InitNotice(); notice != "" {
			c.send(map[string]any{"type": "message", "role": "system", "content": notice})
		}
		return rt.InitPrompt(), true
	case strings.EqualFold(cmdName, "plan"):
		out, cont := rt.PlanCommand(cmdRest)
		if out != "" {
			c.send(map[string]any{"type": "message", "role": "system", "content": out})
		}
		if cont == "" {
			c.send(readyMsg(rt, sessionID))
			return "", false
		}
		return cont, true
	}
	if handled, out := handleCommand(rt, text); handled {
		if strings.EqualFold(cmdName, "clear") {
			c.send(map[string]any{"type": "event", "kind": "cleared"})
		}
		if out != "" {
			c.send(map[string]any{"type": "message", "role": "system", "content": out})
		}
		c.send(readyMsg(rt, sessionID))
		return "", false
	}
	rt.RefreshSkills()
	expanded, skillName, ok := rt.ExpandSlash(text)
	if !ok {
		c.send(map[string]any{"type": "message", "role": "error", "content": fmt.Sprintf("unknown command %q (/help for help, /skills for skills)", text)})
		c.send(readyMsg(rt, sessionID))
		return "", false
	}
	c.send(map[string]any{"type": "message", "role": "system", "content": "loaded skill /" + skillName})
	return expanded, true
}

// traceSubscribedMsg answers subscribe_trace with the epoch, the running turn
// and its open-span snapshot, so a reconnecting client can restore running
// rows before the next end span arrives.
func traceSubscribedMsg(rt *agent.Runtime, sessionID string, sub *agent.TraceSubscriber) map[string]any {
	active, spans := rt.ActiveTurnSnapshot(sessionID)
	if spans == nil {
		spans = []telemetry.Event{}
	}
	return map[string]any{
		"type":        "trace_subscribed",
		"session_id":  sessionID,
		"epoch":       sub.Epoch(),
		"active_turn": active,
		"open_spans":  spans,
	}
}

// writeLiveEvents drains one connection's ordered event queue onto the socket.
// The subscription is torn down by the caller when the connection goes away.
func writeLiveEvents(c *wsClient, rt *agent.Runtime, sub *agent.LiveSubscriber) {
	for {
		select {
		case <-sub.Done():
			return
		case msg, ok := <-sub.Events():
			if !ok {
				return
			}
			c.send(eventFrame(rt, msg.Event))
		}
	}
}

// eventFrame renders one turn event as the WS `event` frame the web console and
// the TUI consume. goal/todo are filled in by the caller, which has the runtime
// at hand (the hub only carries the event itself).
func eventFrame(rt *agent.Runtime, ev agent.Event) map[string]any {
	if ev.Type == "done" {
		// The turn-end frame travels the live-event path like every other frame
		// of the turn, so a connection that attached mid-turn learns the turn
		// ended too. turn_id comes from the event: the active turn is already
		// cleared when it is published.
		return map[string]any{
			"type": "done", "error": ev.Content, "status": ev.Status,
			"turn_id": ev.TurnID,
		}
	}
	msg := map[string]any{
		"type": "event", "kind": ev.Type, "content": ev.Content,
		"tool_call_id": ev.ToolCallID, "tool_name": ev.ToolName,
		"summary": ev.Summary, "is_error": ev.IsError,
		"turn_id": rt.CurrentTurnID(),
	}
	if ev.ToolInput != "" {
		// 原始参数 JSON：网页控制台按工具做可读摘要；TUI 不消费这个字段。
		msg["args"] = ev.ToolInput
	}
	if ev.Type == "plan" && rt.Goal != nil {
		msg["goal"] = rt.Goal.Snapshot()
	}
	if ev.Type == "todo" && ev.Todo != nil {
		msg["todo"] = ev.Todo
	}
	if ev.Type == "session_title" {
		msg["session_id"] = ev.SessionID
	}
	return msg
}

// writeTraceOutbox drains one subscription's ordered outbox onto the socket.
// The outbox is never closed: the writer leaves on done, so a concurrent
// enqueue can never send on a closed channel.
func writeTraceOutbox(c *wsClient, sub *agent.TraceSubscriber) {
	for {
		select {
		case <-sub.Done():
			return
		case msg, ok := <-sub.Outbox():
			if !ok {
				return
			}
			c.send(msg)
		}
	}
}

// runTurn executes one model turn for the session. Its events reach the clients
// through the session's live event hub, so every attached connection (including
// one that connects after the turn started) sees the stream.
func runTurn(rt *agent.Runtime, slot *sessionSlot, c *wsClient, runText string, atts []agent.Attachment) {
	ctx, cancel := context.WithCancel(context.Background())
	slot.setCancel(cancel)
	defer func() {
		slot.clearCancel()
		cancel()
	}()
	err := rt.Agent.RunTurnWithAttachments(ctx, runText, atts)
	// The turn identity survives until the turn ends, so read it before the
	// deferred cleanup in RunTurnWithAttachments runs (it already ran: the
	// call returned). done.turn_id comes from the last turn the runtime ran.
	turnID := rt.LastTurnID()
	errStr := ""
	status := "ok"
	if err != nil {
		errStr = err.Error()
		status = "error"
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			status = "cancelled"
			c.send(map[string]any{"type": "message", "role": "system", "content": "Interrupted this turn."})
		} else {
			c.send(map[string]any{"type": "message", "role": "error", "content": "error: " + errStr})
		}
	}
	// Broadcast the turn end on the session's live hub instead of sending it
	// only to the connection that started the turn: a client that reconnected
	// mid-turn must learn the turn finished, or it waits for a stream that will
	// never continue. The ready snapshot that follows refreshes the state of
	// every connection (the one that started the turn included).
	rt.PublishTurnDone(turnID, status, errStr)
	c.send(readyMsg(rt, slot.id))
}
