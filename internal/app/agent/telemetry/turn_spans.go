package telemetry

import (
	"strings"
	"time"
)

// ID returns the turn's numeric id.
func (t *Turn) ID() int64 {
	if t == nil {
		return 0
	}
	return t.id
}

// TurnID returns the turn's 32-hex identity assigned by core.
func (t *Turn) TurnID() string {
	if t == nil {
		return ""
	}
	return t.turnID
}

// OpenSpans returns a copy of the currently open (phase=start) spans.
func (t *Turn) OpenSpans() []Event {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.openSpans) == 0 {
		return nil
	}
	out := make([]Event, 0, len(t.openSpans))
	for _, ev := range t.openSpans {
		out = append(out, ev)
	}
	return out
}

// openSpanKey builds the open-span table key for one running span.
func openSpanKey(kind, callID, name string) string {
	if kind == KindLLM {
		return KindLLM
	}
	return kind + ":" + callKey(callID, name)
}

// spanEvent builds a v2 span event carrying the turn identity.
func (t *Turn) spanEvent(kind, name, callID string, tsUS, durUS int64, status string) Event {
	return Event{
		Schema:  SchemaVersion,
		TSUS:    tsUS,
		Kind:    kind,
		Name:    name,
		Session: t.session,
		Turn:    t.id,
		TurnID:  t.turnID,
		CallID:  callID,
		DurUS:   durUS,
		Status:  status,
	}
}

// emitLocked writes a finished span to the JSONL file. Caller holds t.mu.
func (t *Turn) emitLocked(ev Event) {
	t.rec.Emit(ev)
}

// flushSpans hands finished spans to the live sink without holding t.mu, so a
// slow or re-entrant subscriber can never deadlock the agent.
func (t *Turn) flushSpans(events []Event) {
	for _, ev := range events {
		t.rec.dispatch("end", ev)
	}
}

// startSpan records a phase=start span in the open table and returns the event
// to hand to the live sink (caller dispatches it after releasing t.mu).
func (t *Turn) startSpanLocked(ev Event) Event {
	ev.Schema = SchemaVersion
	ev.Session = t.session
	ev.Turn = t.id
	ev.TurnID = t.turnID
	ev.Status = "running"
	ev.DurUS = 0
	key := openSpanKey(ev.Kind, ev.CallID, ev.Name)
	t.openSpans[key] = ev
	return ev
}

// closeOpenLocked removes one open span and returns its start time.
func (t *Turn) closeOpenLocked(kind, callID, name string) (Event, bool) {
	key := openSpanKey(kind, callID, name)
	ev, ok := t.openSpans[key]
	if ok {
		delete(t.openSpans, key)
	}
	return ev, ok
}

func callKey(callID, name string) string {
	if strings.TrimSpace(callID) != "" {
		return callID
	}
	return "name:" + name
}

// BeginLLM marks the start of one model request. It is a no-op while a request
// is already active.
func (t *Turn) BeginLLM(at time.Time) {
	if t == nil {
		return
	}
	t.mu.Lock()
	started, ok := t.beginLLMLocked(at)
	t.mu.Unlock()
	if ok {
		t.rec.dispatch("start", started)
	}
}

// beginLLMLocked opens one model-request span and returns its phase=start
// event so the caller can publish it after releasing t.mu.
func (t *Turn) beginLLMLocked(at time.Time) (Event, bool) {
	if t.llmActive || t.closed {
		return Event{}, false
	}
	t.llmPending = false
	t.llmPendingStart = time.Time{}
	t.llmActive = true
	t.llmStart = at
	t.llmFirst = time.Time{}
	started := t.startSpanLocked(Event{
		TSUS:  at.UnixMicro(),
		Kind:  KindLLM,
		Name:  "llm",
		Attrs: map[string]any{"iteration": t.llmCalls + 1},
	})
	return started, true
}

