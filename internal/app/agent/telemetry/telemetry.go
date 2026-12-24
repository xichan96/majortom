// Package telemetry records lightweight structured spans for majortom's turn and
// tool-call chain. Events are append-only JSONL so they can be inspected with
// `majortom trace` or any JSON line tool. Recording is lock-protected and buffered;
// a full queue or write failure never blocks agent execution.
package telemetry

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Event is one span/observation in the tool-chain trace.
type Event struct {
	TSUS         int64          `json:"ts_us"`
	Kind         string         `json:"kind"`
	Name         string         `json:"name,omitempty"`
	Session      string         `json:"session,omitempty"`
	Turn         int64          `json:"turn,omitempty"`
	CallID       string         `json:"call_id,omitempty"`
	DurUS        int64          `json:"dur_us"`
	FirstUS      int64          `json:"first_us,omitempty"`
	PreUS        int64          `json:"pre_us,omitempty"`
	Status       string         `json:"status,omitempty"`
	Bytes        int            `json:"bytes,omitempty"`
	TokensIn     int            `json:"in_tokens,omitempty"`
	TokensOut    int            `json:"out_tokens,omitempty"`
	TokensCached int            `json:"cached_tokens,omitempty"`
	Attrs        map[string]any `json:"attrs,omitempty"`
	Summary      *TurnSummary   `json:"summary,omitempty"`
}

// Event kinds.
const (
	KindTurn          = "turn"
	KindLLM           = "llm"
	KindTool          = "tool"
	KindToolExec      = "tool_exec"
	KindApproval      = "approval"
	KindPolicy        = "policy"
	KindStorage       = "storage"
	KindMCP           = "mcp"
	KindCompaction    = "compaction"
	KindStorageSlowUS = 1000 // emit individual storage spans above 1ms
)

// ToolStat is the per-tool aggregate recorded in a TurnSummary.
type ToolStat struct {
	Calls     int   `json:"calls"`
	Errors    int   `json:"errors"`
	TotalUS   int64 `json:"total_us"`
	ExecUS    int64 `json:"exec_us"`
	PreExecUS int64 `json:"pre_exec_us"`
	MaxUS     int64 `json:"max_us"`
}

// TurnSummary is emitted once at the end of each turn and powers `majortom trace`.
type TurnSummary struct {
	Turn              int64               `json:"turn"`
	Session           string              `json:"session,omitempty"`
	Model             string              `json:"model,omitempty"`
	InputChars        int                 `json:"input_chars"`
	AssistantChars    int                 `json:"assistant_chars"`
	WallUS            int64               `json:"wall_us"`
	Status            string              `json:"status,omitempty"`
	Iterations        int                 `json:"iterations"`
	LLMUS             int64               `json:"llm_us"`
	LLMFirstUS        int64               `json:"llm_first_us,omitempty"`
	LLMFirstCallUS    int64               `json:"llm_first_call_us,omitempty"`
	PromptTokens      int                 `json:"prompt_tokens,omitempty"`
	CompletionTokens  int                 `json:"completion_tokens,omitempty"`
	CachedTokens      int                 `json:"cached_tokens,omitempty"`
	ToolCalls         int                 `json:"tool_calls"`
	ToolErrors        int                 `json:"tool_errors"`
	ToolTotalUS       int64               `json:"tool_total_us"`
	ToolExecUS        int64               `json:"tool_exec_us"`
	ToolPreExecUS     int64               `json:"tool_pre_exec_us"`
	ToolMaxConcurrent int                 `json:"tool_max_concurrent"`
	Tools             map[string]ToolStat `json:"tools,omitempty"`
	ApprovalCount     int                 `json:"approval_count,omitempty"`
	ApprovalUS        int64               `json:"approval_us,omitempty"`
	PolicyCount       int                 `json:"policy_count,omitempty"`
	PolicyUS          int64               `json:"policy_us,omitempty"`
	StorageOps        int                 `json:"storage_ops,omitempty"`
	StorageUS         int64               `json:"storage_us,omitempty"`
	StorageMaxUS      int64               `json:"storage_max_us,omitempty"`
	EventCount        int                 `json:"event_count,omitempty"`
	EventUS           int64               `json:"event_us,omitempty"`
	QuestionWaitUS    int64               `json:"question_wait_us,omitempty"`
	UIEmitUS          int64               `json:"ui_emit_us,omitempty"`
	SessionLogUS      int64               `json:"session_log_us,omitempty"`
	AuditUS           int64               `json:"audit_us,omitempty"`
	HookUS            int64               `json:"hook_us,omitempty"`
	MCPUS             int64               `json:"mcp_us,omitempty"`
	CompactionCount   int                 `json:"compaction_count,omitempty"`
	// HostOverheadUS is wall time not attributed to LLM or tool execution.
	HostOverheadUS int64 `json:"host_overhead_us,omitempty"`
}

