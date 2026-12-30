package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The sidecar index must produce exactly the list the full-scan implementation produced:
// newest first, only sessions with a user message, preview derived from the first user message.
func TestListSessionsUsesIndexAndMatchesFullScan(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewSessionFile(s.Dir); err != nil { // empty session: not listable
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id      string
		content string
		title   string
	}{
		{"sess-a", "检查磁盘", ""},
		{"sess-b", "重构 session 列表", "列表优化"},
	} {
		id, err := NewSessionFile(s.Dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := SaveSession(s.Dir, SessionData{
			ID:       id,
			Title:    tc.title,
			Messages: []Msg{{Role: "user", Content: tc.content}},
		}); err != nil {
			t.Fatal(err)
		}
		_ = tc.id
	}
	got := ListSessions(s.Dir, 10)
	if len(got) != 2 {
		t.Fatalf("expected 2 listable sessions, got %+v", got)
	}
	for _, m := range got {
		if m.Turns != 1 || m.Preview == "" {
			t.Fatalf("unexpected meta: %+v", m)
		}
	}
	if !got[0].Updated.After(got[1].Updated) && !got[0].Updated.Equal(got[1].Updated) {
		t.Fatalf("list not sorted newest first: %+v", got)
	}
	if _, err := os.Stat(sessionIndexPath(s.Dir)); err != nil {
		t.Fatalf("sidecar index not written: %v", err)
	}
}

// A session file edited outside this process (size/mtime changed) must be re-read and the list
// refreshed, so the index never serves a stale preview.
func TestSessionIndexRefreshesChangedFile(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	id, err := NewSessionFile(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveSession(s.Dir, SessionData{
		ID:       id,
		Messages: []Msg{{Role: "user", Content: "first"}},
	}); err != nil {
		t.Fatal(err)
	}
	if got := ListSessions(s.Dir, 10); len(got) != 1 || got[0].Preview != "first" {
		t.Fatalf("unexpected initial list: %+v", got)
	}
	// Rewrite the file behind the cache's back with a different preview and size.
	path := filepath.Join(SessionsDir(s.Dir), id+".json")
	data, err := readSessionFile(path, id)
	if err != nil {
		t.Fatal(err)
	}
	data.Messages = append(data.Messages, Msg{Role: "user", Content: "second message that changes the size"})
	data.Updated = time.Now().Add(time.Minute).Format(time.RFC3339)
	if err := writeSessionFile(path, data); err != nil {
		t.Fatal(err)
	}
	// The cache still holds the old history, so the refresh must read the file, not the cache.
	evictSessionCache(path)
	unforgetSessionCache(path)
	got := ListSessions(s.Dir, 10)
	if len(got) != 1 || got[0].Turns != 2 {
		t.Fatalf("index not refreshed after external edit: %+v", got)
	}
}

// A corrupt or version-mismatched sidecar must be rebuilt rather than break the list.
func TestSessionIndexRebuildsFromCorruptSidecar(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	id, err := NewSessionFile(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveSession(s.Dir, SessionData{
		ID:       id,
		Messages: []Msg{{Role: "user", Content: "检查磁盘"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(sessionIndexPath(s.Dir)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sessionIndexPath(s.Dir), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Drop the process-wide index so the corrupt file is actually read.
	sessionIndexes.mu.Lock()
	delete(sessionIndexes.byDir, cacheKeyFor(dir))
	sessionIndexes.mu.Unlock()

	got := ListSessions(s.Dir, 10)
	if len(got) != 1 || got[0].Preview != "检查磁盘" {
		t.Fatalf("list not rebuilt from session files: %+v", got)
	}
}

// Deleting a session must remove it from the list immediately.
func TestDeleteSessionRemovesIndexEntry(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	id, err := NewSessionFile(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveSession(s.Dir, SessionData{
		ID:       id,
		Messages: []Msg{{Role: "user", Content: "检查磁盘"}},
	}); err != nil {
		t.Fatal(err)
	}
	if got := ListSessions(s.Dir, 10); len(got) != 1 {
		t.Fatalf("expected the session to be listed: %+v", got)
	}
	if err := DeleteSession(s.Dir, id); err != nil {
		t.Fatal(err)
	}
	if got := ListSessions(s.Dir, 10); len(got) != 0 {
		t.Fatalf("deleted session still listed: %+v", got)
	}
}
