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

// SchemaVersion is the event contract version written by this package. Events
// without a schema field are legacy v1 records (see docs/internals/inspector.md §3.2).
const SchemaVersion = 2

// Event is one span/observation in the tool-chain trace.
type Event struct {
	Schema       int            `json:"schema,omitempty"`
	TSUS         int64          `json:"ts_us"`
	Kind         string         `json:"kind"`
	Name         string         `json:"name,omitempty"`
	Session      string         `json:"session,omitempty"`
	Turn         int64          `json:"turn,omitempty"`
	TurnID       string         `json:"turn_id,omitempty"`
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
	// now is the injectable clock (nil = time.Now).
	now func() time.Time
	// sink optionally receives every span the turn produces, with its phase
	// ("start" for spans that are still open, "end" for finished ones).
	sink atomic.Pointer[spanSink]
}

// spanSink is the non-blocking hand-off between a Turn and the live trace
// dispatcher. Dispatch is called without holding Turn.mu and must never block.
type spanSink struct{ fn func(phase string, ev Event) }

// SetSink installs the live span sink (nil disables it).
func (r *Recorder) SetSink(fn func(phase string, ev Event)) {
	if r == nil {
		return
	}
	if fn == nil {
		r.sink.Store(nil)
		return
	}
	r.sink.Store(&spanSink{fn: fn})
}

// SetClock overrides the recorder clock (tests). Nil restores time.Now.
func (r *Recorder) SetClock(now func() time.Time) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.now = now
	r.mu.Unlock()
}

func (r *Recorder) clock() time.Time {
	if r != nil {
		r.mu.Lock()
		now := r.now
		r.mu.Unlock()
		if now != nil {
			return now()
		}
	}
	return time.Now()
}

// dispatch hands one span to the live sink. Callers must not hold Turn.mu.
func (r *Recorder) dispatch(phase string, ev Event) {
	if r == nil {
		return
	}
	s := r.sink.Load()
	if s == nil || s.fn == nil {
		return
	}
	s.fn(phase, ev)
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
	if ev.Schema == 0 {
		ev.Schema = SchemaVersion
	}
	if ev.TSUS == 0 {
		ev.TSUS = r.clock().UnixMicro()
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
// turnID is generated by core (the single owner of turn identity) and is
// recorded on every span of the turn.
func (r *Recorder) NewTurn(session, model string, inputChars int, turnID string) *Turn {
	if r == nil {
		return nil
	}
	id := r.turnSeq.Add(1)
	t := &Turn{
		rec:        r,
		id:         id,
		turnID:     turnID,
		session:    session,
		model:      model,
		inputChars: inputChars,
		start:      r.clock(),
		tools:      map[string]ToolStat{},
		toolStart:  map[string]time.Time{},
		execStart:  map[string]time.Time{},
		pending:    map[string]string{},
		openSpans:  map[string]Event{},
	}
	r.current.Store(t)
	t.BeginLLM(t.start)
	return t
}

// Turn accumulates one user turn's metrics and emits span + summary events.
type Turn struct {
	rec     *Recorder
	id      int64
	turnID  string
	session string
	model   string
	start   time.Time
	// ended is set under mu once End ran; late callbacks must not emit.
	ended atomic.Bool
	// closed mirrors ended for the fast path in End (guarded by mu).
	closed bool

	mu sync.Mutex
	// openSpans holds the phase=start projection of every running span
	// (llm / tool / tool_exec) for the live snapshot.
	openSpans      map[string]Event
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

// AddMCP records MCP operation time. The span starts at now-dur; when a
// StartMCP open span with the same (call id, name) exists its start time is
// reused so the end span lines up with the live start row.
func (t *Turn) AddMCP(op string, dur time.Duration, ok bool, callIDs ...string) {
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
	startUS := now.Add(-dur).UnixMicro()
	if open, found := t.closeOpenLocked(KindMCP, callID, op); found {
		if open.TSUS > 0 {
			startUS = open.TSUS
			dur = now.Sub(time.UnixMicro(open.TSUS))
			if dur < 0 {
				dur = 0
			}
		}
	}
	t.mcpUS += dur.Microseconds()
	status := "ok"
	if !ok {
		status = "error"
	}
	ev := t.spanEvent(KindMCP, op, callID, startUS, dur.Microseconds(), status)
	t.emitLocked(ev)
	t.mu.Unlock()
	t.rec.dispatch("end", ev)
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
