package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/xichan96/majortom/internal/appdto"
)

// Session full-text search index (docs/designs/harness-borrowing.md §3.2 P1).
//
// The index is a derived artefact stored beside the session files under
// <DataDir>/cache/session-search/. It holds one document per session (the concatenation of
// every indexed message field, tagged with the field it came from) plus a trigram and a CJK
// character-pair posting list. A missing, corrupt or version-mismatched index is deleted and
// rebuilt from the session files, so the index never has to be migrated.
//
// The index is refreshed lazily: a session whose file size/mtime differs from the indexed
// revision is re-read on the next query, and a session whose file disappeared is dropped.

const (
	// searchIndexVersion bumps whenever the on-disk shape or the fold rules change; a mismatch
	// discards the index and rebuilds it.
	searchIndexVersion = 2
	// searchIndexDirName and searchIndexFileName locate the index under the data dir.
	searchIndexDirName  = "cache"
	searchIndexFileName = "session-search.json"
	// searchSnippetRunes bounds the snippet returned around the best match.
	searchSnippetRunes = 160
)

// searchDocField is one indexed text segment of a session: the field it belongs to and its
// folded text. Offsets are into the folded text.
type searchDocField struct {
	Field string `json:"field"`
	Text  string `json:"text"`
	// Time is the RFC3339 timestamp of the message the text came from, used to break ties
	// between equally scoring hits.
	Time string `json:"time,omitempty"`
}

// searchDoc is the indexed representation of one session.
type searchDoc struct {
	ID     string           `json:"id"`
	Title  string           `json:"title,omitempty"`
	Fields []searchDocField `json:"fields"`
	// Workspace is the session-level working directory (set via /cd); it backs the
	// workspace scope filter of a query.
	Workspace string `json:"workspace,omitempty"`
	// Size and ModTime identify the session file revision this document was derived from.
	Size    int64 `json:"size"`
	ModTime int64 `json:"mod_time"`
	// Updated is the session's Updated stamp, used to order hits.
	Updated string `json:"updated,omitempty"`
}

// searchIndexFile is the on-disk index document.
type searchIndexFile struct {
	Version int         `json:"version"`
	Docs    []searchDoc `json:"docs"`
	// Trigrams maps a trigram to the IDs of the documents containing it.
	Trigrams map[string][]string `json:"trigrams"`
	// CJK pairs map a character pair to the IDs of the documents containing it.
	CJKPairs map[string][]string `json:"cjk_pairs"`
}

// searchIndex is the in-memory view of one data directory's search index.
type searchIndex struct {
	mu     sync.Mutex
	root   string
	docs   map[string]searchDoc
	tri    map[string][]string
	cjk    map[string][]string
	loaded bool
	dirty  bool
	// complete reports whether every session file has been indexed at least once since the
	// index was opened. A query that arrives before the first full scan returns partial
	// results with Complete=false.
	complete bool
}

var searchIndexes = struct {
	mu    sync.Mutex
	byDir map[string]*searchIndex
}{byDir: map[string]*searchIndex{}}

// searchIndexFor returns the process-wide search index for one data directory.
func searchIndexFor(root string) *searchIndex {
	key := searchIndexKey(root)
	searchIndexes.mu.Lock()
	defer searchIndexes.mu.Unlock()
	idx := searchIndexes.byDir[key]
	if idx == nil {
		idx = &searchIndex{
			root: root,
			docs: map[string]searchDoc{},
			tri:  map[string][]string{},
			cjk:  map[string][]string{},
		}
		searchIndexes.byDir[key] = idx
	}
	return idx
}

// searchIndexKey canonicalises a data directory into the map key of the index registry.
func searchIndexKey(root string) string {
	if abs, err := filepath.Abs(root); err == nil {
		return abs
	}
	return root
}

func searchIndexPath(root string) string {
	return filepath.Join(root, searchIndexDirName, searchIndexFileName)
}

