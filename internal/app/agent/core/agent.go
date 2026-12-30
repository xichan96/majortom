package core

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/xichan96/cortex/agent/question"
	cortextypes "github.com/xichan96/cortex/agent/types"
	cortexsession "github.com/xichan96/cortex/session"

	"github.com/xichan96/majortom/internal/app/agent/adapters/audit"
	"github.com/xichan96/majortom/internal/app/agent/adapters/store"
	"github.com/xichan96/majortom/internal/app/agent/telemetry"
	"github.com/xichan96/majortom/internal/app/agent/usage"
)

// Agent is the session facade consumed by hosts (TUI / Web / CLI): it hands a turn of input to the cortex session
// engine and translates session events into host Event / usage / history.
type Agent struct {
	rt      *Runtime
	Out     io.Writer
	OnEvent func(Event)
	History []Msg

	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
	LastPromptTokens int
	CostUSD          float64

	ContextWindow int
	MaxOutput     int
	InputPrice    float64
	OutputPrice   float64

	usage *usage.Tracker

	resultMu   sync.Mutex
	lastResult TurnResult
}

// LastTurnResult returns the structured outcome of the most recent turn.
func (a *Agent) LastTurnResult() TurnResult {
	if a == nil {
		return TurnResult{}
	}
	a.resultMu.Lock()
	defer a.resultMu.Unlock()
	return a.lastResult
}

func (a *Agent) setLastTurnResult(res TurnResult) {
	if a == nil {
		return
	}
	a.resultMu.Lock()
	a.lastResult = res
	a.resultMu.Unlock()
}

func (a *Agent) emit(ev Event) {
	if a == nil {
		return
	}
	if a.rt != nil {
		if tr := a.rt.currentTurn(); tr != nil {
			start := time.Now()
			defer func() { tr.AddUIEmit(time.Since(start)) }()
		}
	}
	if a.OnEvent != nil {
		a.OnEvent(ev)
		return
	}
	out := a.Out
	if out == nil {
		return
	}
	switch ev.Type {
	case "assistant":
		fmt.Fprintln(out, ev.Content)
		fmt.Fprintln(out)
	case "notice":
		fmt.Fprintln(out, ev.Content)
	case "tool_call":
		fmt.Fprintf(out, "[tool] %s\n", ev.Summary)
	case "tool_result":
		if preview := clipRunes(strings.TrimSpace(ev.Content), 800); preview != "" {
			fmt.Fprintf(out, "[result] %s\n", strings.ReplaceAll(preview, "\n", "\n       "))
		}
	}
}

func (a *Agent) syncUsage() {
	if a == nil || a.usage == nil {
		return
	}
	p, c, t, lp, cost := a.usage.Snapshot()
	a.PromptTokens, a.CompletionTokens, a.TotalTokens, a.LastPromptTokens, a.CostUSD = p, c, t, lp, cost
}

// Steer injects a user message into the turn that is currently running. The
// message is appended to the conversation before the model's next iteration
// (or continues the turn when the model was about to stop) without cancelling
// in-flight model calls or tool execution. It returns an error when no turn is
// active, so hosts can queue the message as a new turn instead.
func (a *Agent) Steer(text string, attachments []Attachment) error {
	if a == nil || a.rt == nil {
		return errors.New("agent runtime not initialized")
	}
	if strings.TrimSpace(text) == "" {
		return errors.New("empty input")
	}
	sess, err := a.rt.ensureSession()
	if err != nil {
		return err
	}
	if err := sess.TrySteer(cortexInput(text, attachments)); err != nil {
		return err
	}
	a.rt.writeSessionLog("user", text)
	return nil
}

// RunTurn handles one turn of user input until the model stops calling tools.
func (a *Agent) RunTurn(ctx context.Context, input string) error {
	return a.RunTurnWithAttachments(ctx, input, nil)
}

