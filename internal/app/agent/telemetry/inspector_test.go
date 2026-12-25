package telemetry

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeClock is an injectable clock: every span timestamp comes from it, so the
// time invariants can be asserted exactly.
type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time  { return c.t }
func (c *fakeClock) set(t time.Time) { c.t = t }
func (c *fakeClock) add(d time.Duration) time.Time {
	c.t = c.t.Add(d)
	return c.t
}

func newClockedRecorder(t *testing.T) (*Recorder, *fakeClock, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "traces", "toolchain.jsonl")
	rec, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	clock := &fakeClock{t: time.UnixMicro(1766660000000000)}
	rec.SetClock(clock.now)
	t.Cleanup(rec.Close)
	return rec, clock, path
}

// TestSpanTimeInvariants checks the v2 contract: ts_us is the span start,
// dur_us the duration, end == ts_us + dur_us, tool_exec starts at the real
// execution start, and every server span ends at or before the turn end.
func TestSpanTimeInvariants(t *testing.T) {
	rec, clock, path := newClockedRecorder(t)
	turn := rec.NewTurn("sess-1", "model-x", 10, "8f4c2a1b9d3e4f60a1b2c3d4e5f60718")

	// LLM round 1: 80ms, first token after 20ms.
	clock.add(20 * time.Millisecond)
	turn.NoteAssistantChunk(clock.now())
	clock.add(60 * time.Millisecond)
	turn.NoteToolCall("call-1", "Read", clock.now())

	// Tool: 5ms pre (approval + policy) then 30ms execution. Both pre spans are
	// recorded at the moment they finished, inside the pre window.
	clock.add(4 * time.Millisecond)
	turn.AddApproval("Read", 4*time.Millisecond, "allowed")
	clock.add(time.Millisecond)
	turn.AddPolicy("read_only", time.Millisecond, "allow")
	execStart := clock.now()
	turn.ToolExecStart("call-1", "Read")
	execEnd := clock.add(30 * time.Millisecond)
	turn.ToolExecEnd("call-1", "Read", 30*time.Millisecond, 5*time.Millisecond, false, execEnd)
	turn.NoteToolResult("call-1", "Read", false, clock.now())

	// LLM round 2: 50ms.
	clock.add(50 * time.Millisecond)
	turn.EndLLM(clock.now(), "ok")
	turn.AddMCP("mcp_call", 7*time.Millisecond, true)
	turn.AddStorage("session_add_message", 3*time.Millisecond, 0, false)
	sum := turn.End("ok", 4)
	if sum == nil {
		t.Fatal("nil summary")
	}
	turnEndUS := turn.start.UnixMicro() + sum.WallUS

	events, err := ReadEvents(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) == 0 {
		t.Fatal("no events written")
	}
	for _, ev := range events {
		if ev.Schema != SchemaVersion {
			t.Errorf("event %s schema = %d, want %d", ev.Kind, ev.Schema, SchemaVersion)
		}
		if ev.TurnID != "8f4c2a1b9d3e4f60a1b2c3d4e5f60718" {
			t.Errorf("event %s turn_id = %q", ev.Kind, ev.TurnID)
		}
		if end := ev.TSUS + ev.DurUS; end > turnEndUS {
			t.Errorf("event %s ends at %d, after turn end %d", ev.Kind, end, turnEndUS)
		}
	}
	var toolExec, approval, policy, mcp, storage *Event
	for i := range events {
		switch events[i].Kind {
		case KindToolExec:
			toolExec = &events[i]
		case KindApproval:
			approval = &events[i]
		case KindPolicy:
			policy = &events[i]
		case KindMCP:
			mcp = &events[i]
		case KindStorage:
			storage = &events[i]
		}
	}
	if toolExec == nil {
		t.Fatal("missing tool_exec span")
	}
	if toolExec.TSUS != execStart.UnixMicro() {
		t.Errorf("tool_exec ts_us = %d, want exec start %d", toolExec.TSUS, execStart.UnixMicro())
	}
	if toolExec.DurUS != 30000 || toolExec.PreUS != 5000 {
		t.Errorf("tool_exec dur/pre = %d/%d, want 30000/5000", toolExec.DurUS, toolExec.PreUS)
	}
	if approval == nil || approval.TSUS != execStart.Add(-5*time.Millisecond).UnixMicro() {
		t.Errorf("approval span start = %+v, want %d", approval, execStart.Add(-5*time.Millisecond).UnixMicro())
	}
	if policy == nil || policy.TSUS != execStart.Add(-time.Millisecond).UnixMicro() {
		t.Errorf("policy span start = %+v, want %d", policy, execStart.Add(-time.Millisecond).UnixMicro())
	}
	// The approval / policy windows fall inside the tool's pre window, never
	// inside the tool_exec interval.
	if approval != nil && approval.TSUS+approval.DurUS > toolExec.TSUS {
		t.Errorf("approval ends inside tool_exec: %d > %d", approval.TSUS+approval.DurUS, toolExec.TSUS)
	}
	if mcp == nil || mcp.TSUS != clock.now().Add(-7*time.Millisecond).UnixMicro() {
		t.Errorf("mcp span start = %+v", mcp)
	}
	if storage == nil || storage.TSUS != clock.now().Add(-3*time.Millisecond).UnixMicro() {
		t.Errorf("storage span start = %+v", storage)
	}
}