// loadLocked reads the index once. Any failure (missing file, bad JSON, stale version) leaves
// the index empty and marks it for a rebuild from the session files.
func (idx *searchIndex) loadLocked() {
	if idx.loaded {
		return
	}
	idx.loaded = true
	raw, err := os.ReadFile(searchIndexPath(idx.root))
	if err != nil {
		return
	}
	var doc searchIndexFile
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Version != searchIndexVersion {
		return
	}
	for _, d := range doc.Docs {
		if d.ID == "" {
			continue
		}
		idx.docs[d.ID] = d
	}
	if doc.Trigrams != nil {
		idx.tri = doc.Trigrams
	}
	if doc.CJKPairs != nil {
		idx.cjk = doc.CJKPairs
	}
	idx.complete = true
}

// saveLocked writes the index back to disk. The write is atomic (temp file + rename) and
// best-effort: a failure only costs a rebuild on the next process start.
func (idx *searchIndex) saveLocked() {
	if !idx.dirty {
		return
	}
	doc := searchIndexFile{
		Version:  searchIndexVersion,
		Docs:     make([]searchDoc, 0, len(idx.docs)),
		Trigrams: idx.tri,
		CJKPairs: idx.cjk,
	}
	for _, d := range idx.docs {
		doc.Docs = append(doc.Docs, d)
	}
	sort.Slice(doc.Docs, func(i, j int) bool { return doc.Docs[i].ID < doc.Docs[j].ID })
	raw, err := json.Marshal(doc)
	if err != nil {
		return
	}
	raw = append(raw, '\n')
	path := searchIndexPath(idx.root)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return
	}
	idx.dirty = false
}

// searchDocFromSession derives the indexed document of one session. Fields that carry no
// searchable text are skipped; a session with no indexed text still gets a document so its
// title stays findable.
func searchDocFromSession(data SessionData, size, modTime int64) searchDoc {
	doc := searchDoc{ID: data.ID, Title: data.Title, Workspace: data.Workspace, Size: size, ModTime: modTime, Updated: data.Updated}
	appendField := func(field, text, at string) {
		folded := strings.TrimSpace(foldSearchText(text))
		if folded == "" {
			return
		}
		doc.Fields = append(doc.Fields, searchDocField{Field: field, Text: folded, Time: at})
	}
	appendField(appdto.SearchFieldTitle, data.Title, data.Updated)
	for _, m := range data.Messages {
		at := data.Updated
		switch m.Role {
		case "user":
			appendField(appdto.SearchFieldPrompt, sessionSearchPromptText(m.Content), at)
		case "assistant":
			appendField(appdto.SearchFieldResponse, m.Content, at)
			appendField(appdto.SearchFieldThinking, m.Thinking, at)
		}
		for _, tc := range m.ToolCalls {
			appendField(appdto.SearchFieldToolCall, tc.Name+" "+string(tc.Arguments), at)
		}
		if m.Role == "tool" {
			appendField(appdto.SearchFieldToolResult, m.Content, at)
		}
	}
	return doc
}

// sessionSearchPromptText unwraps the `Input: {...}` envelope and expanded skill prompts so
// the prompt field indexes what the user typed, not the transport framing.
func sessionSearchPromptText(content string) string {
	content = strings.TrimSpace(content)
	if text, ok := inputEnvelopeText(content); ok {
		content = text
	}
	if name, request, ok := splitSkillPrompt(content); ok {
		if request != "" {
			return "/" + name + " " + request
		}
		return "/" + name
	}
	return content
}

// putDocLocked replaces one document and refreshes the posting lists. Caller holds idx.mu.
func (idx *searchIndex) putDocLocked(doc searchDoc) {
	if old, ok := idx.docs[doc.ID]; ok {
		idx.removePostingsLocked(doc.ID, old)
	}
	idx.docs[doc.ID] = doc
	idx.addPostingsLocked(doc)
	idx.dirty = true
}

