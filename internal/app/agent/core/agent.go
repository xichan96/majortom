package core

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	cortextypes "github.com/xichan96/cortex/agent/types"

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

	// eventMu guards the event listener. The listener is host-owned and stays
	// installed for the lifetime of the runtime, so a turn that is still running
	// keeps streaming to whoever is listening now (a reconnected WebSocket, a
	// refreshed browser tab) instead of dying with the connection that started
	// it. emit takes the read lock, so swapping the listener never races an
	// in-flight emit.
	eventMu sync.RWMutex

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

// SetOnEvent installs the host event listener and returns the previous one, so a
// caller can restore it when it is done. The listener is read under a lock: a
// turn running in another goroutine keeps emitting while the listener changes.
func (a *Agent) SetOnEvent(fn func(Event)) func(Event) {
	if a == nil {
		return nil
	}
	a.eventMu.Lock()
	prev := a.OnEvent
	a.OnEvent = fn
	a.eventMu.Unlock()
	return prev
}

// currentOnEvent returns the installed host event listener.
func (a *Agent) currentOnEvent() func(Event) {
	if a == nil {
		return nil
	}
	a.eventMu.RLock()
	fn := a.OnEvent
	a.eventMu.RUnlock()
	return fn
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
	// Every event is published on the session's live event bus first: that is
	// what fans a turn out to all connections attached to the session, so a
	// connection that attaches mid-turn (browser refresh, WS reconnect) keeps
	// receiving a turn it did not start. The hub never blocks, so a stalled
	// consumer cannot stall the turn.
	if a.rt != nil {
		a.rt.publishLiveEvent(ev)
	}
	// A turn's events also go to the host listener (TUI, eval, scheduler) even
	// when the runtime is a per-session child: the host owns the connection that
	// is currently attached to the session, and that connection may have changed
	// since the turn started.
	if fn := a.currentOnEvent(); fn != nil {
		fn(ev)
		return
	}
	if a.rt != nil && a.rt.parent != nil {
		if host := a.rt.parent.Agent; host != nil {
			if fn := host.currentOnEvent(); fn != nil {
				fn(ev)
				return
			}
		}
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
	case "todo":
		if ev.Content != "" {
			fmt.Fprintln(out, ev.Content)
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
		pendingInbox = rt.taskMgr.store.pendingInbox(preSessionID)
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
	dedup.setLoopGuardHardStop(rt.Config.LoopGuardHardStop)
	dedup.setRepeatReminderConfig(repeatReminderConfig{
		thresholds:   rt.Config.RepeatReminderThresholds,
		include:      rt.Config.RepeatReminderInclude,
		exclude:      rt.Config.RepeatReminderExclude,
		restartAfter: rt.Config.RepeatReminderRestartAfter,
	})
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
	if note := formatInboxContext(pendingInbox); note != "" {
		// Background-task notifications ride on the user message instead of the
		// system prompt: the system prompt is the provider's cache prefix and must
		// not change mid-session.
		agentInput = cortexInput(note+"\n\n"+input, attachments)
	}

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
				a.finishTurn(rt, assistant.String(), &assistantEmitted, st.thinking.String())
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
				a.finishTurn(rt, assistant.String(), &assistantEmitted, st.thinking.String())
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
	// thinking accumulates the reasoning stream of the turn so it can be persisted on the
	// assistant message (and therefore indexed for search).
	thinking strings.Builder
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

func (a *Agent) finishTurn(rt *Runtime, assistant string, emitted *int, thinking string) {
	a.flushAssistantText(assistant, emitted)
	if strings.TrimSpace(assistant) != "" {
		rt.writeSessionLog("assistant", assistant)
	}
	a.syncUsage()
	// Sync history from the persisted session file (written by the cortex memory provider).
	if rt.Store != nil {
		if id := rt.ActiveSessionID(); id != "" {
			// The cortex memory provider does not keep the reasoning stream, so stamp it onto
			// this turn's assistant messages before the search index re-reads the session.
			if strings.TrimSpace(thinking) != "" {
				store.AttachSessionThinking(rt.Store.Dir, id, thinking)
			}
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
	// Title generation runs after the turn so it never blocks the reply; it
	// writes the deterministic fallback first and upgrades it asynchronously.
	rt.maybeGenerateSessionTitle()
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