// ensureLLMStartedLocked promotes a pending model request to an active span
// once the first model-output frame arrives. The span start is the time the
// previous tool batch returned (or at when no pending start exists), so the
// measured latency includes the wait for the next model response.
func (t *Turn) ensureLLMStartedLocked(at time.Time) (Event, bool) {
	if t.llmActive || t.closed {
		return Event{}, false
	}
	start := at
	if t.llmPending && !t.llmPendingStart.IsZero() {
		start = t.llmPendingStart
	}
	return t.beginLLMLocked(start)
}

// NoteAssistantChunk records the first streamed token for TTFT.
func (t *Turn) NoteAssistantChunk(at time.Time) {
	if t == nil {
		return
	}
	t.mu.Lock()
	started, opened := t.ensureLLMStartedLocked(at)
	if t.llmActive && t.llmFirst.IsZero() {
		t.llmFirst = at
	}
	t.mu.Unlock()
	if opened {
		t.rec.dispatch("start", started)
	}
}

// NoteLLMEvent records the first observable event (token or tool call) of the
// current model request.
func (t *Turn) NoteLLMEvent(at time.Time) {
	if t == nil {
		return
	}
	t.mu.Lock()
	started, opened := t.ensureLLMStartedLocked(at)
	if t.llmActive && t.llmFirst.IsZero() {
		t.llmFirst = at
	}
	t.mu.Unlock()
	if opened {
		t.rec.dispatch("start", started)
	}
}

// NoteToolInputDelta records a streamed tool-argument frame. It is model output
// and therefore starts the pending model request before any tool call executes.
func (t *Turn) NoteToolInputDelta(at time.Time) {
	t.NoteLLMEvent(at)
}

// NoteLLMUsage records the token usage reported for the current model request.
// It is attached to the LLM span when that span ends. If no model-output frame
// was observed yet (tool-call-only response), it opens the span from the
// pending start so the usage still lands on this call.
func (t *Turn) NoteLLMUsage(at time.Time, prompt, completion, cached int) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	started, opened := t.ensureLLMStartedLocked(at)
	t.llmCallPromptTokens = prompt
	t.llmCallCompletionTokens = completion
	t.llmCallCachedTokens = cached
	t.mu.Unlock()
	if opened {
		t.rec.dispatch("start", started)
	}
}

// endLLMLocked closes the active llm span and returns it (zero value when no
// span was active). Caller holds t.mu and emits/flushes the returned event.
func (t *Turn) endLLMLocked(at time.Time, status string) Event {
	if !t.llmActive {
		return Event{}
	}
	dur := at.Sub(t.llmStart)
	if dur < 0 {
		dur = 0
	}
	first := dur
	if !t.llmFirst.IsZero() && t.llmFirst.After(t.llmStart) {
		first = t.llmFirst.Sub(t.llmStart)
		if first > dur {
			first = dur
		}
	}
	t.llmActive = false
	t.llmCalls++
	t.llmUS += dur.Microseconds()
	if t.llmCalls == 1 {
		t.llmFirstCallUS = first.Microseconds()
	}
	if first > 0 && (t.llmFirstUS == 0 || first < time.Duration(t.llmFirstUS)*time.Microsecond) {
		t.llmFirstUS = first.Microseconds()
	}
	attrs := map[string]any{
		"iteration": t.llmCalls,
	}
	if t.llmCallPromptTokens > 0 {
		attrs["prompt_tokens"] = t.llmCallPromptTokens
	}
	if t.llmCallCompletionTokens > 0 {
		attrs["completion_tokens"] = t.llmCallCompletionTokens
	}
	if t.llmCallCachedTokens > 0 {
		attrs["cached_tokens"] = t.llmCallCachedTokens
	}
	_, _ = t.closeOpenLocked(KindLLM, "", "llm")
	ev := t.spanEvent(KindLLM, "llm", "", t.llmStart.UnixMicro(), dur.Microseconds(), status)
	ev.FirstUS = first.Microseconds()
	ev.Attrs = attrs
	t.llmCallPromptTokens = 0
	t.llmCallCompletionTokens = 0
	t.llmCallCachedTokens = 0
	return ev
}

