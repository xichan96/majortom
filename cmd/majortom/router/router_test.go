package router_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/xichan96/majortom/cmd/majortom/router"
	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/di"
)

func TestServerChatAndCommand(t *testing.T) {
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Logf("LLM request %s", r.URL.Path)
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "hello from server"}}}})
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: " + string(b) + "\n\ndata: [DONE]\n\n"))
	}))
	defer llm.Close()
	dir := t.TempDir()
	cfg := agent.Config{Provider: "openai", BaseURL: llm.URL + "/v1", Model: "m", APIKey: "x", ApprovalMode: "manual", MaxSteps: 5, MemoryWindow: 50, CompressThreshold: 100000, DataDir: dir}
	rt, err := di.BuildRuntime(di.Params{Config: cfg, ConfigPath: filepath.Join(dir, "ops.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	srv := httptest.NewServer(router.New(rt))
	defer srv.Close()

	// Health check + request ID middleware
	resp, err := http.Get(srv.URL + "/healthz")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("healthz: %v %v", resp, err)
	}
	if resp.Header.Get("X-Request-ID") == "" {
		t.Fatal("missing X-Request-ID header from middleware")
	}
	resp.Body.Close()

	// Frontend static assets and SPA fallback
	resp, err = http.Get(srv.URL + "/")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("index: %v %v", resp, err)
	}
	indexBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(indexBody), "majortom") {
		t.Fatalf("unexpected index html: %q", string(indexBody))
	}
	resp, err = http.Get(srv.URL + "/api/not-found")
	if err != nil || resp.StatusCode != 404 {
		t.Fatalf("api 404: %v %v", resp, err)
	}
	resp.Body.Close()

	// Create a session
	resp, err = http.Post(srv.URL+"/api/sessions", "application/json", bytes.NewReader([]byte("{}")))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("create session: %v %v", err, resp)
	}
	var created struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&created)
	resp.Body.Close()
	if created.ID == "" {
		t.Fatal("empty session id")
	}
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/ws?session_id=" + created.ID
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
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
	readType("ready")
	_ = conn.WriteJSON(map[string]any{"type": "chat", "text": "hello"})
	got := ""
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && got == "" {
		var m map[string]any
		if err := conn.ReadJSON(&m); err != nil {
			t.Fatal(err)
		}
		t.Logf("MSG: %v", m)
		if m["type"] == "event" && m["kind"] == "assistant" {
			got, _ = m["content"].(string)
		}
		if m["type"] == "event" && m["kind"] == "assistant_delta" {
			got, _ = m["content"].(string)
		}
		if m["type"] == "done" {
			break
		}
	}
	if !strings.Contains(got, "hello from server") {
		t.Fatalf("assistant reply not received: %q", got)
	}
	readType("done")
	// command
	_ = conn.WriteJSON(map[string]any{"type": "command", "text": "/roles"})
	msg := readType("message")
	if !strings.Contains(msg["content"].(string), "Available roles") {
		t.Fatalf("unexpected roles output: %v", msg)
	}
}

func TestServerInitCommandPromptsAgent(t *testing.T) {
	// readyMsg() calls ListModels -> GET /v1/models on every ready send; the
	// mock server answers those with an SSE body that is not a model list, so
	// the result is never cached. Only POST bodies are chat completions.
	var mu sync.Mutex
	var requests []string
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if r.Method == http.MethodPost {
			mu.Lock()
			requests = append(requests, string(raw))
			mu.Unlock()
		}
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "init done"}}}})
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: " + string(b) + "\n\ndata: [DONE]\n\n"))
	}))
	defer llm.Close()
	dir := t.TempDir()
	t.Chdir(dir)
	cfg := agent.Config{Provider: "openai", BaseURL: llm.URL + "/v1", Model: "m", APIKey: "x", ApprovalMode: "manual", MaxSteps: 5, MemoryWindow: 50, CompressThreshold: 100000, DataDir: filepath.Join(dir, "data")}
	rt, err := di.BuildRuntime(di.Params{Config: cfg, ConfigPath: filepath.Join(dir, "cfg", "ops.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	srv := httptest.NewServer(router.New(rt))
	defer srv.Close()
	sessionID, err := agent.NewEmptySession(rt.Store)
	if err != nil {
		t.Fatal(err)
	}
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/ws?session_id=" + sessionID
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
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
	readType("ready")
	_ = conn.WriteJSON(map[string]any{"type": "command", "text": "/init"})
	readType("done")
	mu.Lock()
	defer mu.Unlock()
	if len(requests) == 0 {
		t.Fatal("/init did not send any prompt to the model")
	}
	found := false
	for _, req := range requests {
		if strings.Contains(req, "AGENTS.md") && strings.Contains(req, "target file") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("/init did not send init prompt to model: %q", requests)
	}
}