// RunTurnWithAttachments is RunTurn with optional attachments such as images.
//
// core is the single owner of turn identity (docs/internals/inspector.md §3.1):
// the turn_id is generated here, independently of the telemetry switch, and is
// stamped on the store messages written during the turn, on the telemetry
// spans, and on the live trace stream. Turns of one session are serialized by
// the per-session turn gate, so a second entry point waits instead of
// overwriting the running turn.
func (a *Agent) RunTurnWithAttachments(ctx context.Context, input string, attachments []Attachment) (retErr error) {
	if a == nil || a.rt == nil {
		return errors.New("agent runtime not initialized")
	}
	rt := a.rt
	var dedup *toolDedupState
	st := &turnState{
		askedQuestions:   map[string]bool{},
		seenToolCalls:    map[string]bool{},
		pendingSummaries: map[string]string{},
	}
	defer func() {
		reason := ""
		if retErr != nil {
			reason = retErr.Error()
		}
		outcome := classifyTurnOutcome(retErr, ctx, dedup, st.stopCause)
		a.setLastTurnResult(TurnResult{
			Outcome: outcome,
			Reason:  reason,
		})
		payload := map[string]any{
			"turn_id": rt.LastTurnID(), "outcome": string(outcome), "reason": reason,
		}
		if retErr != nil {
			rt.NotifyHook(context.Background(), HooksTurnError, payload)
			return
		}
		rt.NotifyHook(context.Background(), HooksTurnEnd, payload)
	}()
	preSessionID := rt.ActiveSessionID()
	var pendingInbox []inboxEntry
	if rt.taskMgr != nil && strings.TrimSpace(preSessionID) != "" {
		if entries := rt.taskMgr.store.pendingInbox(preSessionID); len(entries) > 0 {
			pendingInbox = entries
			rt.setPendingInbox(entries)
			// Recreate the cortex session so sessionExtra includes the inbox
			// context block for this turn.
			rt.closeActiveSession()
		}
	}
	if len(pendingInbox) > 0 {
		defer func() {
			rt.setPendingInbox(nil)
			rt.closeActiveSession()
		}()
	}
	sess, err := rt.ensureSession()
	if err != nil {
		return err
	}
	sessionID := sess.ID()
	if rt.CurrentTurnID() == "" {
		rt.NotifyHook(ctx, HooksSessionStart, map[string]any{"reason": "turn"})
	}
	// Serialize turns of one session. The Web host also holds its own slot lock;
	// this gate is the guarantee that lives with the turn identity.
	gate := gateFor(sessionID)
	gate.mu.Lock()
	defer gate.mu.Unlock()

	turnID := newTurnID()
	startedAt := time.Now()
	meta := rt.beginTurn(turnID, startedAt)
	defer rt.endTurn(turnID)
	rt.NotifyHook(ctx, HooksTurnStart, map[string]any{
		"turn_id": turnID, "ordinal": meta.ordinal, "input": clipUTF8(input, 500),
	})

	// The store scope is the only proof of ownership for message stamping; it is
	// closed on every exit path, including errors, cancellation and panics.
	token, scopeErr := store.BeginSessionTurn(sessionID, turnID)
	if scopeErr == nil {
		defer store.EndSessionTurn(sessionID, token)
	}

	// turn_started travels through the trace hub even when telemetry is off, so
	// the Inspector still knows which turn is running (open_spans stays empty).
	if hub := rt.TraceHub(); hub != nil {
		hub.TurnStarted(sessionID, turnID, meta.ordinal, startedAt.UnixMicro())
		defer hub.TurnFinished(sessionID, turnID)
	}

	dedup = newToolDedupState(rt.workspaceDir(), sessionID)
	dedup.setTurnGoal(input)
	dedup.setLoopGuardLimits(rt.Config.LoopGuardRepeats, rt.Config.LoopGuardPeriod)
	rt.toolDedup.Store(dedup)
	defer rt.toolDedup.CompareAndSwap(dedup, nil)

	var assistant strings.Builder
	var turn *telemetry.Turn
	if rt.telemetry != nil {
		turn = rt.telemetry.NewTurn(sessionID, rt.Config.Model, len(input), turnID)
		defer func() {
			if turn == nil {
				return
			}
			status := "ok"
			if retErr != nil {
				status = "error"
				if errors.Is(retErr, context.Canceled) || errors.Is(retErr, context.DeadlineExceeded) {
					status = "cancelled"
				}
			}
			turn.End(status, assistant.Len())
		}()
	}
	rt.writeSessionLog("user", input)
	if pct := a.contextUsagePercent(); pct >= 85 {
		a.emit(Event{Type: "notice", Content: fmt.Sprintf("Context is %d%% full; history will be compacted/trimmed before this turn to free space. If it still fails, use /compact or /clear.", pct)})
	}
	agentInput := cortexInput(input, attachments)

	select {
	case sess.Input() <- agentInput:
	case <-ctx.Done():
		return ctx.Err()
	case <-sess.Context().Done():
		return errors.New("session closed")
	}
	if len(pendingInbox) > 0 && rt.taskMgr != nil {
		ids := make([]string, 0, len(pendingInbox))
		for _, e := range pendingInbox {
			ids = append(ids, e.ID)
			a.emit(Event{Type: "notice", Content: "Background notification: " + clipRunes(e.Summary, 400)})
		}
		rt.taskMgr.store.markInboxDelivered(preSessionID, ids)
	}

	assistantEmitted := 0
	var cancelTimer *time.Timer
	ctxDone := ctx.Done()

	for {
		var timeoutCh <-chan time.Time
		if cancelTimer != nil {
			timeoutCh = cancelTimer.C
		}
		select {
		case <-ctxDone:
			ctxDone = nil
			sess.CancelCurrentTurn()
			cancelTimer = time.NewTimer(3 * time.Second)
		case <-timeoutCh:
			return ctx.Err()
		case ev, ok := <-sess.Output():
			if !ok {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if st.runErr == nil {
					st.runErr = errors.New("session closed")
				}
				a.finishTurn(rt, assistant.String(), &assistantEmitted)
				return st.runErr
			}
			terminal := a.handleEvent(ctx, rt, sess, ev, &assistant, &assistantEmitted, st)
			if terminal {
				if cancelTimer != nil {
					cancelTimer.Stop()
				}
				if rt.consumePlanStopped() {
					st.runErr = nil
				}
				if reason := dedup.turnStopReason(); reason != "" && ctx.Err() == nil {
					st.runErr = errors.New(reason)
				}
				a.finishTurn(rt, assistant.String(), &assistantEmitted)
				if st.runErr != nil {
					// An interrupted turn must surface ctx.Err() (context.Canceled) so hosts can
					// tell a user interrupt apart from a model failure: aborting the stream makes
					// the provider return its own error ("stream canceled") or leaves the turn
					// with no body text at all, both of which would otherwise be reported as a
					// real failure.
					if ctx.Err() != nil {
						return ctx.Err()
					}
					return st.runErr
				}
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return nil
			}
		}
	}
}

