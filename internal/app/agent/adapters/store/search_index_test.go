package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newSearchTestSession writes one session with the given messages so the search index has
// something to chew on.
func newSearchTestSession(t *testing.T, root, id string, msgs []Msg) {
	t.Helper()
	if err := SaveSession(root, SessionData{ID: id, Messages: msgs}); err != nil {
		t.Fatalf("SaveSession(%s): %v", id, err)
	}
}

// writeFileForTest overwrites a file, creating its parent directory.
func writeFileForTest(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o600)
}

func TestSearchSessionsMatchesEveryTerm(t *testing.T) {
	root := t.TempDir()
	newSearchTestSession(t, root, "s1", []Msg{
		{Role: "user", Content: "how do I spill tool results to disk"},
		{Role: "assistant", Content: "the spill writer keeps a head/tail preview"},
	})
	newSearchTestSession(t, root, "s2", []Msg{
		{Role: "user", Content: "unrelated question about permissions"},
	})

	res := SearchSessions(root, "spill preview", nil, 0)
	if len(res.Hits) != 1 || res.Hits[0].SessionID != "s1" {
		t.Fatalf("hits = %#v, want only s1", res.Hits)
	}
	if !res.Complete {
		t.Fatal("result should be complete")
	}
	if res.Total != 1 {
		t.Fatalf("total = %d, want 1", res.Total)
	}

	// Both terms must match: "spill" is in s1 but "permissions" is not.
	if hits := SearchSessions(root, "spill permissions", nil, 0).Hits; len(hits) != 0 {
		t.Fatalf("hits = %#v, want none (terms are ANDed)", hits)
	}
}

func TestSearchSessionsFindsCJKTerms(t *testing.T) {
	root := t.TempDir()
	newSearchTestSession(t, root, "s1", []Msg{
		{Role: "user", Content: "工具结果落盘之后怎么取回"},
	})

	// A two-character CJK term goes through the character-pair posting list.
	res := SearchSessions(root, "落盘", nil, 0)
	if len(res.Hits) != 1 || res.Hits[0].SessionID != "s1" {
		t.Fatalf("hits = %#v, want s1 for a 2-rune CJK query", res.Hits)
	}
	if res.Hits[0].Field != "prompt" {
		t.Fatalf("field = %q, want prompt", res.Hits[0].Field)
	}
	// A single CJK character falls back to the linear scan.
	if hits := SearchSessions(root, "盘", nil, 0).Hits; len(hits) != 1 {
		t.Fatalf("hits = %#v, want s1 for a 1-rune CJK query", hits)
	}
	// A three-character CJK term goes through the trigram table.
	if hits := SearchSessions(root, "工具结", nil, 0).Hits; len(hits) != 1 {
		t.Fatalf("hits = %#v, want s1 for a 3-rune CJK query", hits)
	}
}

func TestSearchSessionsFoldsWidthAndCase(t *testing.T) {
	root := t.TempDir()
	newSearchTestSession(t, root, "s1", []Msg{
		{Role: "user", Content: "Set the OUTPUTBUFFERSIZE"},
	})
	// Full-width ASCII folds to half-width, and the query is lower-cased.
	res := SearchSessions(root, "ｏｕｔｐｕｔｂｕｆｆｅｒｓｉｚｅ", nil, 0)
	if len(res.Hits) != 1 {
		t.Fatalf("hits = %#v, want s1 via NFKC + case folding", res.Hits)
	}
}

func TestSearchSessionsFieldFilterAndWeights(t *testing.T) {
	root := t.TempDir()
	newSearchTestSession(t, root, "s1", []Msg{
		{Role: "user", Content: "alpha in the prompt"},
		{Role: "assistant", Content: "alpha in the response"},
	})
	newSearchTestSession(t, root, "s2", []Msg{
		{Role: "user", Content: "nothing here"},
		{Role: "assistant", Content: "alpha", ToolCalls: []ToolCall{{Name: "Grep", Arguments: []byte(`{"pattern":"alpha"}`)}}},
	})

	all := SearchSessions(root, "alpha", nil, 0)
	if len(all.Hits) != 2 {
		t.Fatalf("hits = %#v, want both sessions", all.Hits)
	}
	// The prompt field outranks the response field, so s1 sorts first.
	if all.Hits[0].SessionID != "s1" {
		t.Fatalf("first hit = %q, want s1 (prompt weight > response weight)", all.Hits[0].SessionID)
	}

	// Restricting to the tool-call field leaves only s2.
	onlyTools := SearchSessions(root, "alpha", []string{"tool-call"}, 0)
	if len(onlyTools.Hits) != 1 || onlyTools.Hits[0].SessionID != "s2" {
		t.Fatalf("hits = %#v, want only s2 in the tool-call field", onlyTools.Hits)
	}
	if onlyTools.Hits[0].Field != "tool-call" {
		t.Fatalf("field = %q, want tool-call", onlyTools.Hits[0].Field)
	}
}

