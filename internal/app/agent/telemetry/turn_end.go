package telemetry

import (
	"sort"
	"time"
)

// End finalizes the turn and emits the summary event. Every open span is closed
// first with the same clock reading, so all server-side spans end at or before
// the turn end. Cancelled spans are written to the JSONL file and pushed live.
func (t *Turn) End(status string, assistantChars int) *TurnSummary {
	if t == nil {
		return nil
	}
	now := t.rec.clock()
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil
	}
	var closed []Event
	if t.llmActive {
		if ev := t.endLLMLocked(now, status); ev.Kind != "" {
			t.emitLocked(ev)
			closed = append(closed, ev)
		}
	}
	closed = append(closed, t.closeOpenSpansLocked(now)...)
	t.assistantChars = assistantChars
	wall := now.Sub(t.start)
	if wall < 0 {
		wall = 0
	}
	tools := make(map[string]ToolStat, len(t.tools))
	for k, v := range t.tools {
		tools[k] = v
	}
	sum := &TurnSummary{
		Turn:              t.id,
		Session:           t.session,
		Model:             t.model,
		InputChars:        t.inputChars,
		AssistantChars:    t.assistantChars,
		WallUS:            wall.Microseconds(),
		Status:            status,
		Iterations:        t.llmCalls,
		LLMUS:             t.llmUS,
		LLMFirstUS:        t.llmFirstUS,
		LLMFirstCallUS:    t.llmFirstCallUS,
		PromptTokens:      t.promptTokens,
		CompletionTokens:  t.completionTokens,
		CachedTokens:      t.cachedTokens,
		ToolCalls:         t.toolCalls,
		ToolErrors:        t.toolErrors,
		ToolTotalUS:       t.toolTotalUS,
		ToolExecUS:        t.toolExecUS,
		ToolPreExecUS:     t.toolPreExecUS,
		ToolMaxConcurrent: t.maxConcurrent,
		Tools:             tools,
		ApprovalCount:     t.approvalCount,
		ApprovalUS:        t.approvalUS,
		PolicyCount:       t.policyCount,
		PolicyUS:          t.policyUS,
		StorageOps:        t.storageOps,
		StorageUS:         t.storageUS,
		StorageMaxUS:      t.storageMaxUS,
		EventCount:        t.eventCount,
		EventUS:           t.eventUS,
		QuestionWaitUS:    t.questionWaitUS,
		UIEmitUS:          t.uiEmitUS,
		SessionLogUS:      t.sessionLogUS,
		AuditUS:           t.auditUS,
		HookUS:            t.hookUS,
		MCPUS:             t.mcpUS,
		CompactionCount:   t.compactionCount,
	}
	overhead := sum.WallUS - sum.LLMUS - sum.ToolExecUS
	if overhead < 0 {
		overhead = 0
	}
	sum.HostOverheadUS = overhead
	t.closed = true
	t.ended.Store(true)
	t.mu.Unlock()

	turnEvent := Event{
		Schema:  SchemaVersion,
		TSUS:    t.start.UnixMicro(),
		Kind:    KindTurn,
		Name:    "turn",
		Session: t.session,
		Turn:    t.id,
		TurnID:  t.turnID,
		DurUS:   sum.WallUS,
		Status:  status,
		Summary: sum,
	}
	t.rec.Emit(turnEvent)
	// Cancelled spans first, then the turn summary, so the live stream ends
	// with the summary the frontend waits for.
	t.flushSpans(closed)
	t.rec.dispatch("end", turnEvent)
	t.rec.lastSummary.Store(sum)
	t.rec.Flush()
	if t.rec.current.Load() == t {
		t.rec.current.CompareAndSwap(t, nil)
	}
	return sum
}

// closeOpenSpansLocked closes every span still open at turn end (pending tools
// and in-flight tool executions) as cancelled. Caller holds t.mu.
func (t *Turn) closeOpenSpansLocked(now time.Time) []Event {
	if len(t.openSpans) == 0 {
		return nil
	}
	keys := make([]string, 0, len(t.openSpans))
	for k := range t.openSpans {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]Event, 0, len(keys))
	for _, k := range keys {
		open := t.openSpans[k]
		delete(t.openSpans, k)
		start := time.UnixMicro(open.TSUS)
		if open.TSUS == 0 {
			start = t.start
		}
		dur := now.Sub(start)
		if dur < 0 {
			dur = 0
		}
		ev := t.spanEvent(open.Kind, open.Name, open.CallID, start.UnixMicro(), dur.Microseconds(), "cancelled")
		t.emitLocked(ev)
		out = append(out, ev)
	}
	return out
}