// PathForDataDir returns the default trace file path under a majortom data dir.
func PathForDataDir(dataDir string) string {
	if strings.TrimSpace(dataDir) == "" {
		return ""
	}
	return filepath.Join(dataDir, "traces", "toolchain.jsonl")
}

// Recorder is an append-only JSONL sink plus the live turn tracker.
type Recorder struct {
	mu          sync.Mutex
	f           *os.File
	w           *bufio.Writer
	path        string
	closed      bool
	turnSeq     atomic.Int64
	current     atomic.Pointer[Turn]
	lastSummary atomic.Pointer[TurnSummary]
	totalEv     atomic.Int64
	writeErr    atomic.Int64
}

// Open opens (or creates) the trace file for append.
func Open(path string) (*Recorder, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, fmt.Errorf("telemetry: empty path")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	return &Recorder{
		f:    f,
		w:    bufio.NewWriterSize(f, 64<<10),
		path: path,
	}, nil
}

// Path returns the trace file path.
func (r *Recorder) Path() string {
	if r == nil {
		return ""
	}
	return r.path
}

// Emit appends one event. It never blocks on I/O beyond the buffered write.
func (r *Recorder) Emit(ev Event) {
	if r == nil {
		return
	}
	if ev.TSUS == 0 {
		ev.TSUS = time.Now().UnixMicro()
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return
	}
	raw = append(raw, '\n')
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.w == nil {
		return
	}
	if _, err := r.w.Write(raw); err != nil {
		r.writeErr.Add(1)
		return
	}
	r.totalEv.Add(1)
	if r.w.Buffered() > 48<<10 {
		_ = r.w.Flush()
	}
}

// Flush drains the buffered writer to the OS.
func (r *Recorder) Flush() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.w != nil && !r.closed {
		_ = r.w.Flush()
	}
}

// Close flushes and closes the trace file. It is idempotent.
func (r *Recorder) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.closed = true
	if r.w != nil {
		_ = r.w.Flush()
	}
	if r.f != nil {
		_ = r.f.Close()
	}
}

// Stats returns total recorded events and write failures.
func (r *Recorder) Stats() (events, writeErrors int64) {
	if r == nil {
		return 0, 0
	}
	return r.totalEv.Load(), r.writeErr.Load()
}

// Current returns the active turn, if any.
func (r *Recorder) Current() *Turn {
	if r == nil {
		return nil
	}
	return r.current.Load()
}

// LastSummary returns the most recently completed turn summary.
func (r *Recorder) LastSummary() *TurnSummary {
	if r == nil {
		return nil
	}
	return r.lastSummary.Load()
}

// NewTurn creates and activates a turn tracker. Turns are serial per runtime.
func (r *Recorder) NewTurn(session, model string, inputChars int) *Turn {
	if r == nil {
		return nil
	}
	id := r.turnSeq.Add(1)
	t := &Turn{
		rec:        r,
		id:         id,
		session:    session,
		model:      model,
		inputChars: inputChars,
		start:      time.Now(),
		tools:      map[string]ToolStat{},
		toolStart:  map[string]time.Time{},
		execStart:  map[string]time.Time{},
		pending:    map[string]string{},
	}
	t.BeginLLM(t.start)
	r.current.Store(t)
	return t
}

// Turn accumulates one user turn's metrics and emits span + summary events.
type Turn struct {
	rec     *Recorder
	id      int64
	session string
	model   string
	start   time.Time
	ended   bool

	mu             sync.Mutex
	inputChars     int
	assistantChars int
	llmStart       time.Time
	llmFirst       time.Time
	llmActive      bool
	// llmPending 表示上一批工具已全部返回、下一次模型请求尚未收到任何
	// 模型输出帧；llmPendingStart 记录下一请求的近似开始时间。
	llmPending      bool
	llmPendingStart time.Time
	// 当前模型请求的 token 明细（由 EventTypeLLMUsage 写入，随 llm span 输出）。
	llmCallPromptTokens     int
	llmCallCompletionTokens int
	llmCallCachedTokens     int
	llmCalls                int
	llmUS                   int64
	llmFirstCallUS          int64
	llmFirstUS              int64
	promptTokens            int
	completionTokens        int
	cachedTokens            int
	tools                   map[string]ToolStat
	toolStart               map[string]time.Time
	execStart               map[string]time.Time
	pending                 map[string]string
	toolCalls               int
	toolErrors              int
	toolTotalUS             int64
	toolExecUS              int64
	toolPreExecUS           int64
	activeExec              int
	maxConcurrent           int
	approvalCount           int
	approvalUS              int64
	policyCount             int
	policyUS                int64
	storageOps              int
	storageUS               int64
	storageMaxUS            int64
	eventCount              int
	eventUS                 int64
	questionWaitUS          int64
	uiEmitUS                int64
	sessionLogUS            int64
	auditUS                 int64
	hookUS                  int64
	mcpUS                   int64
	compactionCount         int
}

