package router_test

import (
	"bytes"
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

// A tool_call event must carry the raw arguments JSON (`args`) so the web console can render
// a per-tool summary instead of only the one-line `summary` string.
func TestWSToolCallCarriesArgs(t *testing.T) {
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			// ListModels probe (GET /v1/models) — not a chat request.
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		if !strings.Contains(string(body), "call_1") {
			// First model call: ask for the harmless get_time tool with a timezone argument.
			argsJSON, _ := json.Marshal(map[string]any{"timezone": "UTC"})
			argStr, _ := json.Marshal(string(argsJSON))
			frame := `{"id":"c1","model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"get_time","arguments":` + string(argStr) + `}}]},"finish_reason":null}]}`
			finish := `{"id":"c1","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`
			_, _ = w.Write([]byte("data: " + frame + "\n\ndata: " + finish + "\n\ndata: [DONE]\n\n"))
			return
		}
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "done"}}}})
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

	resp, err := http.Post(srv.URL+"/api/sessions", "application/json", bytes.NewReader([]byte("{}")))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("create session: %v %v", resp, err)
	}
	var created struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&created)
	_ = resp.Body.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/ws?session_id=" + created.ID
	conn, wsResp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if wsResp != nil {
		_ = wsResp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	for {
		var m map[string]any
		if err := conn.ReadJSON(&m); err != nil {
			t.Fatalf("read ready: %v", err)
		}
		if m["type"] == "ready" {
			break
		}
	}
	if err := conn.WriteJSON(map[string]any{"type": "chat", "text": "what time is it"}); err != nil {
		t.Fatal(err)
	}

	gotArgs := ""
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && gotArgs == "" {
		var m map[string]any
		if err := conn.ReadJSON(&m); err != nil {
			t.Fatalf("read event: %v", err)
		}
		if m["type"] == "event" && m["kind"] == "tool_call" && m["tool_name"] == "get_time" {
			s, _ := m["args"].(string)
			gotArgs = s
		}
		if m["type"] == "done" {
			break
		}
	}
	if !strings.Contains(gotArgs, "UTC") {
		t.Fatalf("tool_call event missing args with timezone: %q", gotArgs)
	}
}
