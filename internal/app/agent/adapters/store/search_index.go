package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/unicode/norm"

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
	searchIndexVersion = 1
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
	key := root
	if abs, err := filepath.Abs(root); err == nil {
		key = abs
	}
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

// foldSearchText normalises text for indexing and querying: NFKC (so full-width ASCII and
// compatibility forms collapse) followed by lower-casing. The result is what both the index
// and the query terms are built from, so a match is a plain substring test on folded text.
func foldSearchText(s string) string {
	return strings.ToLower(norm.NFKC.String(s))
}

// searchTrigrams returns the distinct 3-rune windows of a folded string. Strings shorter than
// three runes yield nothing; they are handled by the CJK pair table or a linear scan.
func searchTrigrams(folded string) []string {
	r := []rune(folded)
	if len(r) < 3 {
		return nil
	}
	seen := make(map[string]struct{}, len(r)-2)
	out := make([]string, 0, len(r)-2)
	for i := 0; i+3 <= len(r); i++ {
		g := string(r[i : i+3])
		if _, ok := seen[g]; ok {
			continue
		}
		seen[g] = struct{}{}
		out = append(out, g)
	}
	return out
}

// searchCJKPairs returns the distinct adjacent CJK character pairs of a folded string. CJK
// text has no word boundaries, so a 1-2 character query cannot use trigrams; the pair table
// narrows those queries to the documents that contain the characters next to each other.
func searchCJKPairs(folded string) []string {
	r := []rune(folded)
	if len(r) < 2 {
		return nil
	}
	seen := make(map[string]struct{}, len(r)-1)
	out := make([]string, 0, len(r)-1)
	for i := 0; i+2 <= len(r); i++ {
		if !isCJK(r[i]) || !isCJK(r[i+1]) {
			continue
		}
		p := string(r[i : i+2])
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}

// isCJK reports whether a rune belongs to a CJK block that has no word boundaries.
func isCJK(r rune) bool {
	switch {
	case r >= 0x4E00 && r <= 0x9FFF: // CJK Unified Ideographs
		return true
	case r >= 0x3400 && r <= 0x4DBF: // CJK Extension A
		return true
	case r >= 0x3040 && r <= 0x30FF: // Hiragana + Katakana
		return true
	case r >= 0xAC00 && r <= 0xD7AF: // Hangul syllables
		return true
	case r >= 0xF900 && r <= 0xFAFF: // CJK Compatibility Ideographs
		return true
	}
	return false
}

// searchDocFromSession derives the indexed document of one session. Fields that carry no
// searchable text are skipped; a session with no indexed text still gets a document so its
// title stays findable.
func searchDocFromSession(data SessionData, size, modTime int64) searchDoc {
	doc := searchDoc{ID: data.ID, Title: data.Title, Size: size, ModTime: modTime, Updated: data.Updated}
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
// the cache entry lock are never held at the same time.
func searchIndexMarkDirty(root string, data SessionData) {
	if strings.TrimSpace(root) == "" || strings.TrimSpace(data.ID) == "" {
		return
	}
	idx := searchIndexFor(root)
	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.loadLocked()
	idx.putDocLocked(searchDocFromSession(data, -1, -1))
}

// searchIndexTouch marks a session as needing a re-read on the next query without holding
// any session data (used by write paths that only know the session ID).
func searchIndexTouch(root, id string) {
	if strings.TrimSpace(root) == "" || strings.TrimSpace(id) == "" {
		return
	}
	idx := searchIndexFor(root)
	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.loadLocked()
	if doc, ok := idx.docs[id]; ok {
		doc.Size = -1
		doc.ModTime = -1
		idx.docs[id] = doc
		idx.dirty = true
	}
}

// searchIndexForget drops a deleted session from the index.
func searchIndexForget(root, id string) {
	if strings.TrimSpace(root) == "" || strings.TrimSpace(id) == "" {
		return
	}
	idx := searchIndexFor(root)
	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.loadLocked()
	idx.forgetDocLocked(id)
	idx.saveLocked()
}

// searchIndexSync brings the index up to date with the session files on disk: sessions whose
// file changed are re-read, sessions whose file disappeared are dropped. It returns false when
// the session directory could not be read (the index is then left as-is).
func searchIndexSync(idx *searchIndex) bool {
	dir := SessionsDir(idx.root)
	if dir == "" {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	present := make(map[string]struct{}, len(entries))
	for _, e := range entries {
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

// SearchSessions runs a full-text query over the persisted sessions of one data directory.
// Every whitespace-separated term must match in at least one of the requested fields. When
// fields is empty the default field set is used. limit caps the number of hits (0 = default).
func SearchSessions(root, query string, fields []string, limit int) appdto.SearchResult {
	terms := searchQueryTerms(query)
	result := appdto.SearchResult{Query: query, Fields: fields, Hits: []appdto.SearchHit{}, Complete: true}
	if len(result.Fields) == 0 {
		result.Fields = append(result.Fields, appdto.DefaultSearchFields...)
	}
	if len(terms) == 0 {
		return result
	}
	idx := searchIndexFor(root)
	idx.mu.Lock()
	idx.loadLocked()
	if !searchIndexSync(idx) {
		result.Complete = false
	}
	result.Complete = result.Complete && idx.complete
	hits := idx.queryLocked(terms, result.Fields)
	idx.saveLocked()
	idx.mu.Unlock()

	sortSearchHits(hits)
	result.Total = len(hits)
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	result.Hits = hits
	return result
}

// searchQueryTerms splits a query into folded terms, dropping empties and duplicates.
func searchQueryTerms(query string) []string {
	fields := strings.Fields(foldSearchText(query))
	out := make([]string, 0, len(fields))
	seen := make(map[string]struct{}, len(fields))
	for _, f := range fields {
		if _, ok := seen[f]; ok {
			continue
		}
		seen[f] = struct{}{}
		out = append(out, f)
	}
	return out
}

// queryLocked scores every document that matches all terms. Caller holds idx.mu.
func (idx *searchIndex) queryLocked(terms, fields []string) []appdto.SearchHit {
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
		hit, ok := scoreSearchDoc(doc, terms, wanted)
		if ok {
			hits = append(hits, hit)
		}
	}
	return hits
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

// utf16Len counts the UTF-16 code units of a string, matching JavaScript string indexing.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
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