// flushAssistantSegment emits streamed text that has not been sent as its own assistant message,
// so text and tool calls keep their real order in the host UI.
func (a *Agent) flushAssistantSegment(assistant *strings.Builder, emitted *int) {
	if assistant == nil {
		return
	}
	a.flushAssistantText(assistant.String(), emitted)
}

func (a *Agent) flushAssistantText(full string, emitted *int) {
	if emitted == nil || *emitted >= len(full) {
		return
	}
	pending := full[*emitted:]
	*emitted = len(full)
	if strings.TrimSpace(pending) == "" {
		return
	}
	a.emit(Event{Type: "assistant", Content: pending})
}

// turnState accumulates state across events of one turn (read and written only in the input-loop goroutine).
type turnState struct {
	runErr           error
	askedQuestions   map[string]bool
	seenToolCalls    map[string]bool
	pendingSummaries map[string]string
	// sawThinking reports whether a reasoning/thinking stream arrived this turn.
	sawThinking bool
	// toolCalls counts the deduplicated tool calls triggered this turn.
	toolCalls int
	// stopCause is the cortex Done stop cause of the turn (max_iterations,
	// context_window, ...), used to classify the structured turn outcome.
	stopCause string
	// completionTokens records the output token count from the last TokenUsage event of the turn
	// (including reasoning tokens), used to detect whether the reply was cut off at the output limit.
	completionTokens int
}

