package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDeleteSessionRemovesFilesAndCache(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	id, err := NewSessionFile(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	md := filepath.Join(SessionsDir(s.Dir), id+".md")
	if err := os.WriteFile(md, []byte("# log\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveSession(s.Dir, SessionData{ID: id, Messages: []Msg{{Role: "user", Content: "hi"}}}); err != nil {
		t.Fatal(err)
	}
	if len(ListSessions(s.Dir, 10)) == 0 {
		t.Fatal("session not listed before delete")
	}

	if err := DeleteSession(s.Dir, id); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if SessionExists(s.Dir, id) {
		t.Fatal("session file still exists after delete")
	}
	if _, err := os.Stat(md); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("markdown log not removed: %v", err)
	}
	if got := ListSessions(s.Dir, 10); len(got) != 0 {
		t.Fatalf("deleted session still listed: %+v", got)
	}
	// A pending write-behind flush must not resurrect the deleted session.
	FlushAllSessions()
	if SessionExists(s.Dir, id) {
		t.Fatal("flush resurrected the deleted session file")
	}
	if _, err := LoadSession(s.Dir, id); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("load after delete: %v", err)
	}
	if err := DeleteSession(s.Dir, id); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestDeleteSessionRejectsInvalidID(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", "../etc/passwd", "a/b"} {
		if err := DeleteSession(s.Dir, id); err == nil {
			t.Fatalf("expected error for id %q", id)
		}
	}
}

func TestNewSessionFileWorksAfterDelete(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id, err := NewSessionFile(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := DeleteSession(s.Dir, id); err != nil {
		t.Fatal(err)
	}
	// The id allocation loop may reuse the deleted id (second granularity); the tombstone must be
	// cleared so the reused session can be saved and listed again.
	next, err := NewSessionFile(s.Dir)
	if err != nil {
		t.Fatalf("new session after delete: %v", err)
	}
	if err := SaveSession(s.Dir, SessionData{ID: next, Messages: []Msg{{Role: "user", Content: "again"}}}); err != nil {
		t.Fatalf("save new session: %v", err)
	}
	if len(ListSessions(s.Dir, 10)) != 1 {
		t.Fatalf("new session not listed: %+v", ListSessions(s.Dir, 10))
	}
}
