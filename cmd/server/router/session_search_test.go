package router_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/xichan96/majortom/internal/appdto"
)

// TestSearchSessionsAPI covers GET /api/sessions/search: a full-text query over the persisted
// sessions, including the field filter, the limit and the blank-query short circuit.
func TestSearchSessionsAPI(t *testing.T) {
	srv, _ := newSettingsTestServer(t)

	// Create a session and give it some searchable content.
	status, body := doJSON(t, http.MethodPost, srv.URL+"/api/sessions", map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("create session: %d %s", status, body)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &created); err != nil || created.ID == "" {
		t.Fatalf("decode created session: %v (%s)", err, body)
	}
	status, body = doJSON(t, http.MethodPatch, srv.URL+"/api/sessions/"+created.ID, map[string]any{
		"title": "spill writer notes",
	})
	if status != http.StatusOK {
		t.Fatalf("rename session: %d %s", status, body)
	}

	// A blank query returns an empty, complete result rather than an error.
	status, body = doJSON(t, http.MethodGet, srv.URL+"/api/sessions/search?q=", nil)
	if status != http.StatusOK {
		t.Fatalf("search blank: %d %s", status, body)
	}
	var blank appdto.SearchResult
	if err := json.Unmarshal(body, &blank); err != nil {
		t.Fatalf("decode blank result: %v (%s)", err, body)
	}
	if len(blank.Hits) != 0 || !blank.Complete {
		t.Fatalf("blank result = %#v, want no hits and complete", blank)
	}

	// The title is searchable and reports the title field.
	q := url.QueryEscape("writer")
	status, body = doJSON(t, http.MethodGet, srv.URL+"/api/sessions/search?q="+q, nil)
	if status != http.StatusOK {
		t.Fatalf("search: %d %s", status, body)
	}
	var res appdto.SearchResult
	if err := json.Unmarshal(body, &res); err != nil {
		t.Fatalf("decode result: %v (%s)", err, body)
	}
	if len(res.Hits) != 1 || res.Hits[0].SessionID != created.ID {
		t.Fatalf("hits = %#v, want the created session", res.Hits)
	}
	if res.Hits[0].Field != appdto.SearchFieldTitle {
		t.Fatalf("field = %q, want title", res.Hits[0].Field)
	}
	if res.Hits[0].Snippet == "" {
		t.Fatal("snippet is empty, want the matched window")
	}

	// Restricting to a field that does not contain the term yields no hits.
	status, body = doJSON(t, http.MethodGet, srv.URL+"/api/sessions/search?q="+q+"&fields=prompt", nil)
	if status != http.StatusOK {
		t.Fatalf("search prompt field: %d %s", status, body)
	}
	if err := json.Unmarshal(body, &res); err != nil {
		t.Fatalf("decode result: %v (%s)", err, body)
	}
	if len(res.Hits) != 0 {
		t.Fatalf("hits = %#v, want none when the field filter excludes the match", res.Hits)
	}

	// A malformed limit is rejected instead of silently ignored.
	status, body = doJSON(t, http.MethodGet, srv.URL+"/api/sessions/search?q="+q+"&limit=abc", nil)
	if status != http.StatusBadRequest {
		t.Fatalf("search bad limit: %d %s, want 400", status, body)
	}
}

// TestSearchSessionsAPIWorkspaceScope covers the workspace parameter: a session that was moved
// to a working directory with /cd only shows up when the query is scoped to that directory.
func TestSearchSessionsAPIWorkspaceScope(t *testing.T) {
	srv, _ := newSettingsTestServer(t)

	status, body := doJSON(t, http.MethodPost, srv.URL+"/api/sessions", map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("create session: %d %s", status, body)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &created); err != nil || created.ID == "" {
		t.Fatalf("decode created session: %v (%s)", err, body)
	}
	status, body = doJSON(t, http.MethodPatch, srv.URL+"/api/sessions/"+created.ID, map[string]any{
		"title": "scoped needle session",
	})
	if status != http.StatusOK {
		t.Fatalf("rename session: %d %s", status, body)
	}

	q := url.QueryEscape("needle")
	count := func(extra string) int {
		t.Helper()
		status, body := doJSON(t, http.MethodGet, srv.URL+"/api/sessions/search?q="+q+extra, nil)
		if status != http.StatusOK {
			t.Fatalf("search%s: %d %s", extra, status, body)
		}
		var res appdto.SearchResult
		if err := json.Unmarshal(body, &res); err != nil {
			t.Fatalf("decode result: %v (%s)", err, body)
		}
		return len(res.Hits)
	}

	if got := count(""); got != 1 {
		t.Fatalf("unscoped hits = %d, want 1", got)
	}
	// The session was never /cd-ed, so scoping to the runtime's current workspace excludes it.
	if got := count("&workspace=current"); got != 0 {
		t.Fatalf("scoped hits = %d, want 0 for a session in another workspace", got)
	}
	// An unknown workspace matches nothing either.
	if got := count("&workspace=" + url.QueryEscape(t.TempDir())); got != 0 {
		t.Fatalf("hits = %d, want 0 for an unrelated workspace", got)
	}
}
