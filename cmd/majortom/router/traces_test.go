package router_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/xichan96/majortom/cmd/majortom/router"
	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/di"
)

// buildTestServer starts a router against a throwaway data dir and a fake LLM.
func buildTestServer(t *testing.T, llm http.Handler) (*httptest.Server, *agent.Runtime) {
	t.Helper()
	if llm == nil {
		llm = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "ok"}}}})
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: " + string(b) + "\n\ndata: [DONE]\n\n"))
		})
	}
	srvLLM := httptest.NewServer(llm)
	t.Cleanup(srvLLM.Close)
	dir := t.TempDir()
	cfg := agent.Config{Provider: "openai", BaseURL: srvLLM.URL + "/v1", Model: "m", APIKey: "x", ApprovalMode: "manual", MaxSteps: 5, MemoryWindow: 50, CompressThreshold: 100000, DataDir: dir}
	rt, err := di.BuildRuntime(di.Params{Config: cfg, ConfigPath: filepath.Join(dir, "ops.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)
	srv := httptest.NewServer(router.New(rt))
	t.Cleanup(srv.Close)
	return srv, rt
}

// TestServerSessionTraces covers GET /api/sessions/:id/traces: the response
// shape, the 404 for an unknown session, the limit bound and reading history
// even when capture is off.
func TestServerSessionTraces(t *testing.T) {
	srv, rt := buildTestServer(t, nil)
	id, err := agent.NewEmptySession(rt.Store)
	if err != nil {
		t.Fatal(err)
	}
	// Seed a trace file with two complete turns of this session.
	path := filepath.Join(rt.Store.Dir, "traces", "toolchain.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for turn := 1; turn <= 2; turn++ {
		writeTraceLine(t, &b, map[string]any{
			"schema": 2, "ts_us": 1000 * turn, "kind": "llm", "name": "llm",
			"session": id, "turn": turn, "turn_id": turnID(turn), "dur_us": 100, "status": "ok",
		})
		writeTraceLine(t, &b, map[string]any{
			"schema": 2, "ts_us": 1000 * turn, "kind": "turn", "name": "turn",
			"session": id, "turn": turn, "turn_id": turnID(turn), "dur_us": 200, "status": "ok",
			"summary": map[string]any{"turn": turn, "session": id, "wall_us": 200, "status": "ok"},
		})
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	get := func(url string) (int, map[string]any) {
		resp, err := http.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}

	code, out := get(srv.URL + "/api/sessions/" + id + "/traces")
	if code != http.StatusOK {
		t.Fatalf("traces status = %d, body = %v", code, out)
	}
	if out["session_id"] != id {
		t.Errorf("session_id = %v, want %s", out["session_id"], id)
	}
	if out["available"] != true || out["capture_enabled"] != true {
		t.Errorf("availability = %v/%v, want true/true", out["available"], out["capture_enabled"])
	}
	turns, _ := out["turns"].([]any)
	if len(turns) != 2 {
		t.Fatalf("turns = %d, want 2: %v", len(turns), out)
	}
	first, _ := turns[0].(map[string]any)
	if first["turn_id"] != turnID(2) {
		t.Errorf("newest turn = %v, want turn 2 first", first["turn_id"])
	}
	if first["complete"] != true || first["status"] != "ok" {
		t.Errorf("turn metadata = %v", first)
	}
	spans, _ := first["spans"].([]any)
	if len(spans) != 1 {
		t.Errorf("spans = %d, want 1 llm span", len(spans))
	}

	// limit=1 keeps only the newest complete turn.
	code, out = get(srv.URL + "/api/sessions/" + id + "/traces?limit=1")
	if code != http.StatusOK {
		t.Fatalf("traces limit=1 status = %d", code)
	}
	if turns, _ := out["turns"].([]any); len(turns) != 1 {
		t.Errorf("turns with limit=1 = %d, want 1", len(turns))
	}
	// A non-positive / non-numeric limit is a bad request.
	if code, _ := get(srv.URL + "/api/sessions/" + id + "/traces?limit=abc"); code != http.StatusBadRequest {
		t.Errorf("bad limit status = %d, want 400", code)
	}
	// An unknown session is a 404 (deleting a session leaves its trace behind).
	if code, _ := get(srv.URL + "/api/sessions/no-such-session/traces"); code != http.StatusNotFound {
		t.Errorf("unknown session status = %d, want 404", code)
	}
}

// TestServerSessionTracesWithoutCapture checks that history stays readable when
// capture is off: available=true, capture_enabled=false, turns returned. The
// runtime is built with telemetry=off from the start, so the session and its
// trace live in the same data directory.
func TestServerSessionTracesWithoutCapture(t *testing.T) {
	dir := t.TempDir()
	cfg := agent.Config{Provider: "openai", BaseURL: "http://127.0.0.1:1/v1", Model: "m", APIKey: "x", ApprovalMode: "manual", MaxSteps: 5, MemoryWindow: 50, CompressThreshold: 100000, DataDir: dir, Telemetry: "off"}
	rt, err := di.BuildRuntime(di.Params{Config: cfg, ConfigPath: filepath.Join(dir, "ops.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)
	srv := httptest.NewServer(router.New(rt))
	t.Cleanup(srv.Close)

	id, err := agent.NewEmptySession(rt.Store)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(rt.Store.Dir, "traces", "toolchain.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	writeTraceLine(t, &b, map[string]any{
		"schema": 2, "ts_us": 1000, "kind": "turn", "name": "turn",
		"session": id, "turn": 1, "turn_id": turnID(1), "dur_us": 200, "status": "ok",
		"summary": map[string]any{"turn": 1, "session": id, "wall_us": 200, "status": "ok"},
	})
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	resp, err := http.Get(srv.URL + "/api/sessions/" + id + "/traces")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d: %v", resp.StatusCode, out)
	}
	if out["capture_enabled"] != false {
		t.Errorf("capture_enabled = %v, want false", out["capture_enabled"])
	}
	if out["available"] != true {
		t.Errorf("available = %v, want true (history exists)", out["available"])
	}
	if turns, _ := out["turns"].([]any); len(turns) != 1 {
		t.Errorf("turns = %d, want 1", len(turns))
	}
}

// TestServerTraceSubscription covers the WS trace channel: subscribe_trace
// answers with an epoch and the active-turn snapshot, turn_started and trace
// messages arrive with monotonic seq, and the turn_id is carried on the
// tool/approval events even when the turn is started by another connection.
func TestServerTraceSubscription(t *testing.T) {
	llm := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "hello traced"}}}})
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: " + string(b) + "\n\ndata: [DONE]\n\n"))
	})
	srv, rt := buildTestServer(t, llm)
	id, err := agent.NewEmptySession(rt.Store)
	if err != nil {
		t.Fatal(err)
	}
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/ws?session_id=" + id
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))

	readType := func(typ string) map[string]any {
		for {
			var m map[string]any
			if err := conn.ReadJSON(&m); err != nil {
				t.Fatalf("read %s: %v", typ, err)
			}
			if m["type"] == typ {
				return m
			}
		}
	}
	ready := readType("ready")
	if _, ok := ready["active_turn_id"]; !ok {
		t.Error("ready has no active_turn_id field")
	}
	if err := conn.WriteJSON(map[string]any{"type": "subscribe_trace"}); err != nil {
		t.Fatal(err)
	}
	sub := readType("trace_subscribed")
	if sub["session_id"] != id {
		t.Errorf("trace_subscribed session = %v", sub["session_id"])
	}
	if epoch, _ := sub["epoch"].(string); len(epoch) != 16 {
		t.Errorf("epoch = %v, want 16 hex chars", sub["epoch"])
	}
	if spans, ok := sub["open_spans"].([]any); !ok || len(spans) != 0 {
		t.Errorf("open_spans = %v, want an empty array", sub["open_spans"])
	}
	if sub["active_turn"] != nil {
		t.Errorf("active_turn = %v, want null when idle", sub["active_turn"])
	}

	if err := conn.WriteJSON(map[string]any{"type": "chat", "text": "hi"}); err != nil {
		t.Fatal(err)
	}
	var (
		seqs       []float64
		turnID     string
		sawStarted bool
		sawSummary bool
		done       bool
	)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && !(sawSummary && done) {
		var m map[string]any
		if err := conn.ReadJSON(&m); err != nil {
			t.Fatalf("read trace stream: %v", err)
		}
		switch m["type"] {
		case "turn_started":
			sawStarted = true
			turnID, _ = m["turn_id"].(string)
			if seq, ok := m["seq"].(float64); ok {
				seqs = append(seqs, seq)
			}
		case "trace":
			if seq, ok := m["seq"].(float64); ok {
				seqs = append(seqs, seq)
			}
			if span, ok := m["span"].(map[string]any); ok && span["kind"] == "turn" {
				sawSummary = true
			}
		case "done":
			if id, _ := m["turn_id"].(string); id != "" && turnID == "" {
				turnID = id
			}
			done = true
		}
	}
	if !sawStarted {
		t.Error("no turn_started message on the trace channel")
	}
	if !sawSummary {
		t.Error("no turn summary trace message")
	}
	if len(turnID) != 32 {
		t.Errorf("turn_id = %q, want 32 hex", turnID)
	}
	for i := 1; i < len(seqs); i++ {
		if seqs[i] <= seqs[i-1] {
			t.Fatalf("trace seq not monotonic: %v", seqs)
		}
	}
	if len(seqs) == 0 || seqs[0] != 1 {
		t.Errorf("first seq = %v, want 1", seqs)
	}
}

