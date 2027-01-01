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

	"github.com/xichan96/majortom/cmd/server/router"
	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/app/agent/adapters/store"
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

func TestServerParallelSessions(t *testing.T) {
	// A barrier LLM: the first request blocks until the second arrives. Two sessions can only both
	// finish when their turns really run in parallel (a shared runMu would deadlock the barrier).
	var mu sync.Mutex
	requests := 0
	both := make(chan struct{})
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			mu.Lock()
			requests++
			if requests == 2 {
				close(both)
			}
			mu.Unlock()
			select {
			case <-both:
			case <-time.After(3 * time.Second):
				http.Error(w, "requests serialized", http.StatusGatewayTimeout)
				return
			}
		}
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "parallel ok"}}}})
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

	dial := func() (*websocket.Conn, string) {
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
		return conn, created.ID
	}

	connA, idA := dial()
	defer func() { _ = connA.Close() }()
	connB, idB := dial()
	defer func() { _ = connB.Close() }()
	if idA == idB {
		t.Fatalf("two sessions share the same id: %s", idA)
	}

	type outcome struct {
		err     error
		reply   string
		session string
	}
	run := func(conn *websocket.Conn, id string) outcome {
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		// wait for ready
		for {
			var m map[string]any
			if err := conn.ReadJSON(&m); err != nil {
				return outcome{err: err, session: id}
			}
			if m["type"] == "ready" {
				break
			}
		}
		if err := conn.WriteJSON(map[string]any{"type": "chat", "text": "hello " + id}); err != nil {
			return outcome{err: err, session: id}
		}
		reply := ""
		for {
			var m map[string]any
			if err := conn.ReadJSON(&m); err != nil {
				return outcome{err: err, session: id}
			}
			if m["type"] == "event" {
				if c, ok := m["content"].(string); ok && (m["kind"] == "assistant" || m["kind"] == "assistant_delta") {
					reply += c
				}
			}
			if m["type"] == "done" {
				return outcome{reply: reply, session: id}
			}
		}
	}

	results := make(chan outcome, 2)
	go func() { results <- run(connA, idA) }()
	go func() { results <- run(connB, idB) }()
	for i := 0; i < 2; i++ {
		select {
		case out := <-results:
			if out.err != nil {
				t.Fatalf("session %s: %v", out.session, out.err)
			}
			if !strings.Contains(out.reply, "parallel ok") {
				t.Fatalf("session %s reply: %q", out.session, out.reply)
			}
		case <-time.After(15 * time.Second):
			t.Fatal("timed out waiting for the two parallel sessions")
		}
	}
	mu.Lock()
	got := requests
	mu.Unlock()
	if got != 2 {
		t.Fatalf("expected 2 model requests, got %d", got)
	}
	// Each session persisted its own history.
	for _, id := range []string{idA, idB} {
		resp, err := http.Get(srv.URL + "/api/sessions/" + id)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("get session %s: %v %v", id, resp, err)
		}
		var data struct {
			Messages []map[string]any `json:"messages"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&data)
		_ = resp.Body.Close()
		if len(data.Messages) == 0 {
			t.Fatalf("session %s has no persisted messages", id)
		}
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

func TestServerDeleteSession(t *testing.T) {
	dir := t.TempDir()
	cfg := agent.Config{Provider: "openai", BaseURL: "http://127.0.0.1:1/v1", Model: "m", APIKey: "x", ApprovalMode: "manual", MaxSteps: 5, MemoryWindow: 50, CompressThreshold: 100000, DataDir: dir}
	rt, err := di.BuildRuntime(di.Params{Config: cfg, ConfigPath: filepath.Join(dir, "ops.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	srv := httptest.NewServer(router.New(rt))
	defer srv.Close()

	// Seed a session with one persisted message so it shows up in the list.
	id, err := agent.NewEmptySession(rt.Store)
	if err != nil {
		t.Fatal(err)
	}
	data := agent.SessionData{ID: id, Messages: []agent.Msg{{Role: "user", Content: "hello"}}}
	if err := store.SaveSession(rt.Store.Dir, data); err != nil {
		t.Fatal(err)
	}

	del := func(sessionID string) int {
		req, err := http.NewRequest(http.MethodDelete, srv.URL+"/api/sessions/"+sessionID, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		return resp.StatusCode
	}

	if code := del(id); code != http.StatusOK {
		t.Fatalf("delete session: %d", code)
	}
	if got, err := agent.LoadSession(rt.Store, id); err == nil {
		t.Fatalf("session still loadable after delete: %+v", got)
	}
	// Second delete reports 404; a malformed id is rejected as a bad request.
	if code := del(id); code != http.StatusNotFound {
		t.Fatalf("delete missing session: %d", code)
	}
	if code := del("bad.id"); code != http.StatusBadRequest {
		t.Fatalf("delete invalid session id: %d", code)
	}
}

func TestServerRenameSession(t *testing.T) {
	dir := t.TempDir()
	cfg := agent.Config{Provider: "openai", BaseURL: "http://127.0.0.1:1/v1", Model: "m", APIKey: "x", ApprovalMode: "manual", MaxSteps: 5, MemoryWindow: 50, CompressThreshold: 100000, DataDir: dir}
	rt, err := di.BuildRuntime(di.Params{Config: cfg, ConfigPath: filepath.Join(dir, "ops.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	srv := httptest.NewServer(router.New(rt))
	defer srv.Close()

	id, err := agent.NewEmptySession(rt.Store)
	if err != nil {
		t.Fatal(err)
	}
	data := agent.SessionData{ID: id, Messages: []agent.Msg{{Role: "user", Content: "hello"}}}
	if err := store.SaveSession(rt.Store.Dir, data); err != nil {
		t.Fatal(err)
	}

	patch := func(sessionID, body string) (int, map[string]any) {
		req, err := http.NewRequest(http.MethodPatch, srv.URL+"/api/sessions/"+sessionID, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}

	code, out := patch(id, `{"title":"  巡检  web-01 "}`)
	if code != http.StatusOK {
		t.Fatalf("rename session: %d %v", code, out)
	}
	if out["title"] != "巡检 web-01" {
		t.Fatalf("unexpected title in response: %v", out)
	}
	sessions := agent.ListSessions(rt.Store, 10)
	if len(sessions) != 1 || sessions[0].Title != "巡检 web-01" || sessions[0].Preview != "hello" {
		t.Fatalf("unexpected list after rename: %+v", sessions)
	}
	if got, err := agent.LoadSession(rt.Store, id); err != nil || len(got.Messages) != 1 {
		t.Fatalf("rename lost history: %+v %v", got, err)
	}

	// 空标题清空自定义名称，列表回退到派生预览。
	if code, _ := patch(id, `{"title":""}`); code != http.StatusOK {
		t.Fatalf("clear title: %d", code)
	}
	if sessions := agent.ListSessions(rt.Store, 10); sessions[0].Title != "" || sessions[0].DisplayTitle() != "hello" {
		t.Fatalf("title not cleared: %+v", sessions)
	}
	// 不存在的会话 404，非法 id 400。
	if code, _ := patch("no-such", `{"title":"x"}`); code != http.StatusNotFound {
		t.Fatalf("rename missing session: %d", code)
	}
	if code, _ := patch("bad.id", `{"title":"x"}`); code != http.StatusBadRequest {
		t.Fatalf("rename invalid session id: %d", code)
	}
}

func TestServerRefreshSessionTitle(t *testing.T) {
	dir := t.TempDir()
	cfg := agent.Config{Provider: "openai", BaseURL: "http://127.0.0.1:1/v1", Model: "m", APIKey: "x", ApprovalMode: "manual", MaxSteps: 5, MemoryWindow: 50, CompressThreshold: 100000, DataDir: dir}
	rt, err := di.BuildRuntime(di.Params{Config: cfg, ConfigPath: filepath.Join(dir, "ops.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	srv := httptest.NewServer(router.New(rt))
	defer srv.Close()

	id, err := agent.NewEmptySession(rt.Store)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSession(rt.Store.Dir, agent.SessionData{ID: id, Messages: []agent.Msg{{Role: "user", Content: "检查磁盘"}}}); err != nil {
		t.Fatal(err)
	}
	refresh := func(sessionID string) (int, map[string]any) {
		resp, err := http.Post(srv.URL+"/api/sessions/"+sessionID+"/title/refresh", "application/json", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	// 模型不可达时保留确定性 fallback 标题。
	code, out := refresh(id)
	if code != http.StatusOK {
		t.Fatalf("refresh title: %d %v", code, out)
	}
	if out["title"] != "检查磁盘" {
		t.Fatalf("fallback title = %v, want 检查磁盘", out["title"])
	}
	if code, _ := refresh("no-such"); code != http.StatusNotFound {
		t.Fatalf("refresh missing session: %d", code)
	}
	if code, _ := refresh("bad.id"); code != http.StatusBadRequest {
		t.Fatalf("refresh invalid session id: %d", code)
	}
}

func TestServerDeleteLiveSession(t *testing.T) {
	dir := t.TempDir()
	cfg := agent.Config{Provider: "openai", BaseURL: "http://127.0.0.1:1/v1", Model: "m", APIKey: "x", ApprovalMode: "manual", MaxSteps: 5, MemoryWindow: 50, CompressThreshold: 100000, DataDir: dir}
	rt, err := di.BuildRuntime(di.Params{Config: cfg, ConfigPath: filepath.Join(dir, "ops.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	srv := httptest.NewServer(router.New(rt))
	defer srv.Close()

	id, err := agent.NewEmptySession(rt.Store)
	if err != nil {
		t.Fatal(err)
	}
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/ws?session_id=" + id
	conn, wsResp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if wsResp != nil {
		_ = wsResp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		var m map[string]any
		if err := conn.ReadJSON(&m); err != nil {
			t.Fatalf("wait ready: %v", err)
		}
		if m["type"] == "ready" {
			break
		}
	}

	// Deleting the session while its WebSocket is live must drop the runtime and close the file.
	req, err := http.NewRequest(http.MethodDelete, srv.URL+"/api/sessions/"+id, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete live session: %d", resp.StatusCode)
	}
	if _, err := agent.LoadSession(rt.Store, id); err == nil {
		t.Fatal("deleted session still loadable")
	}
	// A deleted session is no longer connectable.
	conn2, wsResp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if wsResp != nil {
		_ = wsResp.Body.Close()
	}
	if err == nil {
		_ = conn2.Close()
		t.Fatal("dial succeeded for a deleted session")
	}
	if wsResp != nil && wsResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("dial deleted session: %d", wsResp.StatusCode)
	}
}