// forgetDocLocked drops one document and its postings. Caller holds idx.mu.
func (idx *searchIndex) forgetDocLocked(id string) {
	old, ok := idx.docs[id]
	if !ok {
		return
	}
	idx.removePostingsLocked(id, old)
	delete(idx.docs, id)
	idx.dirty = true
}

// addPostingsLocked records the trigram and CJK pair postings of one document.
func (idx *searchIndex) addPostingsLocked(doc searchDoc) {
	tris := map[string]struct{}{}
	pairs := map[string]struct{}{}
	for _, f := range doc.Fields {
		for _, g := range searchTrigrams(f.Text) {
			tris[g] = struct{}{}
		}
		for _, p := range searchCJKPairs(f.Text) {
			pairs[p] = struct{}{}
		}
	}
	for g := range tris {
		idx.tri[g] = appendUniqueID(idx.tri[g], doc.ID)
	}
	for p := range pairs {
		idx.cjk[p] = appendUniqueID(idx.cjk[p], doc.ID)
	}
}

// removePostingsLocked removes one document from every posting list it appears in.
func (idx *searchIndex) removePostingsLocked(id string, doc searchDoc) {
	for _, f := range doc.Fields {
		for _, g := range searchTrigrams(f.Text) {
			idx.tri[g] = removeID(idx.tri[g], id)
			if len(idx.tri[g]) == 0 {
				delete(idx.tri, g)
			}
		}
		for _, p := range searchCJKPairs(f.Text) {
			idx.cjk[p] = removeID(idx.cjk[p], id)
			if len(idx.cjk[p]) == 0 {
				delete(idx.cjk, p)
			}
		}
	}
}

func appendUniqueID(list []string, id string) []string {
	for _, existing := range list {
		if existing == id {
			return list
		}
	}
	return append(list, id)
}

func removeID(list []string, id string) []string {
	for i, existing := range list {
		if existing == id {
			return append(list[:i], list[i+1:]...)
		}
	}
	return list
}

// searchIndexMarkDirty records that a session's content changed so the next query re-reads
// it. The document is re-derived from the in-memory session data the caller already holds
// (a rename has not necessarily reached the file yet); when the caller has none, the stat
// check in searchIndexSync picks the change up on the next query.
//
// Callers must invoke this after releasing the session cache entry lock: the index lock and
// the cache entry lock are never held at the same time. The background worker is woken up so
// the change also reaches the on-disk index without a query in between.
func searchIndexMarkDirty(root string, data SessionData) {
	if strings.TrimSpace(root) == "" || strings.TrimSpace(data.ID) == "" {
		return
	}
	idx := searchIndexFor(root)
	idx.mu.Lock()
	idx.loadLocked()
	idx.putDocLocked(searchDocFromSession(data, -1, -1))
	idx.mu.Unlock()
	searchIndexNotify(root)
}

// searchIndexTouch marks a session as needing a re-read on the next query without holding
// any session data (used by write paths that only know the session ID).
func searchIndexTouch(root, id string) {
	if strings.TrimSpace(root) == "" || strings.TrimSpace(id) == "" {
		return
	}
	idx := searchIndexFor(root)
	idx.mu.Lock()
	idx.loadLocked()
	if doc, ok := idx.docs[id]; ok {
		doc.Size = -1
		doc.ModTime = -1
		idx.docs[id] = doc
		idx.dirty = true
	}
	idx.mu.Unlock()
	searchIndexNotify(root)
}

// searchIndexForget drops a deleted session from the index.
func searchIndexForget(root, id string) {
	if strings.TrimSpace(root) == "" || strings.TrimSpace(id) == "" {
		return
	}
	idx := searchIndexFor(root)
	idx.mu.Lock()
	idx.loadLocked()
	idx.forgetDocLocked(id)
	idx.saveLocked()
	idx.mu.Unlock()
	searchIndexNotify(root)
}