// handleEvent processes one cortex session event and reports whether it ends the turn.
func (a *Agent) handleEvent(ctx context.Context, rt *Runtime, sess *cortexsession.Session, ev *cortexsession.Event, assistant *strings.Builder, assistantEmitted *int, st *turnState) bool {
	if ev == nil {
		return false
	}
	if st == nil {
		st = &turnState{}
	}
	turn := rt.currentTurn()
	var evStart time.Time
	var wait time.Duration
	if turn != nil {
		evStart = time.Now()
		defer func() {
			d := time.Since(evStart) - wait
			if d < 0 {
				d = 0
			}
			turn.AddEventHandler(d)
		}()
	}
	switch ev.Type {
	case cortexsession.EventTypeMessage:
		if ev.Source == cortexsession.EventSourceUser || ev.Source == cortexsession.EventSourceSubagent {
			return false
		}
		if ev.Content == "" {
			return false
		}
		assistant.WriteString(ev.Content)
		if tr := rt.currentTurn(); tr != nil {
			tr.NoteAssistantChunk(time.Now())
		}
		a.emit(Event{Type: "assistant_delta", Content: ev.Content})
	case cortexsession.EventTypeThinking:
		// The thinking stream is a no-op (the host UI does not render thinking yet), but it is the first
		// model output frame of the turn, so TTFT must be recorded; also remember whether the model produced only thinking.
		if ev.Content != "" {
			st.sawThinking = true
			if tr := rt.currentTurn(); tr != nil {
				tr.NoteLLMEvent(time.Now())
			}
		}
	case cortexsession.EventTypeToolInputDelta:
		// Streaming tool-argument deltas are model output frames (tool_use arguments) too, so they count toward TTFT
		// and signal that a new model request has really begun.
		if tr := rt.currentTurn(); tr != nil {
			tr.NoteToolInputDelta(time.Now())
		}
	case cortexsession.EventTypeSteer:
		// Mid-turn injected messages (progress-monitor/loop-guard warnings and
		// background task/shell notifications) are surfaced as UI notices.
		if strings.TrimSpace(ev.Content) != "" {
			a.emit(Event{Type: "notice", Content: ev.Content})
		}
	case cortexsession.EventTypeToolCall, cortexsession.EventTypeToolStart:
		if ev.ToolName == "" {
			return false
		}
		a.flushAssistantSegment(assistant, assistantEmitted)
		summary := summarizeToolInput(ev.ToolName, ev.ToolInput)
		if ev.ToolCallID != "" {
			if st.seenToolCalls[ev.ToolCallID] {
				if summary != "" && !strings.HasSuffix(summary, "(})") {
					st.pendingSummaries[ev.ToolCallID] = summary
				}
				return false
			}
			st.seenToolCalls[ev.ToolCallID] = true
			st.toolCalls++
			st.pendingSummaries[ev.ToolCallID] = summary
		}
		now := time.Now()
		if tr := rt.currentTurn(); tr != nil {
			tr.NoteToolCall(ev.ToolCallID, ev.ToolName, now)
		}
		a.emit(Event{Type: "tool_call", ToolCallID: ev.ToolCallID, ToolName: ev.ToolName, Summary: summary, ToolInput: toolArgsForUI(ev.ToolInput)})
		rt.writeSessionLog("tool call", summary)
	case cortexsession.EventTypeToolResult:
		content := formatToolOutput(ev.ToolOutput)
		summary := st.pendingSummaries[ev.ToolCallID]
		delete(st.pendingSummaries, ev.ToolCallID)
		if tr := rt.currentTurn(); tr != nil {
			tr.NoteToolResult(ev.ToolCallID, ev.ToolName, false, time.Now())
		}
		a.emit(Event{Type: "tool_result", ToolCallID: ev.ToolCallID, ToolName: ev.ToolName, Summary: summary, Content: content})
		rt.writeSessionLog("tool result", fmt.Sprintf("%s\n\n%s", ev.ToolName, content))
		if rt.Hooks != nil {
			start := time.Now()
			_ = rt.Hooks.Run(context.Background(), HooksAfterTool, map[string]any{
				"tool": ev.ToolName, "result": clipUTF8(content, 3000),
			})
			if tr := rt.currentTurn(); tr != nil {
				tr.AddHook(time.Since(start))
			}
		}
		rt.logAudit(audit.AuditEntry{Event: "tool", Tool: ev.ToolName, Decision: "ok", Detail: clipUTF8(content, 500)})
	case cortexsession.EventTypeQuestion:
		a.flushAssistantSegment(assistant, assistantEmitted)
		qStart := time.Now()
		a.handleQuestion(ctx, rt, sess, ev, st.askedQuestions)
		if turn != nil {
			d := time.Since(qStart)
			wait += d
			turn.AddQuestionWait(d)
		}
	case cortexsession.EventTypeLLMUsage:
		// Per-request usage detail (cortex emits it after the response stream ends and before tool events);
		// only used to attribute tokens to the current LLM span, not added to the cumulative usage tracker.
		if ev.Usage != nil {
			if tr := rt.currentTurn(); tr != nil {
				tr.NoteLLMUsage(time.Now(), ev.Usage.PromptTokens, ev.Usage.CompletionTokens, ev.Usage.CachedTokens)
			}
		}
	case cortexsession.EventTypeTokenUsage:
		if ev.Usage != nil {
			st.completionTokens = ev.Usage.CompletionTokens
			if a.usage != nil {
				a.usage.Add(*ev.Usage)
				a.syncUsage()
			}
			if tr := rt.currentTurn(); tr != nil {
				tr.SetUsage(ev.Usage.PromptTokens, ev.Usage.CompletionTokens, ev.Usage.CachedTokens)
			}
		}
	case cortexsession.EventTypeCompaction:
		a.flushAssistantSegment(assistant, assistantEmitted)
		if tr := rt.currentTurn(); tr != nil {
			tr.AddCompaction()
		}
		if ev.Compaction != nil {
			a.emit(Event{Type: "notice", Content: fmt.Sprintf("Context was auto-compacted (%d entries compacted, %d kept).", ev.Compaction.Compacted, ev.Compaction.Kept)})
		}
	case cortexsession.EventTypePlan:
		a.flushAssistantSegment(assistant, assistantEmitted)
		if rt.Goal != nil {
			if st := rt.Goal.Snapshot(); st != nil {
				a.emit(Event{Type: "plan", Content: st.FormatMarkdown()})
			}
		}
	case cortexsession.EventTypeError:
		a.flushAssistantSegment(assistant, assistantEmitted)
		if ev.ToolCallID != "" {
			summary := st.pendingSummaries[ev.ToolCallID]
			delete(st.pendingSummaries, ev.ToolCallID)
			if tr := rt.currentTurn(); tr != nil {
				tr.NoteToolResult(ev.ToolCallID, ev.ToolName, true, time.Now())
			}
			a.emit(Event{Type: "tool_result", ToolCallID: ev.ToolCallID, ToolName: ev.ToolName, Summary: summary, Content: ev.Content + ev.Error, IsError: true})
			rt.logAudit(audit.AuditEntry{Event: "tool", Tool: ev.ToolName, Decision: "error", Detail: ev.Content + ev.Error, Error: true})
			if rt.Hooks != nil {
				start := time.Now()
				_ = rt.Hooks.Run(context.Background(), HooksAfterTool, map[string]any{
					"tool": ev.ToolName, "result": clipUTF8(ev.Content+ev.Error, 3000), "is_error": true,
				})
				if tr := rt.currentTurn(); tr != nil {
					tr.AddHook(time.Since(start))
				}
			}
			return false
		}
		msg := strings.TrimSpace(ev.Error)
		if msg == "" {
			msg = strings.TrimSpace(ev.Content)
		}
		if msg == "" {
			msg = "model call failed"
		}
		st.runErr = errors.New(msg)
		return true
	case cortexsession.EventTypeDone:
		if tr := rt.currentTurn(); tr != nil {
			tr.EndLLM(time.Now(), "ok")
		}
		st.stopCause = ev.StopCause
		switch ev.StopCause {
		case "doom_loop":
			st.runErr = errors.New("Turn stopped: a repeated tool call was detected (loop guard). Adjust the approach or split the task and retry.")
		case "max_iterations":
			steps := 0
			if rt != nil {
				steps = rt.Config.MaxSteps
			}
			if steps > 0 {
				st.runErr = fmt.Errorf("Turn stopped: max steps reached (max_steps=%d). Raise max_steps (0 = unlimited) in the config or split the task and retry.", steps)
			} else {
				st.runErr = errors.New("Turn stopped: max steps reached. Raise max_steps (0 = unlimited) in the config or split the task and retry.")
			}
		case "context_window":
			st.runErr = errors.New("Turn stopped: the context window is full. Compact the context or start a new session and retry.")
		case "length":
			// cortex passes through this stop reason when the model is cut off at the output token limit
			// (stop_reason=length); a truncated response may have no body text, or a truncated tool call.
			if strings.TrimSpace(assistant.String()) == "" {
				st.runErr = fmt.Errorf("Reply truncated: the model hit the output limit (max_tokens=%d) without producing body text. Raise max_tokens in config.toml (or max_output in [[models]]) and retry.", a.effectiveMaxOutput())
			} else {
				st.runErr = fmt.Errorf("Reply truncated at the output limit (max_tokens=%d); the content may be incomplete and tool calls in the truncated message were not executed. Raise max_tokens and retry, or send \"continue\" to let the model keep writing.", a.effectiveMaxOutput())
			}
		default:
			if ev.StopCause != "" {
				st.runErr = fmt.Errorf("Turn ended early: %s", ev.StopCause)
			}
		}
		// No error and no stop cause, yet the turn produced no assistant text at all: the model gave no body.
		// Distinguish the real causes (context too long, output limit truncation, thinking only, no wrap-up after tools)
		// so a blanket "empty reply" message does not mislead troubleshooting.
		if st.runErr == nil && strings.TrimSpace(assistant.String()) == "" {
			st.runErr = a.emptyReplyError(st)
		}
		return true
	}
	return false
}

