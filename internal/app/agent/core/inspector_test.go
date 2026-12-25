package core

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xichan96/majortom/internal/app/agent/adapters/store"
	"github.com/xichan96/majortom/internal/app/agent/telemetry"
	"github.com/xichan96/majortom/internal/config"
)

// TestTurnIDIsGeneratedAndStamped checks that core owns the turn identity:
// a 32-hex turn_id per turn, stamped on the persisted messages and on the
// telemetry spans, and different for every turn.
func TestTurnIDIsGeneratedAndStamped(t *testing.T) {
	llm := newMockLLM(t, "hello")
	rt := newTestRuntime(t, llm.URL+"/v1")
	sid := rt.ActiveSessionID()

	if err := rt.Agent.RunTurn(context.Background(), "first"); err != nil {
		t.Fatal(err)
	}
	first := rt.LastTurnID()
	if len(first) != 32 || strings.Trim(first, "0123456789abcdef") != "" {
		t.Fatalf("turn_id = %q, want 32 hex chars", first)
	}
	if got := rt.CurrentTurnID(); got != "" {
		t.Errorf("active turn id after the turn = %q, want empty", got)
	}
	if err := rt.Agent.RunTurn(context.Background(), "second"); err != nil {
		t.Fatal(err)
	}
	if second := rt.LastTurnID(); second == first || len(second) != 32 {
		t.Fatalf("second turn_id = %q, want a fresh 32-hex id", second)
	}

	data, err := store.LoadSession(rt.Store.Dir, sid)
	if err != nil {
		t.Fatal(err)
	}
	stamped := 0
	for _, m := range data.Messages {
		if m.TurnID != "" {
			stamped++
			if len(m.TurnID) != 32 {
				t.Errorf("message turn_id = %q, want 32 hex", m.TurnID)
			}
		}
	}
	if stamped == 0 {
		t.Fatal("no persisted message carries a turn_id")
	}

	events, err := telemetry.ReadEvents(rt.TelemetryPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		if ev.TurnID == "" {
			t.Errorf("span %s has no turn_id", ev.Kind)
		}
		if ev.Schema != telemetry.SchemaVersion {
			t.Errorf("span %s schema = %d", ev.Kind, ev.Schema)
		}
	}
}

