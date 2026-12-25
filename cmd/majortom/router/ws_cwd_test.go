package router_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/xichan96/majortom/cmd/majortom/router"
	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/di"
)

// readyMsg must report the session's own working directory, and /cd must broadcast the new one
// so both the web console and the remote TUI refresh the directory shown in their headers.
func TestWSCDSwitchesCWD(t *testing.T) {
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "ok"}}}})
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

	target := t.TempDir()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/ws"
	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))

	readReady := func() map[string]any {
		for {
			var m map[string]any
			if err := conn.ReadJSON(&m); err != nil {
				t.Fatalf("read ready: %v", err)
			}
			if m["type"] == "ready" {
				return m
			}
		}
	}
	first := readReady()
	if cwd, _ := first["cwd"].(string); cwd != dir {
		t.Fatalf("initial ready cwd = %q, want %q", cwd, dir)
	}
	if err := conn.WriteJSON(map[string]any{"type": "command", "text": "/cd " + target}); err != nil {
		t.Fatal(err)
	}
	// The command answers with a message and then a refreshed ready frame carrying the new cwd.
	msg := ""
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var m map[string]any
		if err := conn.ReadJSON(&m); err != nil {
			t.Fatalf("read after /cd: %v", err)
		}
		if m["type"] == "message" {
			msg, _ = m["content"].(string)
		}
		if m["type"] == "ready" {
			if cwd, _ := m["cwd"].(string); cwd != target {
				t.Fatalf("ready cwd after /cd = %q, want %q", cwd, target)
			}
			break
		}
	}
	if !strings.Contains(msg, target) {
		t.Fatalf("command reply missing the new directory: %q", msg)
	}
}