// effectiveContextWindow returns the effective context window (tokens).
func (a *Agent) effectiveContextWindow() int {
	if a == nil {
		return 0
	}
	if a.ContextWindow > 0 {
		return a.ContextWindow
	}
	if a.rt != nil {
		return a.rt.ContextWindow()
	}
	return defaultContextWindow
}

// contextUsagePercent returns the context usage percentage of the last request (capped at 100).
func (a *Agent) contextUsagePercent() int {
	if a == nil {
		return 0
	}
	win := a.effectiveContextWindow()
	if win <= 0 || a.LastPromptTokens <= 0 {
		return 0
	}
	pct := a.LastPromptTokens * 100 / win
	if pct > 100 {
		pct = 100
	}
	return pct
}

// effectiveMaxOutput returns the effective max output tokens of a single reply.
func (a *Agent) effectiveMaxOutput() int {
	if a == nil {
		return 0
	}
	if a.MaxOutput > 0 {
		return a.MaxOutput
	}
	if a.rt != nil {
		if info := a.rt.ModelInfo(); info.MaxOutput > 0 {
			return info.MaxOutput
		}
	}
	return defaultMaxOutputTokens
}

// emptyReplyError turns "the model produced no body text" into actionable errors: context too long,
// output limit truncation, thinking only, no wrap-up after tool calls, or a truly empty reply.
func (a *Agent) emptyReplyError(st *turnState) error {
	if pct := a.contextUsagePercent(); pct >= 85 {
		return fmt.Errorf("No content returned this turn: context is %d%% full (about %d/%d tokens) and the model may have aborted because the context is too long. The next message will compact/trim history, or use /compact and /clear, then retry.",
			pct, a.LastPromptTokens, a.effectiveContextWindow())
	}
	maxOut := a.effectiveMaxOutput()
	completion := 0
	sawThinking := false
	toolCalls := 0
	if st != nil {
		completion = st.completionTokens
		sawThinking = st.sawThinking
		toolCalls = st.toolCalls
	}
	truncated := maxOut > 0 && completion > 0 && completion >= maxOut
	switch {
	case sawThinking && truncated:
		return fmt.Errorf("No body text this turn: the model produced only thinking and was cut off at the output limit (max_tokens=%d). Raise max_tokens in config.toml (or max_output in [[models]]) and retry.", maxOut)
	case sawThinking:
		return fmt.Errorf("No body text this turn: the model produced only thinking (%d output tokens) and no final reply. Retry; if it persists, raise max_tokens or check whether the model service drops the body text.", completion)
	case truncated:
		return fmt.Errorf("No body text this turn: the model hit the output limit (max_tokens=%d) and was truncated. Raise max_tokens in config.toml (or max_output in [[models]]) and retry.", maxOut)
	case toolCalls > 0:
		return fmt.Errorf("Ran %d tool calls this turn but the model produced no final body text (empty reply). Send \"continue\" to have the model summarize the results, or retry.", toolCalls)
	default:
		return errors.New("No content returned this turn (the model returned an empty reply). Retry; if it persists, compact the context with /compact or check the model service.")
	}
}

