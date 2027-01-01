package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

// TestSearchSessionsIndexesThinking covers the thinking field: it is off by default (the
// default field set does not include it) but searchable when asked for explicitly.
func TestSearchSessionsIndexesThinking(t *testing.T) {
	root := t.TempDir()
	newSearchTestSession(t, root, "s1", []Msg{
		{Role: "user", Content: "hello"},
		{Role: "assistant", Content: "the answer", Thinking: "consider the spill writer carefully"},
	})

	if hits := SearchSessions(root, "spill", nil, 0).Hits; len(hits) != 0 {
		t.Fatalf("hits = %#v, want none: thinking is not in the default field set", hits)
	}
	res := SearchSessions(root, "spill", []string{"thinking"}, 0)
	if len(res.Hits) != 1 || res.Hits[0].Field != "thinking" {
		t.Fatalf("hits = %#v, want a thinking hit", res.Hits)
	}
}

// TestAttachSessionThinkingPersistsAndIndexes covers the write path that records the reasoning
// stream of a finished turn on the trailing assistant messages.
func TestAttachSessionThinkingPersistsAndIndexes(t *testing.T) {
	root := t.TempDir()
	newSearchTestSession(t, root, "s1", []Msg{
		{Role: "user", Content: "question"},
		{Role: "assistant", Content: "answer"},
	})
	AttachSessionThinking(root, "s1", "  reasoning about needles  ")

	data, err := LoadSession(root, "s1")
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if got := data.Messages[1].Thinking; got != "reasoning about needles" {
		t.Fatalf("thinking = %q, want the trimmed reasoning text", got)
	}
	if got := data.Messages[0].Thinking; got != "" {
		t.Fatalf("user message thinking = %q, want it untouched", got)
	}
	if hits := SearchSessions(root, "needles", []string{"thinking"}, 0).Hits; len(hits) != 1 {
		t.Fatalf("hits = %#v, want s1 via the thinking field", hits)
	}

	// A second attach must not duplicate the text onto the same message.
	AttachSessionThinking(root, "s1", "more reasoning")
	data, err = LoadSession(root, "s1")
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if got := data.Messages[1].Thinking; got != "reasoning about needles" {
		t.Fatalf("thinking = %q, want the first attach kept", got)
	}
}

// TestSearchSessionsWorkspaceScope covers the workspace filter: a query scoped to one working
// directory only returns the sessions that belong to it.
func TestSearchSessionsWorkspaceScope(t *testing.T) {
	root := t.TempDir()
	wsA := filepath.Join(t.TempDir(), "project-a")
	wsB := filepath.Join(t.TempDir(), "project-b")
	for _, tc := range []struct{ id, ws string }{{"s1", wsA}, {"s2", wsB}} {
		if err := SaveSession(root, SessionData{
			ID:        tc.id,
			Workspace: tc.ws,
			Messages:  []Msg{{Role: "user", Content: "shared token needle"}},
		}); err != nil {
			t.Fatalf("SaveSession(%s): %v", tc.id, err)
		}
	}

	all := SearchSessionsWithOptions(root, "needle", SearchOptions{})
	if len(all.Hits) != 2 {
		t.Fatalf("hits = %#v, want both sessions without a scope", all.Hits)
	}
	scoped := SearchSessionsWithOptions(root, "needle", SearchOptions{Workspace: wsA})
	if len(scoped.Hits) != 1 || scoped.Hits[0].SessionID != "s1" {
		t.Fatalf("hits = %#v, want only s1 in workspace A", scoped.Hits)
	}
	// A trailing separator spells the same directory.
	if hits := SearchSessionsWithOptions(root, "needle", SearchOptions{Workspace: wsA + string(os.PathSeparator)}).Hits; len(hits) != 1 {
		t.Fatalf("hits = %#v, want the trailing-separator spelling to match", hits)
	}
	if hits := SearchSessionsWithOptions(root, "needle", SearchOptions{Workspace: filepath.Join(t.TempDir(), "elsewhere")}).Hits; len(hits) != 0 {
		t.Fatalf("hits = %#v, want none for an unrelated workspace", hits)
	}
}

// TestSearchSessionsWorkspaceFollowsWorkspaceChange covers the index refresh when a session
// switches working directory: the scope must follow the new value.
func TestSearchSessionsWorkspaceFollowsWorkspaceChange(t *testing.T) {
	root := t.TempDir()
	wsA := filepath.Join(t.TempDir(), "project-a")
	wsB := filepath.Join(t.TempDir(), "project-b")
	newSearchTestSession(t, root, "s1", []Msg{{Role: "user", Content: "movable needle"}})
	if err := SaveSessionWorkspace(root, "s1", wsA); err != nil {
		t.Fatalf("SaveSessionWorkspace: %v", err)
	}
	if hits := SearchSessionsWithOptions(root, "needle", SearchOptions{Workspace: wsA}).Hits; len(hits) != 1 {
		t.Fatalf("hits = %#v, want s1 in workspace A", hits)
	}
	if err := SaveSessionWorkspace(root, "s1", wsB); err != nil {
		t.Fatalf("SaveSessionWorkspace: %v", err)
	}
	if hits := SearchSessionsWithOptions(root, "needle", SearchOptions{Workspace: wsA}).Hits; len(hits) != 0 {
		t.Fatalf("hits = %#v, want none in workspace A after the move", hits)
	}
	if hits := SearchSessionsWithOptions(root, "needle", SearchOptions{Workspace: wsB}).Hits; len(hits) != 1 {
		t.Fatalf("hits = %#v, want s1 in workspace B after the move", hits)
	}
}