// ID returns the turn's numeric id.
func (t *Turn) ID() int64 {
	if t == nil {
		return 0
	}
	return t.id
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
	defer t.mu.Unlock()
	t.beginLLMLocked(at)
}

func (t *Turn) beginLLMLocked(at time.Time) {
	if t.llmActive || t.ended {
		return
	}
	t.llmPending = false
	t.llmPendingStart = time.Time{}
	t.llmActive = true
	t.llmStart = at
	t.llmFirst = time.Time{}
}

// ensureLLMStartedLocked promotes a pending model request to an active span
// once the first model-output frame arrives. The span start is the time the
// previous tool batch returned (or at when no pending start exists), so the
// measured latency includes the wait for the next model response.
func (t *Turn) ensureLLMStartedLocked(at time.Time) {
	if t.llmActive || t.ended {
		return
	}
	start := at
	if t.llmPending && !t.llmPendingStart.IsZero() {
		start = t.llmPendingStart
	}
	t.beginLLMLocked(start)
}

// NoteAssistantChunk records the first streamed token for TTFT.
func (t *Turn) NoteAssistantChunk(at time.Time) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ensureLLMStartedLocked(at)
	if t.llmActive && t.llmFirst.IsZero() {
		t.llmFirst = at
	}
}

// NoteLLMEvent records the first observable event (token or tool call) of the
// current model request.
func (t *Turn) NoteLLMEvent(at time.Time) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ensureLLMStartedLocked(at)
	if t.llmActive && t.llmFirst.IsZero() {
		t.llmFirst = at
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
	defer t.mu.Unlock()
	if t.ended {
		return
	}
	t.ensureLLMStartedLocked(at)
	t.llmCallPromptTokens = prompt
	t.llmCallCompletionTokens = completion
	t.llmCallCachedTokens = cached
}

// endLLMLocked emits the llm span. Caller holds t.mu.
func (t *Turn) endLLMLocked(at time.Time, status string) {
	if !t.llmActive {
		return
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
	t.rec.Emit(Event{
		TSUS:    t.llmStart.UnixMicro(),
		Kind:    KindLLM,
		Name:    "llm",
		Session: t.session,
		Turn:    t.id,
		DurUS:   dur.Microseconds(),
		FirstUS: first.Microseconds(),
		Status:  status,
		Attrs:   attrs,
	})
	t.llmCallPromptTokens = 0
	t.llmCallCompletionTokens = 0
	t.llmCallCachedTokens = 0
}

// EndLLM finishes the active model request and starts the next one only when
// called explicitly via BeginLLM.
func (t *Turn) EndLLM(at time.Time, status string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.llmPending = false
	t.llmPendingStart = time.Time{}
	t.endLLMLocked(at, status)
}

// NoteToolCall records a tool invocation observed by the host and ends the
// current LLM span (the model finished streaming its tool calls).
func (t *Turn) NoteToolCall(callID, name string, at time.Time) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ended {
		return
	}
	key := callKey(callID, name)
	if _, seen := t.toolStart[key]; seen {
		return
	}
	if t.llmActive {
		if t.llmFirst.IsZero() {
			t.llmFirst = at
		}
		t.endLLMLocked(at, "ok")
	}
	t.llmPending = false
	t.toolStart[key] = at
	if es, ok := t.execStart[key]; ok && es.Before(at) {
		t.toolStart[key] = es
	}
	t.pending[key] = name
}

// NoteToolResult records the host-observed tool result and closes the span.
func (t *Turn) NoteToolResult(callID, name string, isError bool, at time.Time) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ended {
		return
	}
	key := callKey(callID, name)
	if start, ok := t.toolStart[key]; ok {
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
		t.rec.Emit(Event{
			TSUS:    start.UnixMicro(),
			Kind:    KindTool,
			Name:    name,
			Session: t.session,
			Turn:    t.id,
			CallID:  callID,
			DurUS:   dur.Microseconds(),
			Status:  status,
		})
		delete(t.toolStart, key)
		delete(t.pending, key)
	}
	// The next model request can only start once every pending tool returned.
	// Do not open the LLM span yet: a response may contain several tool calls
	// that the engine executes one-by-one, so a sibling ToolCall event would
	// otherwise close a bogus microsecond span. The span opens on the first
	// model-output frame (thinking/text/tool-input delta) using this time as
	// its start.
	if len(t.pending) == 0 && !t.llmActive && !t.ended {
		t.llmPending = true
		t.llmPendingStart = at
	}
}

