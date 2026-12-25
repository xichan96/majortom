package telemetry

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTurnSummaryAndAggregate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "traces", "toolchain.jsonl")
	rec, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	turn := rec.NewTurn("sess-1", "model-x", 10, "8f4c2a1b9d3e4f60a1b2c3d4e5f60718")
	if turn == nil {
		t.Fatal("nil turn")
	}
	// First LLM call streams a token then calls one tool.
	turn.NoteAssistantChunk(turn.start.Add(20 * time.Millisecond))
	turn.NoteToolCall("call-1", "Read", turn.start.Add(80*time.Millisecond))
	turn.ToolExecStart("c", "Read")
	turn.ToolExecEnd("call-1", "Read", 30*time.Millisecond, 5*time.Millisecond, false, turn.start.Add(115*time.Millisecond))
	turn.NoteToolResult("call-1", "Read", false, turn.start.Add(120*time.Millisecond))
	// next LLM call starts automatically after the only pending tool returns
	turn.NoteAssistantChunk(turn.start.Add(150 * time.Millisecond))
	turn.NoteLLMEvent(turn.start.Add(150 * time.Millisecond))
	turn.AddApproval("Bash", 7*time.Millisecond, "allowed")
	turn.AddPolicy("command_check", 2*time.Millisecond, "allow")
	turn.AddStorage("session_add_message", 300*time.Microsecond, 0, false)
	turn.AddStorage("session_get_messages", 2*time.Millisecond, 2, false)
	turn.AddEventHandler(time.Millisecond)
	turn.AddUIEmit(500 * time.Microsecond)
	turn.AddSessionLog(time.Millisecond)
	turn.AddAudit(time.Millisecond)
	turn.AddHook(time.Millisecond)
	turn.SetUsage(100, 20, 30)
	sum := turn.End("ok", 4)
	if sum == nil {
		t.Fatal("nil summary")
	}
	if sum.Iterations != 2 {
		t.Errorf("iterations = %d, want 2", sum.Iterations)
	}
	if sum.ToolCalls != 1 || sum.ToolErrors != 0 {
		t.Errorf("tool calls = %d errors = %d", sum.ToolCalls, sum.ToolErrors)
	}
	st := sum.Tools["Read"]
	if st.Calls != 1 || st.ExecUS != 30000 || st.PreExecUS != 5000 {
		t.Errorf("Read stats = %+v", st)
	}
	if sum.LLMFirstUS == 0 || sum.LLMUS == 0 {
		t.Errorf("llm timing missing: %+v", sum)
	}
	if sum.ApprovalCount != 1 || sum.ApprovalUS != 7000 {
		t.Errorf("approval = %d/%d", sum.ApprovalCount, sum.ApprovalUS)
	}
	if sum.StorageOps != 2 || sum.StorageMaxUS != 2000 {
		t.Errorf("storage = %d/%d", sum.StorageOps, sum.StorageMaxUS)
	}
	rec.Close()

	events, err := ReadEvents(path)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	for _, ev := range events {
		kinds[ev.Kind]++
	}
	for _, want := range []string{KindTurn, KindLLM, KindTool, KindToolExec, KindApproval, KindPolicy, KindStorage} {
		if kinds[want] == 0 {
			t.Errorf("missing event kind %s (kinds=%v)", want, kinds)
		}
	}
	rep := Aggregate(events, "sess-1", 1)
	if rep.Turns != 1 || rep.ToolCalls != 1 || rep.ApprovalCount != 1 {
		t.Fatalf("aggregate unexpected: %+v", rep)
	}
	if len(rep.Tools) != 1 || rep.Tools[0].Name != "Read" {
		t.Fatalf("tool report unexpected: %+v", rep.Tools)
	}
	text := rep.Format()
	if !strings.Contains(text, "Tool-chain profile") || !strings.Contains(text, "Read") {
		t.Fatalf("unexpected report text:\n%s", text)
	}
	if summary := FormatSummary(sum); !strings.Contains(summary, "Turn #") {
		t.Fatalf("unexpected summary: %s", summary)
	}
}