// TestTurnIDWithoutTelemetry verifies the turn identity is decoupled from the
// telemetry switch: with capture off, turn_id is still generated, messages are
// still stamped and the trace hub still broadcasts turn_started.
func TestTurnIDWithoutTelemetry(t *testing.T) {
	llm := newMockLLM(t, "hello")
	dir := t.TempDir()
	cfg := config.Config{
		Provider: "openai", BaseURL: llm.URL + "/v1", Model: "m", APIKey: "x",
		ApprovalMode: "manual", MaxSteps: 5, MemoryWindow: 50, DataDir: dir, CompressThreshold: 100000,
		Telemetry: "off",
	}
	rt, err := NewRuntime(Options{Config: cfg, ConfigPath: filepath.Join(dir, "config.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)
	if rt.CaptureEnabled() {
		t.Fatal("capture enabled with telemetry=off")
	}
	sub := rt.TraceHub().Subscribe(rt.ActiveSessionID())
	t.Cleanup(func() { rt.TraceHub().Unsubscribe(sub) })

	if err := rt.Agent.RunTurn(context.Background(), "hello"); err != nil {
		t.Fatal(err)
	}
	turnID := rt.LastTurnID()
	if len(turnID) != 32 {
		t.Fatalf("turn_id = %q, want 32 hex even with telemetry off", turnID)
	}
	data, err := store.LoadSession(rt.Store.Dir, rt.ActiveSessionID())
	if err != nil {
		t.Fatal(err)
	}
	stamped := false
	for _, m := range data.Messages {
		if m.TurnID == turnID {
			stamped = true
		}
	}
	if !stamped {
		t.Fatalf("messages not stamped with turn_id %s", turnID)
	}
	// turn_started still travels through the trace outbox.
	deadline := time.After(2 * time.Second)
	for {
		select {
		case msg := <-sub.Outbox():
			if msg.Type == "turn_started" && msg.TurnID == turnID {
				return
			}
		case <-deadline:
			t.Fatal("turn_started was not broadcast with telemetry off")
		}
	}
}

// TestTurnGateSerializesSameSession verifies that a second entry point waits
// for the gate instead of starting a second turn in the same session.
func TestTurnGateSerializesSameSession(t *testing.T) {
	gate := gateFor("sess-gate")
	gate.mu.Lock()
	acquired := make(chan struct{})
	go func() {
		g := gateFor("sess-gate")
		g.mu.Lock()
		close(acquired)
		g.mu.Unlock()
	}()
	select {
	case <-acquired:
		t.Fatal("second turn acquired the gate while the first held it")
	case <-time.After(50 * time.Millisecond):
	}
	gate.mu.Unlock()
	select {
	case <-acquired:
	case <-time.After(2 * time.Second):
		t.Fatal("second turn never acquired the gate after release")
	}
}

// TestTraceHubBroadcastsToAllSubscribers checks the connection-level
// subscription model: every subscriber of a session receives every turn of
// that session, and a subscriber of another session receives nothing.
func TestTraceHubBroadcastsToAllSubscribers(t *testing.T) {
	hub := NewTraceHub()
	a := hub.Subscribe("sess-a")
	b := hub.Subscribe("sess-a")
	other := hub.Subscribe("sess-b")
	t.Cleanup(func() {
		hub.Unsubscribe(a)
		hub.Unsubscribe(b)
		hub.Unsubscribe(other)
	})
	if a.Epoch() == b.Epoch() {
		t.Fatal("two subscriptions share an epoch")
	}
	hub.TurnStarted("sess-a", "turn-1", 1, 1000)
	hub.Dispatch("sess-a", "start", telemetry.Event{Schema: 2, Kind: telemetry.KindLLM, Name: "llm", Session: "sess-a", TurnID: "turn-1"})
	for _, sub := range []*TraceSubscriber{a, b} {
		for i := 0; i < 2; i++ {
			select {
			case msg := <-sub.Outbox():
				if msg.Epoch != sub.Epoch() {
					t.Errorf("message epoch = %q, want %q", msg.Epoch, sub.Epoch())
				}
				if msg.Seq != int64(i+1) {
					t.Errorf("seq = %d, want %d", msg.Seq, i+1)
				}
			case <-time.After(time.Second):
				t.Fatalf("subscriber %s did not receive message %d", sub.Epoch(), i)
			}
		}
	}
	select {
	case msg := <-other.Outbox():
		t.Fatalf("other session received %+v", msg)
	default:
	}
}

// TestTraceHubSeqGapOnDropAndSummaryEviction covers the ordered outbox: a full
// queue drops ordinary messages (leaving a seq gap) and a turn summary evicts
// the oldest ordinary message so it still lands at the tail in order.
func TestTraceHubSeqGapOnDropAndSummaryEviction(t *testing.T) {
	hub := NewTraceHub()
	sub := hub.Subscribe("sess-q")
	t.Cleanup(func() { hub.Unsubscribe(sub) })
	hub.TurnStarted("sess-q", "turn-1", 1, 1)

	// Fill the outbox with ordinary spans.
	for i := 0; i < traceOutboxSize; i++ {
		hub.Dispatch("sess-q", "end", telemetry.Event{Schema: 2, Kind: telemetry.KindTool, Name: "Read", Session: "sess-q", CallID: "c", TurnID: "turn-1"})
	}
	// One more ordinary span is dropped: its seq is consumed as a gap.
	hub.Dispatch("sess-q", "end", telemetry.Event{Schema: 2, Kind: telemetry.KindTool, Name: "Read", Session: "sess-q", CallID: "dropped", TurnID: "turn-1"})
	// The turn summary evicts the oldest queued ordinary message and lands last.
	hub.Dispatch("sess-q", "end", telemetry.Event{Schema: 2, Kind: telemetry.KindTurn, Name: "turn", Session: "sess-q", TurnID: "turn-1", Summary: &telemetry.TurnSummary{Turn: 1}})

	var seqs []int64
	var last *traceMessage
	for {
		select {
		case msg := <-sub.Outbox():
			seqs = append(seqs, msg.Seq)
			m := msg
			last = &m
			continue
		default:
		}
		break
	}
	if last == nil || last.Span == nil || last.Span.Kind != telemetry.KindTurn {
		t.Fatalf("last message = %+v, want the turn summary at the tail", last)
	}
	// Sending order is strictly increasing: no reordering, only gaps.
	for i := 1; i < len(seqs); i++ {
		if seqs[i] <= seqs[i-1] {
			t.Fatalf("seq out of order at %d: %v", i, seqs)
		}
	}
	if len(seqs) != traceOutboxSize {
		t.Fatalf("queued messages = %d, want %d after eviction", len(seqs), traceOutboxSize)
	}
	// The dropped ordinary message left a gap: the summary's seq is greater
	// than the number of queued messages.
	if last.Seq <= int64(len(seqs)) {
		t.Fatalf("summary seq = %d, want a gap above %d", last.Seq, len(seqs))
	}
}

// TestTraceHubActiveTurnSnapshot checks the reconnect snapshot: the running
// turn and its open spans are returned, and cleared when the turn finishes.
func TestTraceHubActiveTurnSnapshot(t *testing.T) {
	hub := NewTraceHub()
	sub := hub.Subscribe("sess-s")
	t.Cleanup(func() { hub.Unsubscribe(sub) })
	hub.TurnStarted("sess-s", "turn-9", 3, 5000)
	hub.Dispatch("sess-s", "start", telemetry.Event{Schema: 2, Kind: telemetry.KindLLM, Name: "llm", Session: "sess-s", TurnID: "turn-9"})
	hub.Dispatch("sess-s", "start", telemetry.Event{Schema: 2, Kind: telemetry.KindTool, Name: "Read", CallID: "call_1", Session: "sess-s", TurnID: "turn-9"})

	active, spans := hub.ActiveTurnSnapshot("sess-s")
	if active == nil || active.TurnID != "turn-9" || active.Turn != 3 || active.Status != "running" {
		t.Fatalf("active turn = %+v", active)
	}
	if len(spans) != 2 {
		t.Fatalf("open spans = %+v, want llm + tool", spans)
	}
	hub.Dispatch("sess-s", "end", telemetry.Event{Schema: 2, Kind: telemetry.KindTool, Name: "Read", CallID: "call_1", Session: "sess-s", TurnID: "turn-9"})
	if _, spans := hub.ActiveTurnSnapshot("sess-s"); len(spans) != 1 {
		t.Fatalf("open spans after the tool ended = %+v, want the llm only", spans)
	}
	hub.TurnFinished("sess-s", "turn-9")
	if active, spans := hub.ActiveTurnSnapshot("sess-s"); active != nil || len(spans) != 0 {
		t.Fatalf("snapshot after the turn ended = %+v / %+v", active, spans)
	}
}

// TestTraceHubUnsubscribeIsSafeConcurrently checks the teardown contract: a
// subscriber can be unsubscribed while dispatches are in flight, without
// sending on a closed channel (the outbox is never closed).
func TestTraceHubUnsubscribeIsSafeConcurrently(t *testing.T) {
	hub := NewTraceHub()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		sub := hub.Subscribe("sess-r")
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				hub.Dispatch("sess-r", "end", telemetry.Event{Schema: 2, Kind: telemetry.KindTool, Name: "Read", Session: "sess-r", TurnID: "turn-r"})
			}
		}()
		go func(s *TraceSubscriber) {
			defer wg.Done()
			for msg := range s.Outbox() {
				_ = msg
				break
			}
			hub.Unsubscribe(s)
		}(sub)
	}
	wg.Wait()
}

