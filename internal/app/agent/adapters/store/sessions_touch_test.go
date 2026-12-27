package store

import "testing"

// A brand-new session only becomes visible in the session list once it has a user message, and a
// turn's messages reach the cache before they reach disk. TouchSession must therefore make the
// session appear in ListSessions while the turn is still running.
func TestTouchSessionListsSessionBeforeFlush(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id, err := NewSessionFile(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := ListSessions(s.Dir, 10); len(got) != 0 {
		t.Fatalf("empty session must not be listed yet: %+v", got)
	}
	// Simulate the cortex memory provider writing the user message into the cache only.
	data, err := LoadSession(s.Dir, id)
	if err != nil {
		t.Fatal(err)
	}
	data.Messages = append(data.Messages, Msg{Role: "user", Content: "检查磁盘"})
	if err := cachedSaveSessionDirty(s.Dir, data); err != nil {
		t.Fatal(err)
	}
	if err := TouchSession(s.Dir, id); err != nil {
		t.Fatal(err)
	}
	got := ListSessions(s.Dir, 10)
	if len(got) != 1 || got[0].ID != id {
		t.Fatalf("session not listed after TouchSession: %+v", got)
	}
	if got[0].Preview != "检查磁盘" {
		t.Fatalf("unexpected preview: %+v", got[0])
	}
}

// cachedSaveSessionDirty stores the data in the cache without writing it to disk, mimicking the
// per-step append path of a running turn.
func cachedSaveSessionDirty(root string, data SessionData) error {
	entry, err := cacheEntryFor(root, data.ID)
	if err != nil {
		return err
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	entry.data = cloneSessionData(data)
	entry.loaded = true
	entry.dirty = true
	return nil
}