func TestRecorderNilSafe(t *testing.T) {
	var rec *Recorder
	rec.Emit(Event{Kind: KindLLM})
	rec.Flush()
	rec.Close()
	if rec.Current() != nil || rec.LastSummary() != nil || rec.Path() != "" {
		t.Fatal("nil recorder accessors should be zero")
	}
	var turn *Turn
	turn.BeginLLM(time.Now())
	turn.NoteToolCall("c", "x", time.Now())
	turn.NoteToolResult("c", "x", false, time.Now())
	turn.ToolExecStart("c", "Read")
	turn.ToolExecEnd("c", "x", time.Millisecond, 0, false, time.Now())
	turn.AddApproval("x", time.Millisecond, "allowed")
	turn.AddPolicy("x", time.Millisecond, "allow")
	turn.AddStorage("op", time.Millisecond, 0, false)
	turn.AddEventHandler(time.Millisecond)
	turn.AddUIEmit(time.Millisecond)
	turn.AddSessionLog(time.Millisecond)
	turn.AddAudit(time.Millisecond)
	turn.AddHook(time.Millisecond)
	turn.AddMCP("call", time.Millisecond, true)
	turn.AddCompaction()
	turn.SetUsage(1, 2, 3)
	turn.End("ok", 0)
}

func BenchmarkTurnRecord(b *testing.B) {
	rec, err := Open(filepath.Join(b.TempDir(), "toolchain.jsonl"))
	if err != nil {
		b.Fatal(err)
	}
	defer rec.Close()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		turn := rec.NewTurn("s", "m", 10, "")
		turn.NoteAssistantChunk(time.Now())
		turn.NoteToolCall("c", "Read", time.Now())
		turn.ToolExecStart("c", "Read")
		turn.ToolExecEnd("c", "Read", time.Microsecond, 0, false, time.Now())
		turn.NoteToolResult("c", "Read", false, time.Now())
		turn.End("ok", 0)
	}
}

func TestTTFTFirstEventToolCallAndThinking(t *testing.T) {
	path := filepath.Join(t.TempDir(), "traces", "toolchain.jsonl")
	rec, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	turn := rec.NewTurn("sess-ttft", "model-x", 1, "")
	// First LLM call: first frame is a tool_use block (no assistant text).
	turn.NoteLLMEvent(turn.start.Add(5 * time.Millisecond))
	turn.NoteToolCall("call-1", "Read", turn.start.Add(80*time.Millisecond))
	turn.NoteToolResult("call-1", "Read", false, turn.start.Add(90*time.Millisecond))
	// Second LLM call: first frame is thinking; end with plain text.
	turn.NoteLLMEvent(turn.start.Add(100 * time.Millisecond))
	turn.EndLLM(turn.start.Add(150*time.Millisecond), "ok")
	sum := turn.End("ok", 2)
	if sum.LLMFirstCallUS != 5000 {
		t.Fatalf("first-call TTFT = %d, want 5000", sum.LLMFirstCallUS)
	}
	if sum.LLMFirstUS != 5000 {
		t.Fatalf("min TTFT = %d, want 5000", sum.LLMFirstUS)
	}
	rec.Close()
}

func TestTTFTZeroOnlyWithoutFirstEvent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "traces", "toolchain.jsonl")
	rec, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	turn := rec.NewTurn("sess-ttft-zero", "model-x", 1, "")
	// No first-event note: NoteToolCall must still provide a non-zero TTFT
	// (fallback to the tool-call arrival time).
	turn.NoteToolCall("call-1", "Read", turn.start.Add(40*time.Millisecond))
	turn.EndLLM(turn.start.Add(50*time.Millisecond), "ok")
	sum := turn.End("ok", 0)
	if sum.LLMFirstUS == 0 || sum.LLMFirstCallUS == 0 {
		t.Fatalf("TTFT should not be zero: %+v", sum)
	}
	rec.Close()
}