// EndLLM finishes the active model request and starts the next one only when
// called explicitly via BeginLLM.
func (t *Turn) EndLLM(at time.Time, status string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.llmPending = false
	t.llmPendingStart = time.Time{}
	ev := t.endLLMLocked(at, status)
	if ev.Kind != "" {
		t.emitLocked(ev)
	}
	t.mu.Unlock()
	if ev.Kind != "" {
		t.rec.dispatch("end", ev)
	}
}

// NoteToolCall records a tool invocation observed by the host and ends the
// current LLM span (the model finished streaming its tool calls).
func (t *Turn) NoteToolCall(callID, name string, at time.Time) {
	if t == nil {
		return
	}
	var out []Event
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	key := callKey(callID, name)
	if _, seen := t.toolStart[key]; seen {
		t.mu.Unlock()
		return
	}
	if t.llmActive {
		if t.llmFirst.IsZero() {
			t.llmFirst = at
		}
		if ev := t.endLLMLocked(at, "ok"); ev.Kind != "" {
			t.emitLocked(ev)
			out = append(out, ev)
		}
	}
	t.llmPending = false
	t.toolStart[key] = at
	if es, ok := t.execStart[key]; ok && es.Before(at) {
		t.toolStart[key] = es
	}
	t.pending[key] = name
	started := t.startSpanLocked(Event{
		TSUS:   t.toolStart[key].UnixMicro(),
		Kind:   KindTool,
		Name:   name,
		CallID: callID,
	})
	t.mu.Unlock()
	t.flushSpans(out)
	t.rec.dispatch("start", started)
}

// NoteToolResult records the host-observed tool result and closes the span.
func (t *Turn) NoteToolResult(callID, name string, isError bool, at time.Time) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	var out []Event
	closedTool := false
	key := callKey(callID, name)
	if start, ok := t.toolStart[key]; ok {
		closedTool = true
		dur := at.Sub(start)
		if dur < 0 {
			dur = 0
		}
		status := "ok"
		if isError {
			status = "error"
			t.toolErrors++
		}
		t.toolCalls++
		t.toolTotalUS += dur.Microseconds()
		st := t.tools[name]
		st.Calls++
		if isError {
			st.Errors++
		}
		st.TotalUS += dur.Microseconds()
		if d := dur.Microseconds(); d > st.MaxUS {
			st.MaxUS = d
		}
		t.tools[name] = st
		_, _ = t.closeOpenLocked(KindTool, callID, name)
		ev := t.spanEvent(KindTool, name, callID, start.UnixMicro(), dur.Microseconds(), status)
		t.emitLocked(ev)
		out = append(out, ev)
		delete(t.toolStart, key)
		delete(t.pending, key)
	}
	// The next model request can only start once every pending tool returned.
	// The span opens immediately with this time as its start, so the wait for
	// the next model response is visible as a running LLM row. It only opens
	// when a tool actually closed: a stray result must not invent a new request.
	if closedTool && len(t.pending) == 0 && !t.llmActive && !t.closed {
		t.llmPending = true
		t.llmPendingStart = at
		started, opened := t.beginLLMLocked(at)
		t.mu.Unlock()
		t.flushSpans(out)
		if opened {
			t.rec.dispatch("start", started)
		}
		return
	}
	t.mu.Unlock()
	t.flushSpans(out)
}

// ToolExecStart marks the start of actual tool execution. callID / name identify
// the running span in the open-span snapshot.
func (t *Turn) ToolExecStart(callID, name string) {
	if t == nil {
		return
	}
	now := t.rec.clock()
	t.mu.Lock()
	t.activeExec++
	if t.activeExec > t.maxConcurrent {
		t.maxConcurrent = t.activeExec
	}
	if t.closed {
		t.mu.Unlock()
		return
	}
	key := callKey(callID, name)
	t.execStart[key] = now
	started := t.startSpanLocked(Event{
		TSUS:   now.UnixMicro(),
		Kind:   KindToolExec,
		Name:   name,
		CallID: callID,
	})
	t.mu.Unlock()
	t.rec.dispatch("start", started)
}