func TestSearchSessionsTitleIsSearchableAndRenamingUpdatesIndex(t *testing.T) {
	root := t.TempDir()
	newSearchTestSession(t, root, "s1", []Msg{{Role: "user", Content: "hello"}})

	if hits := SearchSessions(root, "hello", nil, 0).Hits; len(hits) != 1 {
		t.Fatalf("hits = %#v, want s1", hits)
	}
	if _, err := RenameSession(root, "s1", "Spill writer notes"); err != nil {
		t.Fatalf("RenameSession: %v", err)
	}
	res := SearchSessions(root, "writer", nil, 0)
	if len(res.Hits) != 1 || res.Hits[0].Field != "title" {
		t.Fatalf("hits = %#v, want a title hit after rename", res.Hits)
	}
	// The old title text must not linger in the postings.
	if hits := SearchSessions(root, "hello", nil, 0).Hits; len(hits) != 1 {
		t.Fatalf("hits = %#v, want s1 still findable by its prompt", hits)
	}
}

func TestSearchSessionsDropsDeletedSessions(t *testing.T) {
	root := t.TempDir()
	newSearchTestSession(t, root, "s1", []Msg{{Role: "user", Content: "unique-token-xyz"}})
	if hits := SearchSessions(root, "unique-token-xyz", nil, 0).Hits; len(hits) != 1 {
		t.Fatalf("hits = %#v, want s1", hits)
	}
	if err := DeleteSession(root, "s1"); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if hits := SearchSessions(root, "unique-token-xyz", nil, 0).Hits; len(hits) != 0 {
		t.Fatalf("hits = %#v, want none after delete", hits)
	}
}

func TestSearchSessionsRebuildsCorruptIndex(t *testing.T) {
	root := t.TempDir()
	newSearchTestSession(t, root, "s1", []Msg{{Role: "user", Content: "rebuild me"}})

	// Populate the index, then corrupt the on-disk file and drop the in-memory copy so the
	// next query has to reload it.
	if hits := SearchSessions(root, "rebuild", nil, 0).Hits; len(hits) != 1 {
		t.Fatalf("hits = %#v, want s1", hits)
	}
	if err := writeFileForTest(searchIndexPath(root), "{not json"); err != nil {
		t.Fatalf("corrupt index: %v", err)
	}
	searchIndexes.mu.Lock()
	delete(searchIndexes.byDir, root)
	searchIndexes.mu.Unlock()

	if hits := SearchSessions(root, "rebuild", nil, 0).Hits; len(hits) != 1 {
		t.Fatalf("hits = %#v, want s1 after rebuilding a corrupt index", hits)
	}
}

func TestSearchSessionsSnippetHighlights(t *testing.T) {
	root := t.TempDir()
	body := strings.Repeat("padding ", 40) + "the needle is here " + strings.Repeat("trailing ", 40)
	newSearchTestSession(t, root, "s1", []Msg{{Role: "user", Content: body}})

	res := SearchSessions(root, "needle", nil, 0)
	if len(res.Hits) != 1 {
		t.Fatalf("hits = %#v, want s1", res.Hits)
	}
	hit := res.Hits[0]
	if !strings.Contains(hit.Snippet, "needle") {
		t.Fatalf("snippet = %q, want it to contain the match", hit.Snippet)
	}
	if len(hit.Highlight) == 0 {
		t.Fatalf("highlight = %#v, want at least one range", hit.Highlight)
	}
	// The highlight offsets are UTF-16 units into the snippet, so slicing the snippet with
	// them must yield the matched term.
	h := hit.Highlight[0]
	units := make([]uint16, 0, len(hit.Snippet))
	for _, r := range hit.Snippet {
		if r > 0xFFFF {
			r -= 0x10000
			units = append(units, uint16(0xD800+(r>>10)), uint16(0xDC00+(r&0x3FF)))
			continue
		}
		units = append(units, uint16(r))
	}
	if h.End > len(units) || h.Start < 0 || h.Start >= h.End {
		t.Fatalf("highlight = %#v out of range for snippet of %d units", h, len(units))
	}
	got := string(rune(units[h.Start]))
	if got != "n" {
		t.Fatalf("snippet[%d] = %q, want the start of the match", h.Start, got)
	}
}

func TestSearchSessionsEmptyQueryAndLimit(t *testing.T) {
	root := t.TempDir()
	for _, id := range []string{"s1", "s2", "s3"} {
		newSearchTestSession(t, root, id, []Msg{{Role: "user", Content: "common term " + id}})
	}
	if res := SearchSessions(root, "   ", nil, 0); len(res.Hits) != 0 {
		t.Fatalf("hits = %#v, want none for a blank query", res.Hits)
	}
	res := SearchSessions(root, "common", nil, 2)
	if len(res.Hits) != 2 {
		t.Fatalf("hits = %d, want 2 (limit)", len(res.Hits))
	}
	if res.Total != 3 {
		t.Fatalf("total = %d, want 3 (total ignores the limit)", res.Total)
	}
}

func TestSearchSessionsFreshWritesAreVisible(t *testing.T) {
	root := t.TempDir()
	// A session saved through the cache must be searchable immediately, before the
	// write-behind flush reaches disk.
	newSearchTestSession(t, root, "s1", []Msg{{Role: "user", Content: "brand new session body"}})
	if hits := SearchSessions(root, "brand new", nil, 0).Hits; len(hits) != 1 {
		t.Fatalf("hits = %#v, want s1 right after SaveSession", hits)
	}
}
