package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/xichan96/majortom/internal/app/agent/adapters/store"
)

// summaryMockLLM records every chat request so tests can assert what the model
// actually receives after a compaction.
type summaryMockLLM struct {
	mu       sync.Mutex
	requests [][]map[string]any
	reply    string
}

func (m *summaryMockLLM) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []map[string]any `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		m.mu.Lock()
		m.requests = append(m.requests, body.Messages)
		reply := m.reply
		m.mu.Unlock()
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": reply}}}})
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: " + string(b) + "\n\ndata: [DONE]\n\n"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (m *summaryMockLLM) lastRequest() []map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.requests) == 0 {
		return nil
	}
	return m.requests[len(m.requests)-1]
}

func (m *summaryMockLLM) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.requests)
}

// TestCompactNowDoesNotReplayPreCompactionHistory guards the regression where
// /compact rewrote the session file but the cached cortex session kept the
// pre-compaction messages, so the next turn sent both the summary and the full
// old history to the model.
//
// The conversation is built through real turns (not by writing the store
// directly) so the cortex session's in-memory engine holds the same long
// history the store does — the exact state a live /compact runs against.
func TestCompactNowDoesNotReplayPreCompactionHistory(t *testing.T) {
	llm := &summaryMockLLM{reply: "SUMMARY: user asked to seed messages."}
	srv := llm.server(t)
	rt := newTestRuntime(t, srv.URL+"/v1")
	sid := rt.ActiveSessionID()
	if sid == "" {
		t.Fatal("empty session id")
	}

	// Build a long live conversation: 40 messages of ~15k tokens each, well
	// beyond the provider's retention window, so /compact actually folds them.
	pad := strings.Repeat("x", 60000)
	for i := 0; i < 20; i++ {
		if err := rt.Agent.RunTurn(context.Background(), "seed message "+pad); err != nil {
			t.Fatal(err)
		}
	}
	data, err := store.LoadSession(rt.Store.Dir, sid)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Messages) < 40 {
		t.Fatalf("expected a long history before compaction, got %d messages", len(data.Messages))
	}

	if !rt.CompactNow(context.Background(), "") {
		t.Fatal("CompactNow reported nothing compacted")
	}
	data, err = store.LoadSession(rt.Store.Dir, sid)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(data.Summary) == "" {
		t.Fatal("summary was not persisted")
	}
	if len(data.Messages) >= 40 {
		t.Fatalf("stored history was not compacted: %d messages", len(data.Messages))
	}

	before := llm.count()
	if err := rt.Agent.RunTurn(context.Background(), "second turn"); err != nil {
		t.Fatal(err)
	}
	if llm.count() <= before {
		t.Fatal("no model request for the follow-up turn")
	}
	req := llm.lastRequest()
	joined := ""
	historyMsgs := 0
	for _, m := range req {
		content, _ := m["content"].(string)
		joined += content + "\n"
		if role, _ := m["role"].(string); role == "user" || role == "assistant" {
			historyMsgs++
		}
	}
	if !strings.Contains(joined, "SUMMARY:") {
		t.Fatalf("compaction summary missing from follow-up request: %q", joined)
	}
	// The kept tail may still contain seeded messages: cortex keeps at least
	// KeepRecentCount (10) and absorbs earlier user messages while they fit the
	// tail token budget, so the exact count depends on message sizes. What must
	// not happen is the full pre-compaction history (40 messages) coming back.
	// Assert against what the compacted store actually holds instead of a magic
	// number: the request may add at most the follow-up user message on top.
	stored, err := store.LoadSession(rt.Store.Dir, sid)
	if err != nil {
		t.Fatal(err)
	}
	keptSeed := 0
	for _, m := range stored.Messages {
		if strings.Contains(m.Content, "seed message") {
			keptSeed++
		}
	}
	seedMsgs := 0
	for _, m := range req {
		content, _ := m["content"].(string)
		if strings.Contains(content, "seed message") {
			seedMsgs++
		}
	}
	if seedMsgs > keptSeed+1 {
		t.Fatalf("pre-compaction history replayed after /compact: %d seeded messages in request, %d kept in store, %d history messages", seedMsgs, keptSeed, historyMsgs)
	}
	if keptSeed >= 40 {
		t.Fatalf("store was not compacted: %d seeded messages kept", keptSeed)
	}
}