// searchIndexSync brings the index up to date with the session files on disk: sessions whose
// file changed are re-read, sessions whose file disappeared are dropped. It returns false when
// the session directory could not be read (the index is then left as-is).
//
// timeout bounds the wait: when it expires the sync stops where it is and returns false, so the
// caller reports partial results with Complete=false. The index stays usable and the next query
// resumes the reconciliation. A zero timeout waits for the sync to finish.
func searchIndexSync(idx *searchIndex, timeout time.Duration) bool {
	dir := SessionsDir(idx.root)
	if dir == "" {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	deadline := time.Time{}
	if timeout > 0 {
		deadline = time.Now().Add(timeout)
	}
	present := make(map[string]struct{}, len(entries))
	for _, e := range entries {
		if !deadline.IsZero() && time.Now().After(deadline) {
			return false
		}
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		present[id] = struct{}{}
		info, err := e.Info()
		if err != nil {
			continue
		}
		cached, ok := idx.docs[id]
		if ok && (cached.Size == -1 || (cached.Size == info.Size() && cached.ModTime == info.ModTime().UnixNano())) {
			// Size == -1 marks a document refreshed from an in-memory write that has not
			// reached the file yet; keep it and stamp the current stat so the next sync
			// recognises the file as already covered.
			if cached.Size == -1 {
				cached.Size = info.Size()
				cached.ModTime = info.ModTime().UnixNano()
				idx.docs[id] = cached
				idx.dirty = true
			}
			continue
		}
		path, err := sessionFilePath(idx.root, id)
		if err != nil {
			continue
		}
		data, err := readSessionFile(path, id)
		if err != nil {
			idx.forgetDocLocked(id)
			continue
		}
		idx.putDocLocked(searchDocFromSession(data, info.Size(), info.ModTime().UnixNano()))
	}
	for id := range idx.docs {
		if _, ok := present[id]; !ok {
			idx.forgetDocLocked(id)
		}
	}
	idx.complete = true
	return true
}

// SearchOptions narrows a full-text query. The zero value searches every session with the
// default field set.
type SearchOptions struct {
	// Fields lists the searched fields; empty means appdto.DefaultSearchFields.
	Fields []string
	// Limit caps the number of hits (0 = no cap).
	Limit int
	// Workspace restricts hits to sessions whose working directory is this path. Empty
	// searches every workspace.
	Workspace string
	// Timeout bounds how long the query waits for the index to catch up with the session
	// files. When it expires the query returns the already-indexed part with Complete=false
	// (0 = wait for the sync to finish).
	Timeout time.Duration
	// Sync makes the query reconcile the index with the session files itself instead of
	// relying on the background worker. Queries never block on a cold index: when the index
	// has pending work and Sync is false the query runs against what is already indexed and
	// reports Complete=false, while the background worker catches up.
	Sync bool
}

// SearchSessions runs a full-text query over the persisted sessions of one data directory.
// Every whitespace-separated term must match in at least one of the requested fields. When
// fields is empty the default field set is used. limit caps the number of hits (0 = default).
//
// The query reconciles the index with the session files before answering, so it is the form to
// use when the caller wants a complete result and can wait for it.
func SearchSessions(root, query string, fields []string, limit int) appdto.SearchResult {
	return SearchSessionsWithOptions(root, query, SearchOptions{Fields: fields, Limit: limit, Sync: true})
}

// SearchSessionsWithOptions runs a full-text query with the given scope.
func SearchSessionsWithOptions(root, query string, opts SearchOptions) appdto.SearchResult {
	terms := searchQueryTerms(query)
	result := appdto.SearchResult{Query: query, Fields: opts.Fields, Hits: []appdto.SearchHit{}, Complete: true}
	if len(result.Fields) == 0 {
		result.Fields = append(result.Fields, appdto.DefaultSearchFields...)
	}
	if len(terms) == 0 {
		return result
	}
	idx := searchIndexFor(root)
	idx.mu.Lock()
	idx.loadLocked()
	if opts.Sync {
		if !searchIndexSync(idx, opts.Timeout) {
			result.Complete = false
		}
	} else if idx.hasPendingLocked() {
		// The background worker has not caught up yet: answer from the index as it stands
		// and ask the worker to reconcile instead of blocking the query.
		result.Complete = false
	}
	result.Complete = result.Complete && idx.complete
	hits := idx.queryLocked(terms, result.Fields, opts.Workspace)
	idx.saveLocked()
	idx.mu.Unlock()
	if !opts.Sync {
		searchIndexNotify(root)
	}

	sortSearchHits(hits)
	result.Total = len(hits)
	if opts.Limit > 0 && len(hits) > opts.Limit {
		hits = hits[:opts.Limit]
	}
	result.Hits = hits
	return result
}

// queryLocked scores every document that matches all terms. Caller holds idx.mu.
func (idx *searchIndex) queryLocked(terms, fields []string, workspace string) []appdto.SearchHit {
	wanted := make(map[string]struct{}, len(fields))
	for _, f := range fields {
		wanted[f] = struct{}{}
	}
	candidates := idx.candidateDocsLocked(terms)
	hits := make([]appdto.SearchHit, 0, len(candidates))
	for id := range candidates {
		doc, ok := idx.docs[id]
		if !ok {
			continue
		}
		if workspace != "" && !sameWorkspace(doc.Workspace, workspace) {
			continue
		}
		hit, ok := scoreSearchDoc(doc, terms, wanted)
		if ok {
			hits = append(hits, hit)
		}
	}
	return hits
}

// sameWorkspace compares two working directories, tolerating trailing separators and
// relative spellings of the same path.
func sameWorkspace(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	pa, errA := filepath.Abs(a)
	pb, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return false
	}
	return filepath.Clean(pa) == filepath.Clean(pb)
}