// ToolExecEnd records one tool execution span. execDur is the execution
// duration and pre is elapsed time from pipeline entry (validation /
// authorization / approval) to execution start. The span timestamp is the real
// execution start (at - execDur); pre is reported separately so approval and
// policy waits stay outside the execution interval.
func (t *Turn) ToolExecEnd(callID, name string, execDur, pre time.Duration, isError bool, at time.Time) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	if t.activeExec > 0 {
		t.activeExec--
	}
	dur := execDur
	if dur < 0 {
		dur = 0
	}
	if pre < 0 {
		pre = 0
	}
	status := "ok"
	if isError {
		status = "error"
	}
	t.toolExecUS += dur.Microseconds()
	t.toolPreExecUS += pre.Microseconds()
	st := t.tools[name]
	st.ExecUS += dur.Microseconds()
	st.PreExecUS += pre.Microseconds()
	t.tools[name] = st
	execStart := at.Add(-dur)
	key := callKey(callID, name)
	t.execStart[key] = execStart
	if cur, ok := t.toolStart[key]; ok && execStart.Before(cur) {
		t.toolStart[key] = execStart
	}
	_, _ = t.closeOpenLocked(KindToolExec, callID, name)
	ev := t.spanEvent(KindToolExec, name, callID, execStart.UnixMicro(), dur.Microseconds(), status)
	ev.PreUS = pre.Microseconds()
	t.emitLocked(ev)
	t.mu.Unlock()
	t.rec.dispatch("end", ev)
}

// firstCallID picks the optional call id passed by variadic span methods.
func firstCallID(ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	return strings.TrimSpace(ids[0])
}

// AddPolicy records one policy evaluation. The span starts at now-dur.
// An optional call id attributes the span to one tool call.
func (t *Turn) AddPolicy(name string, dur time.Duration, status string, callIDs ...string) {
	if t == nil {
		return
	}
	if dur < 0 {
		dur = 0
	}
	callID := firstCallID(callIDs)
	now := t.rec.clock()
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.policyCount++
	t.policyUS += dur.Microseconds()
	ev := t.spanEvent(KindPolicy, name, callID, now.Add(-dur).UnixMicro(), dur.Microseconds(), status)
	t.emitLocked(ev)
	t.mu.Unlock()
	t.rec.dispatch("end", ev)
}

// AddApproval records one approval wait. The span starts at now-dur.
// An optional call id attributes the span to one tool call.
func (t *Turn) AddApproval(name string, dur time.Duration, status string, callIDs ...string) {
	if t == nil {
		return
	}
	if dur < 0 {
		dur = 0
	}
	callID := firstCallID(callIDs)
	now := t.rec.clock()
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.approvalCount++
	t.approvalUS += dur.Microseconds()
	ev := t.spanEvent(KindApproval, name, callID, now.Add(-dur).UnixMicro(), dur.Microseconds(), status)
	t.emitLocked(ev)
	t.mu.Unlock()
	t.rec.dispatch("end", ev)
}

// StartMCP records the live start of an MCP tool call. The final AddMCP span
// closes it (and matches the same call id) when the call returns.
func (t *Turn) StartMCP(name, callID string) {
	if t == nil {
		return
	}
	now := t.rec.clock()
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	ev := t.spanEvent(KindMCP, name, callID, now.UnixMicro(), 0, "running")
	ev = t.startSpanLocked(ev)
	t.mu.Unlock()
	t.rec.dispatch("start", ev)
}

// AddStorage records a persistence operation. Only slow operations are emitted
// individually; all operations are folded into the turn summary. Storage spans
// are never pushed to the live Inspector.
func (t *Turn) AddStorage(op string, dur time.Duration, bytes int, isError bool) {
	if t == nil {
		return
	}
	if dur < 0 {
		dur = 0
	}
	us := dur.Microseconds()
	now := t.rec.clock()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return
	}
	t.storageOps++
	t.storageUS += us
	if us > t.storageMaxUS {
		t.storageMaxUS = us
	}
	if us >= KindStorageSlowUS {
		status := "ok"
		if isError {
			status = "error"
		}
		ev := t.spanEvent(KindStorage, op, "", now.Add(-dur).UnixMicro(), us, status)
		ev.Bytes = bytes
		t.emitLocked(ev)
	}
}
