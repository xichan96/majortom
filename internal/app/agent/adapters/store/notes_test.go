package store

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestNoteStoreSaveSearchRead(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	path, err := s.Save(Note{
		Kind:      "runbook",
		Name:      "nginx 502 troubleshooting",
		AppliesTo: "web-01",
		Content:   "check upstream and nginx -t, then look at error.log",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(path, filepath.Join("runbooks", "nginx-502-troubleshooting.md")) {
		t.Fatalf("unexpected path: %s", path)
	}
	n, err := s.Read("runbooks", "nginx 502 troubleshooting")
	if err != nil || n.AppliesTo != "web-01" || !strings.Contains(n.Content, "upstream") {
		t.Fatalf("unexpected note: %+v err=%v", n, err)
	}
	notes := s.Search("nginx 502", 5)
	if len(notes) == 0 || notes[0].Name != "nginx-502-troubleshooting" {
		t.Fatalf("search failed: %+v", notes)
	}
	if recall := s.Recall("web-01 nginx", 3, 100); !strings.Contains(recall, "runbooks/nginx-502-troubleshooting") {
		t.Fatalf("recall unexpected: %q", recall)
	}
	if _, err := s.Save(Note{Kind: "badkind", Name: "x", Content: "y"}); err == nil {
		t.Fatal("expected error for bad kind")
	}
}

func TestRoutingStorePersistsMessages(t *testing.T) {
	dir := t.TempDir()
	if _, err := NewSessionFile(dir); err != nil {
		t.Fatal(err)
	}
	id, err := NewSessionFile(dir)
	if err != nil {
		t.Fatal(err)
	}
	rs := NewRoutingStore(dir, 10)
	ctx := WithSessionID(t.Context(), id)
	if err := rs.AddMessage(ctx, MsgToCortex(Msg{Role: "user", Content: "hello"})); err != nil {
		t.Fatal(err)
	}
	if err := rs.SaveSummary(ctx, "summary"); err != nil {
		t.Fatal(err)
	}
	msgs, err := rs.GetMessages(ctx, 0)
	if err != nil || len(msgs) != 1 || msgs[0].Content != "hello" {
		t.Fatalf("messages = %+v err=%v", msgs, err)
	}
	if sum, err := rs.LoadSummary(ctx); err != nil || sum != "summary" {
		t.Fatalf("summary = %q err=%v", sum, err)
	}
	data, err := LoadSession(dir, id)
	if err != nil || len(data.Messages) != 1 || data.Summary != "summary" {
		t.Fatalf("session file = %+v err=%v", data, err)
	}
	if err := rs.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if n, _ := rs.StoredMessageCount(ctx); n != 0 {
		t.Fatalf("stored count after clear = %d", n)
	}
}