// candidateDocsLocked narrows the document set using the posting lists. A term of three or
// more runes uses the trigram table, a 1-2 rune CJK term uses the pair table, and anything
// else falls back to every document (the linear scan is cheap at local session counts).
// Caller holds idx.mu.
func (idx *searchIndex) candidateDocsLocked(terms []string) map[string]struct{} {
	var narrow map[string]struct{}
	for _, term := range terms {
		var docs []string
		switch r := []rune(term); {
		case len(r) >= 3:
			docs = idx.intersectTrigrams(term)
		case len(r) == 2 && isCJK(r[0]) && isCJK(r[1]):
			docs = idx.cjk[term]
		default:
			continue
		}
		next := make(map[string]struct{}, len(docs))
		for _, id := range docs {
			if narrow != nil {
				if _, ok := narrow[id]; !ok {
					continue
				}
			}
			next[id] = struct{}{}
		}
		narrow = next
	}
	if narrow == nil {
		out := make(map[string]struct{}, len(idx.docs))
		for id := range idx.docs {
			out[id] = struct{}{}
		}
		return out
	}
	return narrow
}

// intersectTrigrams returns the documents containing every trigram of a term.
func (idx *searchIndex) intersectTrigrams(term string) []string {
	grams := searchTrigrams(term)
	if len(grams) == 0 {
		return nil
	}
	var out []string
	for i, g := range grams {
		postings := idx.tri[g]
		if i == 0 {
			out = append(out, postings...)
			if len(out) == 0 {
				return nil
			}
			continue
		}
		out = intersectIDs(out, postings)
		if len(out) == 0 {
			return nil
		}
	}
	return out
}

func intersectIDs(a, b []string) []string {
	set := make(map[string]struct{}, len(b))
	for _, id := range b {
		set[id] = struct{}{}
	}
	out := make([]string, 0, len(a))
	for _, id := range a {
		if _, ok := set[id]; ok {
			out = append(out, id)
		}
	}
	return out
}

// searchFieldWeight ranks fields: a title match outranks a prompt match, and so on.
func searchFieldWeight(field string) float64 {
	switch field {
	case appdto.SearchFieldTitle:
		return 4
	case appdto.SearchFieldPrompt:
		return 3
	case appdto.SearchFieldResponse:
		return 2
	case appdto.SearchFieldToolCall:
		return 1.5
	case appdto.SearchFieldThinking:
		return 1
	case appdto.SearchFieldToolResult:
		return 0.5
	}
	return 1
}