func TestBatchedSerializedToolCallsDoNotCreateSpuriousLLMSpans(t *testing.T) {
	path := filepath.Join(t.TempDir(), "traces", "toolchain.jsonl")
	rec, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	turn := rec.NewTurn("sess-batch", "model-x", 1, "")
	// Round 1: model streams argument deltas for two calls, then returns both
	// tool calls in one response. The engine executes them one by one.
	turn.NoteToolInputDelta(turn.start.Add(10 * time.Millisecond))
	turn.NoteToolCall("call-1", "Bash", turn.start.Add(50*time.Millisecond))
	turn.NoteToolResult("call-1", "Bash", false, turn.start.Add(60*time.Millisecond))
	turn.NoteToolCall("call-2", "Bash", turn.start.Add(70*time.Millisecond))
	turn.NoteToolResult("call-2", "Bash", false, turn.start.Add(80*time.Millisecond))

	// Round 2: model streams a delta then another tool call. The next request
	// opens as soon as the last pending tool returned, so the wait for the model
	// belongs to the span.
	turn.NoteToolInputDelta(turn.start.Add(100 * time.Millisecond))
	turn.NoteToolCall("call-3", "Read", turn.start.Add(150*time.Millisecond))
	turn.NoteToolResult("call-3", "Read", false, turn.start.Add(160*time.Millisecond))

	// Round 3: final text answer, no more tools.
	turn.NoteAssistantChunk(turn.start.Add(200 * time.Millisecond))
	turn.EndLLM(turn.start.Add(250*time.Millisecond), "ok")
	sum := turn.End("ok", 0)
	if sum.Iterations != 4 {
		t.Fatalf("iterations = %d, want 4 model requests (round 1 + 3 tools rounds)", sum.Iterations)
	}
	if sum.LLMFirstUS != 10000 || sum.LLMFirstCallUS != 10000 {
		t.Fatalf("ttft = min %d first %d, want 10000", sum.LLMFirstUS, sum.LLMFirstCallUS)
	}
	rec.Close()

	events, err := ReadEvents(path)
	if err != nil {
		t.Fatal(err)
	}
	// "Spurious" means more spans than real model rounds: a span per tool call
	// would push the count above the number of requests the model served.
	llmCount := 0
	for _, ev := range events {
		if ev.Kind == KindLLM {
			llmCount++
		}
	}
	if llmCount != 4 {
		t.Fatalf("llm span count = %d, want 4", llmCount)
	}
}

func TestQuestionWaitIsTrackedSeparately(t *testing.T) {
	path := filepath.Join(t.TempDir(), "traces", "toolchain.jsonl")
	rec, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	turn := rec.NewTurn("sess-q", "model-x", 1, "")
	turn.AddQuestionWait(120 * time.Millisecond)
	sum := turn.End("ok", 0)
	if sum.QuestionWaitUS != 120000 {
		t.Fatalf("question wait = %dus, want 120000us", sum.QuestionWaitUS)
	}
	rec.Close()
}

func TestLLMSpanRecordsPerCallUsage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "traces", "toolchain.jsonl")
	rec, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	turn := rec.NewTurn("sess-usage", "model-x", 1, "")
	// Round 1: model output + per-call usage, then tool call ends the span.
	turn.NoteAssistantChunk(turn.start.Add(10 * time.Millisecond))
	turn.NoteLLMUsage(turn.start.Add(40*time.Millisecond), 100, 20, 50)
	turn.NoteToolCall("call-1", "Read", turn.start.Add(50*time.Millisecond))
	turn.NoteToolResult("call-1", "Read", false, turn.start.Add(60*time.Millisecond))
	// Round 2: final answer with its own usage.
	turn.NoteAssistantChunk(turn.start.Add(80 * time.Millisecond))
	turn.NoteLLMUsage(turn.start.Add(90*time.Millisecond), 200, 30, 120)
	turn.End("ok", 0)
	rec.Close()

	events, err := ReadEvents(path)
	if err != nil {
		t.Fatal(err)
	}
	var llms []Event
	for _, ev := range events {
		if ev.Kind == KindLLM {
			llms = append(llms, ev)
		}
	}
	if len(llms) != 2 {
		t.Fatalf("llm spans = %d, want 2", len(llms))
	}
	if llms[0].Attrs["prompt_tokens"] != float64(100) || llms[0].Attrs["completion_tokens"] != float64(20) || llms[0].Attrs["cached_tokens"] != float64(50) {
		t.Fatalf("round 1 attrs = %+v", llms[0].Attrs)
	}
	if llms[1].Attrs["prompt_tokens"] != float64(200) || llms[1].Attrs["completion_tokens"] != float64(30) || llms[1].Attrs["cached_tokens"] != float64(120) {
		t.Fatalf("round 2 attrs = %+v", llms[1].Attrs)
	}
}