// ToolExecStart marks the start of actual tool execution.
func (t *Turn) ToolExecStart() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.activeExec++
	if t.activeExec > t.maxConcurrent {
		t.maxConcurrent = t.activeExec
	}
}

// ToolExecEnd records one tool execution span. execDur is the execution
// duration and pre is elapsed time from pipeline entry (validation /
// authorization / approval) to execution start.
func (t *Turn) ToolExecEnd(callID, name string, execDur, pre time.Duration, isError bool, at time.Time) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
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
	startTS := at.Add(-dur - pre)
	key := callKey(callID, name)
	t.execStart[key] = startTS
	if cur, ok := t.toolStart[key]; ok && startTS.Before(cur) {
		t.toolStart[key] = startTS
	}
	if t.ended {
		return
	}
	t.rec.Emit(Event{
		TSUS:    at.Add(-dur - pre).UnixMicro(),
		Kind:    KindToolExec,
		Name:    name,
		Session: t.session,
		Turn:    t.id,
		CallID:  callID,
		DurUS:   dur.Microseconds(),
		PreUS:   pre.Microseconds(),
		Status:  status,
	})
}

// AddPolicy records one policy evaluation.
func (t *Turn) AddPolicy(name string, dur time.Duration, status string) {
	if t == nil {
		return
	}
	if dur < 0 {
		dur = 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.policyCount++
	t.policyUS += dur.Microseconds()
	t.rec.Emit(Event{
		Kind:    KindPolicy,
		Name:    name,
		Session: t.session,
		Turn:    t.id,
		DurUS:   dur.Microseconds(),
		Status:  status,
	})
}

// AddApproval records one approval wait.
func (t *Turn) AddApproval(name string, dur time.Duration, status string) {
	if t == nil {
		return
	}
	if dur < 0 {
		dur = 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.approvalCount++
	t.approvalUS += dur.Microseconds()
	t.rec.Emit(Event{
		Kind:    KindApproval,
		Name:    name,
		Session: t.session,
		Turn:    t.id,
		DurUS:   dur.Microseconds(),
		Status:  status,
	})
}

// AddStorage records a persistence operation. Only slow operations are emitted
// individually; all operations are folded into the turn summary.
func (t *Turn) AddStorage(op string, dur time.Duration, bytes int, isError bool) {
	if t == nil {
		return
	}
	if dur < 0 {
		dur = 0
	}
	us := dur.Microseconds()
	t.mu.Lock()
	defer t.mu.Unlock()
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
		t.rec.Emit(Event{
			Kind:    KindStorage,
			Name:    op,
			Session: t.session,
			Turn:    t.id,
			DurUS:   us,
			Bytes:   bytes,
			Status:  status,
		})
	}
}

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

// AddMCP records MCP operation time.
func (t *Turn) AddMCP(op string, dur time.Duration, ok bool) {
	if t == nil {
		return
	}
	if dur < 0 {
		dur = 0
	}
	t.mu.Lock()
	t.mcpUS += dur.Microseconds()
	status := "ok"
	if !ok {
		status = "error"
	}
	t.rec.Emit(Event{
		Kind:    KindMCP,
		Name:    op,
		Session: t.session,
		Turn:    t.id,
		DurUS:   dur.Microseconds(),
		Status:  status,
	})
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

// End finalizes the turn and emits the summary event.
func (t *Turn) End(status string, assistantChars int) *TurnSummary {
	if t == nil {
		return nil
	}
	now := time.Now()
	t.mu.Lock()
	if t.ended {
		t.mu.Unlock()
		return nil
	}
	if t.llmActive {
		t.endLLMLocked(now, status)
	}
	t.ended = true
	t.assistantChars = assistantChars
	wall := now.Sub(t.start)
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
	t.mu.Unlock()

	t.rec.Emit(Event{
		TSUS:    t.start.UnixMicro(),
		Kind:    KindTurn,
		Name:    "turn",
		Session: t.session,
		Turn:    t.id,
		DurUS:   sum.WallUS,
		Status:  status,
		Summary: sum,
	})
	t.rec.lastSummary.Store(sum)
	t.rec.Flush()
	if t.rec.current.Load() == t {
		t.rec.current.CompareAndSwap(t, nil)
	}
	return sum
}