func (a *Agent) handleQuestion(ctx context.Context, rt *Runtime, sess *cortexsession.Session, ev *cortexsession.Event, asked map[string]bool) {
	if ev.QuestionPending && ev.QuestionID != "" && asked[ev.QuestionID] {
		return
	}
	req := QuestionRequest{}
	for _, q := range ev.Questions {
		item := QuestionItem{ID: q.ID, Header: q.Header, Question: q.Question,
			MultiSelect: q.MultiSelect, IsSecret: q.IsSecret}
		for _, opt := range q.Options {
			item.Options = append(item.Options, QuestionOption{Label: opt.Label, Description: opt.Description, Preview: opt.Preview})
		}
		req.Questions = append(req.Questions, item)
	}
	if len(req.Questions) == 0 && strings.TrimSpace(ev.Question) != "" {
		req.Questions = append(req.Questions, QuestionItem{ID: question.LegacyQuestionID, Header: "question", Question: ev.Question})
	}
	if len(req.Questions) == 0 {
		return
	}
	rt.NotifyHook(ctx, HooksQuestionWaiting, map[string]any{
		"question_id": ev.QuestionID, "count": len(req.Questions), "first": req.Questions[0].Question,
	})
	answers := map[string]string{}
	if rt.Toolbox != nil && rt.Toolbox.Questioner != nil {
		if got, err := rt.Toolbox.Questioner.Ask(ctx, req); err == nil && got != nil {
			answers = got
		}
	}
	if ev.QuestionPending && ev.QuestionID != "" {
		asked[ev.QuestionID] = true
		multi := make(map[string][]string, len(answers))
		for k, v := range answers {
			parts := []string{}
			for _, p := range strings.Split(v, ",") {
				if p = strings.TrimSpace(p); p != "" {
					parts = append(parts, p)
				}
			}
			if len(parts) == 0 && strings.TrimSpace(v) != "" {
				parts = []string{strings.TrimSpace(v)}
			}
			multi[k] = parts
		}
		_ = sess.AnswerQuestionWithData(ev.QuestionID, multi)
		return
	}
	// Legacy sentinel mode: the answer is injected as the next turn's input.
	if len(answers) > 0 && ev.ToolCallID != "" {
		raw, _ := json.Marshal(answers)
		_ = sess.AnswerQuestion(ev.ToolCallID, string(raw))
	}
}