// TestSearchSessionsTimeoutReturnsPartialResults covers the query deadline: when the sync
// cannot finish in time the query still returns the already-indexed part and flags the result
// as incomplete instead of blocking.
func TestSearchSessionsTimeoutReturnsPartialResults(t *testing.T) {
	root := t.TempDir()
	newSearchTestSession(t, root, "s1", []Msg{{Role: "user", Content: "deadline needle"}})
	// Warm the index so the document is in memory before the timed query.
	if hits := SearchSessions(root, "deadline", nil, 0).Hits; len(hits) != 1 {
		t.Fatalf("hits = %#v, want s1", hits)
	}
	// A deadline in the past makes the sync bail out immediately; the query must still
	// return the indexed hit and report that it is not complete.
	res := SearchSessionsWithOptions(root, "deadline", SearchOptions{Timeout: time.Nanosecond, Sync: true})
	if len(res.Hits) != 1 {
		t.Fatalf("hits = %#v, want the already-indexed hit", res.Hits)
	}
	if res.Complete {
		t.Fatal("complete = true, want false when the sync hit the deadline")
	}
}

// waitForSearchIndex polls until cond holds or the deadline expires. The background worker
// reconciles asynchronously, so a test cannot assert on it right after the write.
func waitForSearchIndex(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out waiting for the search index to catch up")
}

// TestSearchSessionsQueryDoesNotBlockOnPendingIndex covers the read path of a cold index: the
// query answers from what is indexed and flags the result incomplete, while the background
// worker reconciles the rest.
func TestSearchSessionsQueryDoesNotBlockOnPendingIndex(t *testing.T) {
	root := t.TempDir()
	defer searchIndexStopWorker(root)
	newSearchTestSession(t, root, "s1", []Msg{{Role: "user", Content: "cold index needle"}})

	// Drop the in-memory index so the next query starts from an empty one, as a fresh process
	// would.
	searchIndexes.mu.Lock()
	delete(searchIndexes.byDir, searchIndexKey(root))
	searchIndexes.mu.Unlock()

	// The query must not reconcile the index itself: it returns what it has (nothing) and
	// reports the result as incomplete instead of scanning the session directory.
	res := SearchSessionsWithOptions(root, "needle", SearchOptions{})
	if res.Complete {
		t.Fatal("complete = true, want false while the index is still catching up")
	}

	// The background worker picks the session up without another query.
	waitForSearchIndex(t, func() bool {
		return len(SearchSessionsWithOptions(root, "needle", SearchOptions{}).Hits) == 1
	})
	if res := SearchSessionsWithOptions(root, "needle", SearchOptions{}); !res.Complete {
		t.Fatal("complete = false, want true once the worker has reconciled the index")
	}
}

// TestSearchSessionsWorkerIndexesExternalWrite covers the change the write path cannot see: a
// session file written by another process must reach the index without a query in between.
func TestSearchSessionsWorkerIndexesExternalWrite(t *testing.T) {
	root := t.TempDir()
	defer searchIndexStopWorker(root)
	newSearchTestSession(t, root, "s1", []Msg{{Role: "user", Content: "first body"}})
	// Warm the index so the file is indexed at its current revision.
	if hits := SearchSessions(root, "first", nil, 0).Hits; len(hits) != 1 {
		t.Fatalf("hits = %#v, want s1", hits)
	}

	// Rewrite the session file behind the cache's back, the way a second process would.
	data := SessionData{ID: "s1", Messages: []Msg{{Role: "user", Content: "external write needle"}}}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	path, err := sessionFilePath(root, "s1")
	if err != nil {
		t.Fatalf("sessionFilePath: %v", err)
	}
	if err := writeFileForTest(path, string(raw)); err != nil {
		t.Fatalf("rewrite session: %v", err)
	}
	searchIndexNotify(root)

	waitForSearchIndex(t, func() bool {
		return len(SearchSessionsWithOptions(root, "needle", SearchOptions{}).Hits) == 1
	})
}

// TestSearchSessionsWorkerDropsDeletedFile covers the other half of the reconciliation: a
// session file removed on disk must leave the index without a query in between.
func TestSearchSessionsWorkerDropsDeletedFile(t *testing.T) {
	root := t.TempDir()
	defer searchIndexStopWorker(root)
	newSearchTestSession(t, root, "s1", []Msg{{Role: "user", Content: "vanishing needle"}})
	if hits := SearchSessions(root, "vanishing", nil, 0).Hits; len(hits) != 1 {
		t.Fatalf("hits = %#v, want s1", hits)
	}
	path, err := sessionFilePath(root, "s1")
	if err != nil {
		t.Fatalf("sessionFilePath: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove session file: %v", err)
	}
	searchIndexNotify(root)

	waitForSearchIndex(t, func() bool {
		return len(SearchSessionsWithOptions(root, "vanishing", SearchOptions{}).Hits) == 0
	})
}
