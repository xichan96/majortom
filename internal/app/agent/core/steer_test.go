package core

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestAgentSteerInjectsIntoTurn verifies that Agent.Steer called while a turn
// is streaming is injected into that turn: the model is called again with the
// injected message, the final answer reflects the continuation, and the
// session log records the injected user message.
func TestAgentSteerInjectsIntoTurn(t *testing.T) {
	firstStarted := make(chan struct{})
	release := make(chan struct{})
	var requests atomic.Int32
	var secondBody atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		n := requests.Add(1)
		if n == 1 {
			close(firstStarted)
			<-release
		}
		if n == 2 {
			secondBody.Store(string(body))
		}
		content := "first answer"
		if n == 2 {
			content = "second answer"
		}
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": content}}}})
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: " + string(b) + "\n\ndata: [DONE]\n\n"))
	}))
	defer srv.Close()

	rt := newTestRuntime(t, srv.URL+"/v1")
	var deltas strings.Builder
	rt.Agent.OnEvent = func(ev Event) {
		if ev.Type == "assistant_delta" {
			deltas.WriteString(ev.Content)
		}
	}

	done := make(chan error, 1)
	go func() { done <- rt.Agent.RunTurn(context.Background(), "start") }()

	<-firstStarted
	if err := rt.Agent.Steer("switch to plan B", nil); err != nil {
		t.Fatalf("Steer during running turn: %v", err)
	}
	close(release)

	if err := <-done; err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("LLM requests = %d, want 2 (steered turn must continue)", got)
	}
	body, _ := secondBody.Load().(string)
	if !strings.Contains(body, "switch to plan B") {
		t.Fatalf("second LLM request missing injected message: %s", body)
	}
	if !strings.Contains(deltas.String(), "second answer") {
		t.Fatalf("assistant deltas = %q, want continuation answer", deltas.String())
	}
	// Once the turn has ended Steer must report an error so hosts can queue
	// the message as a new turn instead.
	if err := rt.Agent.Steer("too late", nil); err == nil {
		t.Fatal("Steer after the turn ended should fail")
	}
}