// TestServerTraceBroadcastToSecondConnection checks that a second connection
// subscribed to the same session also receives the turn's trace, even though
// the turn was started by the first connection.
func TestServerTraceBroadcastToSecondConnection(t *testing.T) {
	llm := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "broadcast"}}}})
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: " + string(b) + "\n\ndata: [DONE]\n\n"))
	})
	srv, rt := buildTestServer(t, llm)
	id, err := agent.NewEmptySession(rt.Store)
	if err != nil {
		t.Fatal(err)
	}
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/ws?session_id=" + id
	dial := func() *websocket.Conn {
		conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		return conn
	}
	// Wait for ready on both connections.
	waitReady := func(conn *websocket.Conn) {
		for {
			var m map[string]any
			if err := conn.ReadJSON(&m); err != nil {
				t.Fatal(err)
			}
			if m["type"] == "ready" {
				return
			}
		}
	}
	a := dial()
	waitReady(a)
	b := dial()
	waitReady(b)
	for _, conn := range []*websocket.Conn{a, b} {
		if err := conn.WriteJSON(map[string]any{"type": "subscribe_trace"}); err != nil {
			t.Fatal(err)
		}
		for {
			var m map[string]any
			if err := conn.ReadJSON(&m); err != nil {
				t.Fatal(err)
			}
			if m["type"] == "trace_subscribed" {
				break
			}
		}
	}
	if err := a.WriteJSON(map[string]any{"type": "chat", "text": "hi"}); err != nil {
		t.Fatal(err)
	}
	// The second connection must see the turn_started of the turn started by a.
	got := false
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && !got {
		var m map[string]any
		if err := b.ReadJSON(&m); err != nil {
			t.Fatalf("second connection read: %v", err)
		}
		if m["type"] == "turn_started" {
			got = true
		}
	}
	if !got {
		t.Fatal("second connection did not receive the broadcast turn_started")
	}
	// Let the turn finish before the test cleanup closes the runtime.
	for {
		var m map[string]any
		if err := a.ReadJSON(&m); err != nil {
			t.Fatalf("waiting for done: %v", err)
		}
		if m["type"] == "done" {
			break
		}
	}
}