// scoreSearchDoc verifies that every term occurs in the requested fields of one document and
// builds its hit, picking the best-scoring field for the snippet.
func scoreSearchDoc(doc searchDoc, terms []string, wanted map[string]struct{}) (appdto.SearchHit, bool) {
	// Every term must appear somewhere in the searched fields (AND across terms).
	matched := make([]bool, len(terms))
	for _, f := range doc.Fields {
		if _, ok := wanted[f.Field]; !ok {
			continue
		}
		for i, term := range terms {
			if !matched[i] && strings.Contains(f.Text, term) {
				matched[i] = true
			}
		}
	}
	for _, ok := range matched {
		if !ok {
			return appdto.SearchHit{}, false
		}
	}

	best := appdto.SearchHit{SessionID: doc.ID, Title: doc.Title, Updated: doc.Updated}
	bestScore := 0.0
	for _, f := range doc.Fields {
		if _, ok := wanted[f.Field]; !ok {
			continue
		}
		score := 0.0
		occurrences := 0
		for _, term := range terms {
			n := strings.Count(f.Text, term)
			if n == 0 {
				continue
			}
			occurrences += n
		}
		if occurrences == 0 {
			continue
		}
		score = searchFieldWeight(f.Field) * (1 + float64(occurrences))
		// Prefer shorter fields: a match in a short field is more specific.
		if length := len([]rune(f.Text)); length > 0 {
			score += searchFieldWeight(f.Field) / float64(length)
		}
		if score > bestScore {
			bestScore = score
			best.Field = f.Field
			best.Snippet, best.Highlight = searchSnippet(f.Text, terms)
		}
	}
	if bestScore == 0 {
		return appdto.SearchHit{}, false
	}
	best.Score = bestScore
	return best, true
}

// searchSnippet cuts a window of the folded field text around the earliest term match and
// returns the matched term ranges inside it as UTF-16 offsets (the web console slices with
// String.prototype.slice).
func searchSnippet(folded string, terms []string) (string, []appdto.SearchHighlight) {
	at := -1
	for _, term := range terms {
		if i := strings.Index(folded, term); i >= 0 && (at < 0 || i < at) {
			at = i
		}
	}
	if at < 0 {
		at = 0
	}
	r := []rune(folded)
	// Convert the byte offset of the match to a rune offset.
	runeAt := len([]rune(folded[:at]))
	start := runeAt - searchSnippetRunes/3
	if start < 0 {
		start = 0
	}
	end := start + searchSnippetRunes
	if end > len(r) {
		end = len(r)
	}
	window := string(r[start:end])
	if start > 0 {
		window = "…" + window
	}
	if end < len(r) {
		window += "…"
	}

	// Locate the terms inside the window and convert to UTF-16 offsets.
	highlights := make([]appdto.SearchHighlight, 0, len(terms))
	for _, term := range terms {
		from := 0
		for {
			i := strings.Index(window[from:], term)
			if i < 0 {
				break
			}
			byteStart := from + i
			byteEnd := byteStart + len(term)
			highlights = append(highlights, appdto.SearchHighlight{
				Start: utf16Len(window[:byteStart]),
				End:   utf16Len(window[:byteEnd]),
			})
			from = byteEnd
		}
	}
	sort.Slice(highlights, func(i, j int) bool { return highlights[i].Start < highlights[j].Start })
	return window, highlights
}

// sortSearchHits orders hits by score (descending), then by recency, then by ID so the order
// is stable across runs.
func sortSearchHits(hits []appdto.SearchHit) {
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		ti, _ := time.Parse(time.RFC3339, hits[i].Updated)
		tj, _ := time.Parse(time.RFC3339, hits[j].Updated)
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return hits[i].SessionID > hits[j].SessionID
	})
}
