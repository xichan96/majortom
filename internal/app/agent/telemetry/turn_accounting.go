package telemetry

import "time"

// Host-side accounting helpers on Turn: each one adds a duration measured by the
// runtime host to a running total on the turn. They are deliberately tiny and
// lock-protected; the heavy span logic lives in turn_spans.go.

// AddQuestionWait records time the event loop spent blocked waiting for the
// user to answer a question; excluded from event-handler CPU time.
func (t *Turn) AddQuestionWait(dur time.Duration) {
	if t == nil {
		return
	}
	if dur < 0 {
		dur = 0
	}
	t.mu.Lock()
	t.questionWaitUS += dur.Microseconds()
	t.mu.Unlock()
}

// AddEventHandler records time spent translating one session event.
func (t *Turn) AddEventHandler(dur time.Duration) {
	if t == nil {
		return
	}
	if dur < 0 {
		dur = 0
	}
	t.mu.Lock()
	t.eventCount++
	t.eventUS += dur.Microseconds()
	t.mu.Unlock()
}

// AddUIEmit records time spent delivering an event to the host UI callback.
func (t *Turn) AddUIEmit(dur time.Duration) {
	if t == nil {
		return
	}
	if dur < 0 {
		dur = 0
	}
	t.mu.Lock()
	t.uiEmitUS += dur.Microseconds()
	t.mu.Unlock()
}

// AddSessionLog records Markdown session-log write time.
func (t *Turn) AddSessionLog(dur time.Duration) {
	if t == nil {
		return
	}
	if dur < 0 {
		dur = 0
	}
	t.mu.Lock()
	t.sessionLogUS += dur.Microseconds()
	t.mu.Unlock()
}

// AddAudit records audit-log write time.
func (t *Turn) AddAudit(dur time.Duration) {
	if t == nil {
		return
	}
	if dur < 0 {
		dur = 0
	}
	t.mu.Lock()
	t.auditUS += dur.Microseconds()
	t.mu.Unlock()
}

// AddHook records lifecycle hook execution time.
func (t *Turn) AddHook(dur time.Duration) {
	if t == nil {
		return
	}
	if dur < 0 {
		dur = 0
	}
	t.mu.Lock()
	t.hookUS += dur.Microseconds()
	t.mu.Unlock()
}

// AddCompaction records one context compaction observation.
func (t *Turn) AddCompaction() {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.compactionCount++
	t.mu.Unlock()
}

// SetUsage records turn token usage.
func (t *Turn) SetUsage(prompt, completion, cached int) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.promptTokens = prompt
	t.completionTokens = completion
	t.cachedTokens = cached
	t.mu.Unlock()
}