// TestServerTraceNotSentBeforeSubscribe checks that a connection that never
// sent subscribe_trace (the TUI path) receives no trace traffic.
func TestServerTraceNotSentBeforeSubscribe(t *testing.T) {
	llm := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "quiet"}}}})
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: " + string(b) + "\n\ndata: [DONE]\n\n"))
	})
	srv, rt := buildTestServer(t, llm)
	id, err := agent.NewEmptySession(rt.Store)
	if err != nil {
		t.Fatal(err)
	}
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/ws?session_id=" + id
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	for {
		var m map[string]any
		if err := conn.ReadJSON(&m); err != nil {
			t.Fatal(err)
		}
		if m["type"] == "ready" {
			break
		}
	}
	if err := conn.WriteJSON(map[string]any{"type": "chat", "text": "hi"}); err != nil {
		t.Fatal(err)
	}
	for {
		var m map[string]any
		if err := conn.ReadJSON(&m); err != nil {
			t.Fatal(err)
		}
		switch m["type"] {
		case "turn_started", "trace", "trace_subscribed":
			t.Fatalf("unsubscribed connection received %v", m["type"])
		case "done":
			return
		}
	}
}

func turnID(n int) string {
	return strings.Repeat(string(rune('0'+n)), 32)
}

func writeTraceLine(t *testing.T, b *strings.Builder, ev map[string]any) {
	t.Helper()
	raw, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	b.Write(raw)
	b.WriteByte('\n')
}

