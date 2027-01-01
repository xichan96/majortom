package router_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/xichan96/majortom/internal/app/agent"
)

// TestServerTurnSurvivesReconnect covers the "refresh the page mid-turn" case:
// the connection that started a turn goes away, a new connection attaches to
// the same session, and the rest of the turn's stream must still reach it.
func TestServerTurnSurvivesReconnect(t *testing.T) {
	// The fake model streams two chunks with a pause between them, so the first
	// connection can be dropped while the turn is still producing. The pause is
	// an SSE comment line: it keeps the stream open without ending a frame.
	release := make(chan struct{})
	llm := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		writeChunk := func(s string) {
			b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": s}}}})
			_, _ = w.Write([]byte("data: " + string(b) + "\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
		}
		writeChunk("first ")
		_, _ = w.Write([]byte(": keepalive\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		writeChunk("second")
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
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
	waitType := func(conn *websocket.Conn, typ string) map[string]any {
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

	defer func() {
		// Never leave the fake model blocked on a failed assertion.
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	first := dial()
	waitType(first, "ready")
	if err := first.WriteJSON(map[string]any{"type": "chat", "text": "hi"}); err != nil {
		t.Fatal(err)
	}
	// Wait until the first chunk has been streamed, then drop the connection the
	// way a browser refresh does.
	for {
		var m map[string]any
		if err := first.ReadJSON(&m); err != nil {
			t.Fatalf("read first chunk: %v", err)
		}
		if m["type"] == "event" && m["kind"] == "assistant_delta" {
			break
		}
	}
	_ = first.Close()

	// A fresh connection attaches to the same session while the turn is running.
	second := dial()
	waitType(second, "ready")
	active := waitType(second, "turn_active")
	if active["turn_id"] == "" {
		t.Fatal("turn_active carries no turn_id")
	}
	if got, _ := active["content"].(string); !strings.Contains(got, "first") {
		t.Errorf("turn_active content = %q, want the text produced so far", got)
	}

	// Let the model finish; the second connection must see the rest of the turn.
	close(release)
	var (
		gotDelta string
		sawDone  bool
	)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && !sawDone {
		var m map[string]any
		if err := second.ReadJSON(&m); err != nil {
			t.Fatalf("read after reconnect: %v", err)
		}
		switch m["type"] {
		case "event":
			if m["kind"] == "assistant_delta" {
				gotDelta += m["content"].(string)
			}
		case "done":
			sawDone = true
		}
	}
	if !sawDone {
		t.Fatal("reconnected connection never received done")
	}
	if !strings.Contains(gotDelta, "second") {
		t.Fatalf("reconnected connection missed the rest of the turn: %q", gotDelta)
	}
}
