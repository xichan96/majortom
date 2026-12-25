package tui

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xichan96/majortom/internal/app/agent"
)

func newSteerTestRuntime(t *testing.T, baseURL string) *agent.Runtime {
	t.Helper()
	dir := t.TempDir()
	cfg := agent.Config{
		Provider: "openai", BaseURL: strings.TrimRight(baseURL, "/"), Model: "m", APIKey: "x",
		ApprovalMode: "manual", MaxSteps: 5, MemoryWindow: 50, DataDir: dir, CompressThreshold: 100000,
	}
	rt, err := agent.NewRuntime(agent.Options{
		Config: cfg, ConfigPath: filepath.Join(dir, "config.toml"), Workspace: dir, Out: io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)
	return rt
}

// TestSubmitWhileRunningSteers verifies that submitting plain chat while a turn
// is running injects it into the running turn instead of queueing it for after
// the turn completes.
func TestSubmitWhileRunningSteers(t *testing.T) {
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

	rt := newSteerTestRuntime(t, srv.URL+"/v1")
	m := newModel(context.Background(), rt, make(chan approvalReq), false)
	m.running = true

	done := make(chan error, 1)
	go func() { done <- rt.Agent.RunTurn(context.Background(), "initial") }()
	<-firstStarted

	m.input.SetValue("inject me")
	m.submit()

	if len(m.queued) != 0 {
		t.Fatalf("queued = %v, want empty (message should be steered into the running turn)", m.queued)
	}
	var sawUser bool
	for _, msg := range m.messages {
		if msg.Role == "user" && msg.Content == "inject me" {
			sawUser = true
		}
	}
	if !sawUser {
		t.Fatal("injected message not shown as a user message")
	}

	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunTurn: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RunTurn did not finish")
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("LLM requests = %d, want 2", got)
	}
	body, _ := secondBody.Load().(string)
	if !strings.Contains(body, "inject me") {
		t.Fatalf("second LLM request missing injected message: %s", body)
	}
}

// TestSubmitWhileRunningQueuesCommands verifies that slash commands still use
// the post-turn queue instead of being steered into the running turn.
func TestSubmitWhileRunningQueuesCommands(t *testing.T) {
	rt := newSteerTestRuntime(t, "http://127.0.0.1:1/v1")
	m := newModel(context.Background(), rt, make(chan approvalReq), false)
	m.running = true

	m.input.SetValue("/help")
	m.submit()

	if len(m.queued) != 1 || m.queued[0] != "/help" {
		t.Fatalf("queued = %v, want [/help]", m.queued)
	}
}
