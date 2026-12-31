package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/xichan96/majortom/internal/app/agent/adapters/store"
)

func TestFallbackSessionTitle(t *testing.T) {
	cases := []struct {
		name string
		data store.SessionData
		want string
	}{
		{"first user message", store.SessionData{Messages: []store.Msg{{Role: "assistant", Content: "x"}, {Role: "user", Content: "检查磁盘"}}}, "检查磁盘"},
		{"skips empty", store.SessionData{Messages: []store.Msg{{Role: "user", Content: "  "}, {Role: "user", Content: "看日志"}}}, "看日志"},
		{"no user message", store.SessionData{Messages: []store.Msg{{Role: "assistant", Content: "x"}}}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := fallbackSessionTitle(tc.data); got != tc.want {
				t.Fatalf("fallbackSessionTitle = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSanitizeGeneratedTitle(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"plain", "磁盘巡检", "磁盘巡检"},
		{"first line only", "\n**磁盘巡检**\n解释一下", "磁盘巡检"},
		{"strips quotes", "  \"磁盘巡检\"  ", "磁盘巡检"},
		{"strips heading", "## 磁盘巡检", "磁盘巡检"},
		{"collapses spaces", "磁盘   巡检", "磁盘 巡检"},
		{"empty", "   \n  ", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sanitizeGeneratedTitle(tc.in); got != tc.want {
				t.Fatalf("sanitizeGeneratedTitle(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
	long := strings.Repeat("长", 200)
	if got := sanitizeGeneratedTitle(long); len([]rune(got)) != maxSessionTitleRunes {
		t.Fatalf("long title runes = %d, want %d", len([]rune(got)), maxSessionTitleRunes)
	}
}

func TestTitleInputBounded(t *testing.T) {
	data := store.SessionData{Messages: []store.Msg{
		{Role: "user", Content: "first"},
		{Role: "assistant", Content: "ignored"},
		{Role: "user", Content: strings.Repeat("x", 100)},
	}}
	got := titleInput(data, 20)
	if len(got) > 20 {
		t.Fatalf("titleInput length = %d, want <= 20", len(got))
	}
	if strings.Contains(got, "ignored") {
		t.Fatalf("assistant message leaked into title input: %q", got)
	}
}

// titleMockLLM serves a non-streaming chat completion with the given content.
func titleMockLLM(t *testing.T, reply func(r *http.Request) string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		content := reply(r)
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": content}}}})
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: " + string(b) + "\n\ndata: [DONE]\n\n"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestGenerateTitleCallsModel(t *testing.T) {
	llm := titleMockLLM(t, func(*http.Request) string { return "**磁盘巡检**\n说明" })
	rt := newTestRuntime(t, llm.URL+"/v1")
	rt.Config.TitleGeneration = true
	got, err := rt.generateTitle(context.Background(), "检查磁盘")
	if err != nil {
		t.Fatalf("generateTitle: %v", err)
	}
	if got != "磁盘巡检" {
		t.Fatalf("generateTitle = %q, want 磁盘巡检", got)
	}
}

func TestRefreshSessionTitleWritesFallbackAndProviderTitle(t *testing.T) {
	llm := titleMockLLM(t, func(*http.Request) string { return "磁盘巡检" })
	rt := newTestRuntime(t, llm.URL+"/v1")
	rt.Config.TitleGeneration = true
	id, err := store.NewSessionFile(rt.Store.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSession(rt.Store.Dir, store.SessionData{ID: id, Messages: []store.Msg{{Role: "user", Content: "检查 web-01 磁盘"}}}); err != nil {
		t.Fatal(err)
	}
	title, err := rt.RefreshSessionTitle(context.Background(), id, false)
	if err != nil {
		t.Fatalf("RefreshSessionTitle: %v", err)
	}
	if title != "磁盘巡检" {
		t.Fatalf("title = %q, want 磁盘巡检", title)
	}
	data, err := store.LoadSession(rt.Store.Dir, id)
	if err != nil {
		t.Fatal(err)
	}
	if data.Title != "磁盘巡检" || data.TitleSource != store.TitleSourceProvider {
		t.Fatalf("stored title = %+v", data)
	}
}

func TestRefreshSessionTitleKeepsUserPinUnlessForced(t *testing.T) {
	llm := titleMockLLM(t, func(*http.Request) string { return "模型标题" })
	rt := newTestRuntime(t, llm.URL+"/v1")
	rt.Config.TitleGeneration = true
	id, err := store.NewSessionFile(rt.Store.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSession(rt.Store.Dir, store.SessionData{ID: id, Messages: []store.Msg{{Role: "user", Content: "检查磁盘"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RenameSession(rt.Store.Dir, id, "我的名字"); err != nil {
		t.Fatal(err)
	}
	title, err := rt.RefreshSessionTitle(context.Background(), id, false)
	if err != nil {
		t.Fatal(err)
	}
	if title != "我的名字" {
		t.Fatalf("pinned title overwritten: %q", title)
	}
	title, err = rt.RefreshSessionTitle(context.Background(), id, true)
	if err != nil {
		t.Fatal(err)
	}
	if title != "模型标题" {
		t.Fatalf("forced refresh = %q, want 模型标题", title)
	}
}

func TestRefreshSessionTitleFallsBackWhenModelFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	rt := newTestRuntime(t, srv.URL+"/v1")
	rt.Config.TitleGeneration = true
	id, err := store.NewSessionFile(rt.Store.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSession(rt.Store.Dir, store.SessionData{ID: id, Messages: []store.Msg{{Role: "user", Content: "检查磁盘"}}}); err != nil {
		t.Fatal(err)
	}
	title, err := rt.RefreshSessionTitle(context.Background(), id, false)
	if err != nil {
		t.Fatalf("RefreshSessionTitle: %v", err)
	}
	if title != "检查磁盘" {
		t.Fatalf("fallback title = %q, want 检查磁盘", title)
	}
	data, err := store.LoadSession(rt.Store.Dir, id)
	if err != nil {
		t.Fatal(err)
	}
	if data.Title != "检查磁盘" || data.TitleSource != store.TitleSourceFallback {
		t.Fatalf("stored fallback = %+v", data)
	}
}

func TestMaybeGenerateSessionTitleSkipsDisabledAndPinned(t *testing.T) {
	rt := newTestRuntime(t, "")
	id, err := store.NewSessionFile(rt.Store.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSession(rt.Store.Dir, store.SessionData{ID: id, Messages: []store.Msg{{Role: "user", Content: "检查磁盘"}}}); err != nil {
		t.Fatal(err)
	}
	rt.setActiveSessionID(id)
	rt.Config.TitleGeneration = false
	rt.maybeGenerateSessionTitle()
	if data, _ := store.LoadSession(rt.Store.Dir, id); data.Title != "" {
		t.Fatalf("disabled title generation wrote %q", data.Title)
	}

	// 用户 pin 后不再生成，也不写 fallback。
	rt.Config.TitleGeneration = true
	if _, err := store.RenameSession(rt.Store.Dir, id, "我的名字"); err != nil {
		t.Fatal(err)
	}
	rt.maybeGenerateSessionTitle()
	time.Sleep(20 * time.Millisecond)
	if data, _ := store.LoadSession(rt.Store.Dir, id); data.Title != "我的名字" || data.TitleSource != store.TitleSourceUser {
		t.Fatalf("pinned title changed: %+v", data)
	}
}