// TestTurnEndClosesOpenSpansAsCancelled covers the interrupt path: the active
// LLM span, pending tools and an in-flight tool_exec are closed as cancelled,
// written to the JSONL file, and end at or before the turn end.
func TestTurnEndClosesOpenSpansAsCancelled(t *testing.T) {
	rec, clock, path := newClockedRecorder(t)
	turn := rec.NewTurn("sess-cancel", "model-x", 1, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	clock.add(10 * time.Millisecond)
	turn.NoteToolCall("call-1", "Bash", clock.now())
	clock.add(5 * time.Millisecond)
	turn.ToolExecStart("call-1", "Bash")
	// The turn is interrupted while Bash is still running.
	clock.add(20 * time.Millisecond)
	sum := turn.End("cancelled", 0)
	if sum == nil || sum.Status != "cancelled" {
		t.Fatalf("summary = %+v", sum)
	}
	turnEndUS := turn.start.UnixMicro() + sum.WallUS

	// Late callbacks after End must not emit or overwrite anything.
	turn.ToolExecEnd("call-1", "Bash", 99*time.Millisecond, 0, false, clock.now())
	turn.NoteToolResult("call-1", "Bash", false, clock.now())
	turn.AddApproval("Bash", time.Second, "allowed")
	turn.AddPolicy("p", time.Second, "allow")
	turn.AddMCP("m", time.Second, true)
	turn.AddStorage("s", time.Second, 0, false)

	events, err := ReadEvents(path)
	if err != nil {
		t.Fatal(err)
	}
	cancelled := 0
	for _, ev := range events {
		if ev.Kind == KindToolExec && ev.Status == "ok" && ev.DurUS == 99000 {
			t.Fatalf("late ToolExecEnd overwrote the cancelled span: %+v", ev)
		}
		if ev.Status == "cancelled" {
			cancelled++
			if ev.TSUS+ev.DurUS > turnEndUS {
				t.Errorf("cancelled %s ends after turn end", ev.Kind)
			}
		}
	}
	// The active llm span, the pending tool and the in-flight tool_exec are all
	// closed as cancelled.
	if cancelled != 3 {
		t.Fatalf("cancelled spans = %d, want 3 (llm + tool + tool_exec)", cancelled)
	}
	if n := countKind(events, KindApproval) + countKind(events, KindPolicy) + countKind(events, KindMCP) + countKind(events, KindStorage); n != 0 {
		t.Fatalf("late callbacks emitted %d spans after End", n)
	}
}

func countKind(events []Event, kind string) int {
	n := 0
	for _, ev := range events {
		if ev.Kind == kind {
			n++
		}
	}
	return n
}

// TestOpenSpansSnapshot tracks the phase=start projection used by
// trace_subscribed to restore running rows after a reconnect.
func TestOpenSpansSnapshot(t *testing.T) {
	rec, clock, _ := newClockedRecorder(t)
	turn := rec.NewTurn("sess-snap", "model-x", 1, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
	spans := turn.OpenSpans()
	if len(spans) != 1 || spans[0].Kind != KindLLM || spans[0].Status != "running" {
		t.Fatalf("open spans after NewTurn = %+v", spans)
	}
	clock.add(10 * time.Millisecond)
	turn.NoteToolCall("call-1", "Read", clock.now())
	turn.ToolExecStart("call-1", "Read")
	spans = turn.OpenSpans()
	if len(spans) != 2 {
		t.Fatalf("open spans with a running tool = %+v, want tool + tool_exec", spans)
	}
	clock.add(10 * time.Millisecond)
	turn.ToolExecEnd("call-1", "Read", 10*time.Millisecond, 0, false, clock.now())
	turn.NoteToolResult("call-1", "Read", false, clock.now())
	// The next model request opens as soon as the last pending tool returned.
	spans = turn.OpenSpans()
	if len(spans) != 1 || spans[0].Kind != KindLLM {
		t.Fatalf("open spans after the tool returned = %+v, want the waiting llm", spans)
	}
	turn.End("ok", 0)
	if spans := turn.OpenSpans(); len(spans) != 0 {
		t.Fatalf("open spans after End = %+v, want none", spans)
	}
}

// legacyV1Fixture is a typical pre-schema trace: no schema field, tool_exec
// stamped at execStart-pre, approval/policy/mcp/storage stamped at their end.
const legacyV1Fixture = `{"ts_us":1766660000000000,"kind":"llm","name":"llm","session":"sess-legacy","turn":1,"dur_us":3800000,"first_us":620000,"status":"ok","attrs":{"iteration":1}}
{"ts_us":1766660003900000,"kind":"tool","name":"Read","session":"sess-legacy","turn":1,"call_id":"call_1","dur_us":42000,"status":"ok"}
{"ts_us":1766660003910000,"kind":"tool_exec","name":"Read","session":"sess-legacy","turn":1,"call_id":"call_1","dur_us":38000,"pre_us":4000,"status":"ok"}
{"ts_us":1766660003960000,"kind":"approval","name":"Read","session":"sess-legacy","turn":1,"dur_us":5000,"status":"allowed"}
{"ts_us":1766660003960000,"kind":"policy","name":"read_only","session":"sess-legacy","turn":1,"dur_us":2000,"status":"allow"}
{"ts_us":1766660005000000,"kind":"mcp","name":"mcp_call","session":"sess-legacy","turn":1,"dur_us":7000,"status":"ok"}
{"ts_us":1766660006000000,"kind":"storage","name":"session_add_message","session":"sess-legacy","turn":1,"dur_us":3000,"status":"ok"}
{"ts_us":1766660000000000,"kind":"turn","name":"turn","session":"sess-legacy","turn":1,"dur_us":6100000,"status":"ok","summary":{"turn":1,"session":"sess-legacy","model":"m","wall_us":6100000,"status":"ok","iterations":1,"llm_us":3800000,"tool_calls":1,"tool_exec_us":38000}}
`

// TestLegacyV1Normalization verifies the v1 → v2 in-memory normalization and
// the legacy flag, without touching the file.
func TestLegacyV1Normalization(t *testing.T) {
	path := filepath.Join(t.TempDir(), "toolchain.jsonl")
	if err := os.WriteFile(path, []byte(legacyV1Fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	ResetTraceCache()
	got, err := LoadSessionTraces(path, "sess-legacy", 10)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Available || len(got.Turns) != 1 {
		t.Fatalf("trace = %+v", got)
	}
	tt := got.Turns[0]
	if !tt.Legacy {
		t.Error("legacy flag not set")
	}
	if !tt.Complete || tt.Status != "ok" || tt.Summary == nil {
		t.Errorf("turn metadata = %+v", tt)
	}
	byKind := map[string]Event{}
	for _, sp := range tt.Spans {
		byKind[sp.Kind] = sp
	}
	if sp := byKind[KindToolExec]; sp.TSUS != 1766660003910000+4000 {
		t.Errorf("legacy tool_exec ts_us = %d, want exec start (base + pre)", sp.TSUS)
	}
	if sp := byKind[KindApproval]; sp.TSUS != 1766660003960000-5000 {
		t.Errorf("legacy approval ts_us = %d, want end - dur", sp.TSUS)
	}
	if sp := byKind[KindPolicy]; sp.TSUS != 1766660003960000-2000 {
		t.Errorf("legacy policy ts_us = %d, want end - dur", sp.TSUS)
	}
	if sp := byKind[KindMCP]; sp.TSUS != 1766660005000000-7000 {
		t.Errorf("legacy mcp ts_us = %d, want end - dur", sp.TSUS)
	}
	if sp := byKind[KindStorage]; sp.TSUS != 1766660006000000-3000 {
		t.Errorf("legacy storage ts_us = %d, want end - dur", sp.TSUS)
	}
	// The original file must be untouched.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != legacyV1Fixture {
		t.Error("legacy normalization rewrote the trace file")
	}
}

// TestQueryReverseScanBoundary checks the reverse-scan stop rule: the oldest
// selected turn keeps the spans written before its summary, and the trailing
// incomplete turn is always returned.
func TestQueryReverseScanBoundary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "toolchain.jsonl")
	var b strings.Builder
	// Three complete turns plus a trailing incomplete one, interleaved with
	// another session's events (which must not move the boundary).
	for turn := 1; turn <= 3; turn++ {
		base := int64(turn) * 1000000
		writeLine(t, &b, Event{Schema: SchemaVersion, TSUS: base + 10, Kind: KindLLM, Name: "llm", Session: "sess-a", Turn: int64(turn), TurnID: turnIDFor(turn), DurUS: 100, Status: "ok"})
		writeLine(t, &b, Event{Schema: SchemaVersion, TSUS: base + 200, Kind: KindTool, Name: "Read", Session: "other", Turn: int64(turn), TurnID: "ffffffffffffffffffffffffffffffff", DurUS: 10, Status: "ok"})
		writeLine(t, &b, Event{Schema: SchemaVersion, TSUS: base, Kind: KindTurn, Name: "turn", Session: "sess-a", Turn: int64(turn), TurnID: turnIDFor(turn), DurUS: 300, Status: "ok", Summary: &TurnSummary{Turn: int64(turn), Session: "sess-a", WallUS: 300, Status: "ok"}})
	}
	writeLine(t, &b, Event{Schema: SchemaVersion, TSUS: 9000000, Kind: KindLLM, Name: "llm", Session: "sess-a", Turn: 4, TurnID: "cccccccccccccccccccccccccccccccc", DurUS: 50, Status: "ok"})
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	ResetTraceCache()
	got, err := LoadSessionTraces(path, "sess-a", 2)
	if err != nil {
		t.Fatal(err)
	}
	// limit=2 → the two newest complete turns (3 and 2) plus the trailing
	// incomplete turn 4.
	if len(got.Turns) != 3 {
		t.Fatalf("turns = %d, want 3 (2 complete + 1 incomplete): %+v", len(got.Turns), got.Turns)
	}
	if got.Turns[0].TurnID != "cccccccccccccccccccccccccccccccc" || got.Turns[0].Complete {
		t.Errorf("newest turn = %+v, want the trailing incomplete one", got.Turns[0])
	}
	if got.Turns[0].Status != "unknown" {
		t.Errorf("incomplete turn status = %q, want unknown", got.Turns[0].Status)
	}
	if got.Turns[1].Turn != 3 || got.Turns[2].Turn != 2 {
		t.Fatalf("complete turns = %d, %d, want 3, 2", got.Turns[1].Turn, got.Turns[2].Turn)
	}
	// The oldest selected turn (2) must still carry the llm span written before
	// its summary (the (limit+1)-th summary is what stops the scan).
	if len(got.Turns[2].Spans) != 1 || got.Turns[2].Spans[0].Kind != KindLLM {
		t.Errorf("oldest selected turn spans = %+v, want its early llm span", got.Turns[2].Spans)
	}
	for _, tt := range got.Turns {
		for _, sp := range tt.Spans {
			if sp.Session != "sess-a" {
				t.Errorf("foreign session span leaked into the trace: %+v", sp)
			}
		}
	}
}

func turnIDFor(n int) string {
	return strings.Repeat(string(rune('0'+n)), 32)
}

func writeLine(t *testing.T, b *strings.Builder, ev Event) {
	t.Helper()
	raw, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	b.Write(raw)
	b.WriteByte('\n')
}

// TestQueryTruncatesWholeToolGroups checks the span cap: tool and tool_exec are
// dropped together, storage/policy go first, and the newest groups survive.
func TestQueryTruncatesWholeToolGroups(t *testing.T) {
	prev := maxTurnSpans
	maxTurnSpans = 8
	t.Cleanup(func() { maxTurnSpans = prev })
	path := filepath.Join(t.TempDir(), "toolchain.jsonl")
	var b strings.Builder
	base := int64(1000)
	for i := 0; i < 5; i++ {
		call := "call_" + string(rune('a'+i))
		writeLine(t, &b, Event{Schema: SchemaVersion, TSUS: base + int64(i)*100, Kind: KindTool, Name: "Read", Session: "s", TurnID: "dddddddddddddddddddddddddddddddd", CallID: call, DurUS: 50, Status: "ok"})
		writeLine(t, &b, Event{Schema: SchemaVersion, TSUS: base + int64(i)*100 + 10, Kind: KindToolExec, Name: "Read", Session: "s", TurnID: "dddddddddddddddddddddddddddddddd", CallID: call, DurUS: 40, PreUS: 10, Status: "ok"})
		writeLine(t, &b, Event{Schema: SchemaVersion, TSUS: base + int64(i)*100 + 60, Kind: KindStorage, Name: "op", Session: "s", TurnID: "dddddddddddddddddddddddddddddddd", DurUS: 5, Status: "ok"})
	}
	writeLine(t, &b, Event{Schema: SchemaVersion, TSUS: base, Kind: KindTurn, Name: "turn", Session: "s", TurnID: "dddddddddddddddddddddddddddddddd", DurUS: 900, Status: "ok", Summary: &TurnSummary{Turn: 1, Session: "s", WallUS: 900, Status: "ok"}})
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	ResetTraceCache()
	got, err := LoadSessionTraces(path, "s", 10)
	if err != nil {
		t.Fatal(err)
	}
	tt := got.Turns[0]
	if !tt.Truncated || tt.DroppedSpans == 0 {
		t.Fatalf("turn not truncated: %+v", tt)
	}
	tools, execs := 0, 0
	for _, sp := range tt.Spans {
		if sp.Kind == KindTool {
			tools++
		}
		if sp.Kind == KindToolExec {
			execs++
		}
	}
	if tools != execs {
		t.Errorf("tool/tool_exec pairs broken: %d tools, %d execs", tools, execs)
	}
	// Every kept tool_exec must still have its tool span.
	kept := map[string]bool{}
	for _, sp := range tt.Spans {
		if sp.Kind == KindTool {
			kept[sp.CallID] = true
		}
	}
	for _, sp := range tt.Spans {
		if sp.Kind == KindToolExec && !kept[sp.CallID] {
			t.Errorf("tool_exec %s kept without its tool span", sp.CallID)
		}
	}
}

// TestQueryCacheInvalidatesOnFileChange checks the LRU cache key includes the
// file state, so appending a turn invalidates the cached answer.
func TestQueryCacheInvalidatesOnFileChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "toolchain.jsonl")
	var b strings.Builder
	writeLine(t, &b, Event{Schema: SchemaVersion, TSUS: 1, Kind: KindTurn, Name: "turn", Session: "s", TurnID: turnIDFor(1), DurUS: 10, Status: "ok", Summary: &TurnSummary{Turn: 1, Session: "s", WallUS: 10, Status: "ok"}})
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	ResetTraceCache()
	first, err := LoadSessionTraces(path, "s", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Turns) != 1 {
		t.Fatalf("first turns = %d", len(first.Turns))
	}
	writeLine(t, &b, Event{Schema: SchemaVersion, TSUS: 100, Kind: KindTurn, Name: "turn", Session: "s", TurnID: turnIDFor(2), DurUS: 10, Status: "ok", Summary: &TurnSummary{Turn: 2, Session: "s", WallUS: 10, Status: "ok"}})
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	second, err := LoadSessionTraces(path, "s", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Turns) != 2 {
		t.Fatalf("turns after append = %d, want 2 (cache not invalidated)", len(second.Turns))
	}
}

// TestQueryMissingFileAndSession covers the availability contract: a missing
// file is not an error, it is available=false with no turns.
func TestQueryMissingFileAndSession(t *testing.T) {
	ResetTraceCache()
	got, err := LoadSessionTraces(filepath.Join(t.TempDir(), "nope.jsonl"), "s", 10)
	if err != nil {
		t.Fatalf("missing file must not error: %v", err)
	}
	if got.Available || len(got.Turns) != 0 {
		t.Fatalf("missing file trace = %+v", got)
	}
}