// TestTraceHubNeverPushesStorage checks that storage spans stay off the live
// channel (they are only folded into the turn summary).
func TestTraceHubNeverPushesStorage(t *testing.T) {
	hub := NewTraceHub()
	sub := hub.Subscribe("sess-st")
	t.Cleanup(func() { hub.Unsubscribe(sub) })
	hub.TurnStarted("sess-st", "turn-1", 1, 1)
	<-sub.Outbox() // turn_started
	hub.Dispatch("sess-st", "end", telemetry.Event{Schema: 2, Kind: telemetry.KindStorage, Name: "op", Session: "sess-st", TurnID: "turn-1"})
	select {
	case msg := <-sub.Outbox():
		t.Fatalf("storage span pushed: %+v", msg)
	default:
	}
}

// TestRunTurnStreamsTraceAndTurnStarted drives a real turn against a scripted
// model and checks the live trace channel: turn_started first, then start/end
// spans for the llm and the tool, then the turn summary.
func TestRunTurnStreamsTraceAndTurnStarted(t *testing.T) {
	llm, calls := newScriptedLLM(t, func(call int) string {
		if call == 1 {
			return toolCallSSE("get_time", `{}`)
		}
		return contentSSE("done")
	})
	rt := newTestRuntime(t, llm.URL+"/v1")
	sub := rt.TraceHub().Subscribe(rt.ActiveSessionID())
	t.Cleanup(func() { rt.TraceHub().Unsubscribe(sub) })

	// Drain while the turn runs: the outbox is bounded and drops when full.
	var mu sync.Mutex
	var kinds []string
	var turnID string
	collected := make(chan struct{})
	go func() {
		defer close(collected)
		for {
			select {
			case msg := <-sub.Outbox():
				mu.Lock()
				if msg.Type == "turn_started" {
					turnID = msg.TurnID
					kinds = append(kinds, "turn_started")
				} else if msg.Span != nil {
					kinds = append(kinds, msg.Phase+":"+msg.Span.Kind)
					if msg.Span.Kind == telemetry.KindTurn {
						mu.Unlock()
						return
					}
				}
				mu.Unlock()
			case <-time.After(5 * time.Second):
				return
			}
		}
	}()

	if err := rt.Agent.RunTurn(context.Background(), "what time is it"); err != nil {
		t.Fatal(err)
	}
	<-collected
	if *calls != 2 {
		t.Fatalf("model calls = %d", *calls)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(turnID) != 32 {
		t.Fatalf("turn_started turn_id = %q", turnID)
	}
	if kinds[0] != "turn_started" {
		t.Fatalf("first trace message = %q, want turn_started", kinds[0])
	}
	joined := strings.Join(kinds, ",")
	for _, want := range []string{"start:llm", "end:llm", "start:tool", "end:tool", "start:tool_exec", "end:tool_exec", "end:turn"} {
		if !strings.Contains(joined, want) {
			t.Errorf("trace stream missing %q: %s", want, joined)
		}
	}
}

// TestApprovalRequestCarriesTurnID documents the WS contract at the core level:
// the runtime exposes the active turn id while a turn runs, which is what the
// handler stamps on approval_request / question_request / done.
func TestApprovalRequestCarriesTurnID(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	var once sync.Once
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(started) })
		<-release
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "ok"}}}})
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: " + string(b) + "\n\ndata: [DONE]\n\n"))
	}))
	t.Cleanup(llm.Close)
	rt := newTestRuntime(t, llm.URL+"/v1")

	done := make(chan error, 1)
	go func() { done <- rt.Agent.RunTurn(context.Background(), "hi") }()
	<-started
	active := rt.CurrentTurnID()
	if len(active) != 32 {
		t.Fatalf("active turn id while running = %q", active)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if rt.LastTurnID() != active {
		t.Errorf("last turn id = %q, want the running one %q", rt.LastTurnID(), active)
	}
}