func (a *Agent) finishTurn(rt *Runtime, assistant string, emitted *int) {
	a.flushAssistantText(assistant, emitted)
	if strings.TrimSpace(assistant) != "" {
		rt.writeSessionLog("assistant", assistant)
	}
	a.syncUsage()
	// Sync history from the persisted session file (written by the cortex memory provider).
	if rt.Store != nil {
		if id := rt.ActiveSessionID(); id != "" {
			start := time.Now()
			err := store.FlushSession(rt.Store.Dir, id)
			rt.observeStorage("session_flush", time.Since(start), 0, err != nil)
			start = time.Now()
			data, err := store.LoadSession(rt.Store.Dir, id)
			rt.observeStorage("session_load", time.Since(start), 0, err != nil)
			if err == nil {
				a.History = append([]Msg(nil), data.Messages...)
			}
		}
	}
}

func cortexInput(text string, attachments []Attachment) cortextypes.AgentInput {
	if len(attachments) == 0 {
		return cortextypes.NewAgentInput(text)
	}
	parts := []cortextypes.MessagePart{cortextypes.TextPart{Text: text}}
	for _, at := range attachments {
		if data, err := base64.StdEncoding.DecodeString(at.Data); err == nil {
			parts = append(parts, cortextypes.ImageDataPart{Data: data, MIMEType: at.MimeType})
		}
	}
	return cortextypes.NewAgentInputWithParts(parts)
}