// TestServerSessionTracesLimitBoundary checks the limit boundary: a limit
// larger than the number of turns returns them all, and the trailing
// incomplete turn is included without counting against the limit.
func TestServerSessionTracesLimitBoundary(t *testing.T) {
	srv, rt := buildTestServer(t, nil)
	id, err := agent.NewEmptySession(rt.Store)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(rt.Store.Dir, "traces", "toolchain.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for turn := 1; turn <= 3; turn++ {
		writeTraceLine(t, &b, map[string]any{
			"schema": 2, "ts_us": 1000 * turn, "kind": "turn", "name": "turn",
			"session": id, "turn": turn, "turn_id": turnID(turn), "dur_us": 200, "status": "ok",
			"summary": map[string]any{"turn": turn, "session": id, "wall_us": 200, "status": "ok"},
		})
	}
	// A trailing incomplete turn (a span without a summary).
	writeTraceLine(t, &b, map[string]any{
		"schema": 2, "ts_us": 9000, "kind": "llm", "name": "llm",
		"session": id, "turn": 4, "turn_id": strings.Repeat("c", 32), "dur_us": 50, "status": "ok",
	})
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(srv.URL + "/api/sessions/" + id + "/traces?limit=2")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out struct {
		Turns []struct {
			TurnID   string `json:"turn_id"`
			Complete bool   `json:"complete"`
			Status   string `json:"status"`
		} `json:"turns"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Turns) != 3 {
		t.Fatalf("turns = %d, want 3 (2 complete + 1 incomplete): %+v", len(out.Turns), out.Turns)
	}
	if out.Turns[0].Complete || out.Turns[0].Status != "unknown" {
		t.Errorf("trailing turn = %+v, want the incomplete one first", out.Turns[0])
	}
	// A limit above the turn count returns everything.
	resp2, err := http.Get(srv.URL + "/api/sessions/" + id + "/traces?limit=50")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp2.Body.Close() }()
	var out2 struct {
		Turns []map[string]any `json:"turns"`
	}
	_ = json.NewDecoder(resp2.Body).Decode(&out2)
	if len(out2.Turns) != 4 {
		t.Errorf("turns with a large limit = %d, want 4", len(out2.Turns))
	}
}

// TestServerSessionTracesShapeMatchesContract checks the JSON field names the
// frontend contract relies on (docs/internals/inspector.md §4.2).
func TestServerSessionTracesShapeMatchesContract(t *testing.T) {
	srv, rt := buildTestServer(t, nil)
	id, err := agent.NewEmptySession(rt.Store)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(rt.Store.Dir, "traces", "toolchain.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	writeTraceLine(t, &b, map[string]any{
		"schema": 2, "ts_us": 1000, "kind": "llm", "name": "llm",
		"session": id, "turn": 1, "turn_id": turnID(1), "dur_us": 100, "first_us": 20, "status": "ok",
	})
	writeTraceLine(t, &b, map[string]any{
		"schema": 2, "ts_us": 1000, "kind": "turn", "name": "turn",
		"session": id, "turn": 1, "turn_id": turnID(1), "dur_us": 200, "status": "ok",
		"summary": map[string]any{"turn": 1, "session": id, "wall_us": 200, "status": "ok"},
	})
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(srv.URL + "/api/sessions/" + id + "/traces")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"session_id", "capture_enabled", "available", "turns"} {
		if _, ok := decoded[field]; !ok {
			t.Errorf("response missing %q: %s", field, raw)
		}
	}
	var turns []map[string]json.RawMessage
	_ = json.Unmarshal(decoded["turns"], &turns)
	if len(turns) != 1 {
		t.Fatalf("turns = %d", len(turns))
	}
	for _, field := range []string{"turn_id", "turn", "started_at_us", "ended_at_us", "status", "complete", "ongoing", "spans"} {
		if _, ok := turns[0][field]; !ok {
			t.Errorf("turn missing %q: %s", field, raw)
		}
	}
	var spans []map[string]json.RawMessage
	_ = json.Unmarshal(turns[0]["spans"], &spans)
	if len(spans) != 1 {
		t.Fatalf("spans = %d", len(spans))
	}
	for _, field := range []string{"schema", "ts_us", "kind", "turn_id", "dur_us"} {
		if _, ok := spans[0][field]; !ok {
			t.Errorf("span missing %q: %s", field, raw)
		}
	}
}