// estimateMsgsTokens roughly estimates the context tokens used by the history messages (to refresh the UI right after compaction).
func estimateMsgsTokens(msgs []Msg) int {
	total := 0
	for _, m := range msgs {
		total += cortextypes.RoughTokensForMessage(store.MsgToCortex(m))
	}
	return total
}

// ClearHistory clears the current session context (keeping the session file and the note store).
func (a *Agent) ClearHistory() {
	if a == nil || a.rt == nil {
		return
	}
	rt := a.rt
	rt.closeActiveSession()
	if rt.Store != nil {
		if id := rt.ActiveSessionID(); id != "" {
			if data, err := store.LoadSession(rt.Store.Dir, id); err == nil {
				data.Messages = []Msg{}
				data.Summary = ""
				start := time.Now()
				err = store.SaveSession(rt.Store.Dir, data)
				rt.observeStorage("session_clear", time.Since(start), 0, err != nil)
			}
			// The cortex session caches the compaction summary in memory, so a
			// summary that was cleared on disk would be resurrected on the next
			// turn unless the session object is rebuilt.
			rt.closeActiveSession()
		}
	}
	a.History = nil
	if a.usage != nil {
		a.usage.Reset()
		a.syncUsage()
	} else {
		a.PromptTokens, a.CompletionTokens, a.TotalTokens, a.LastPromptTokens, a.CostUSD = 0, 0, 0, 0, 0
	}
}

// UsageSummary returns cumulative token usage and estimated cost.
func (a *Agent) UsageSummary() string {
	if a == nil {
		return ""
	}
	if a.usage != nil {
		return a.usage.Summary()
	}
	base := fmt.Sprintf("cumulative token usage: prompt=%d completion=%d total=%d", a.PromptTokens, a.CompletionTokens, a.TotalTokens)
	if a.CostUSD > 0 {
		return fmt.Sprintf("%s cost=$%.4f", base, a.CostUSD)
	}
	return base
}
