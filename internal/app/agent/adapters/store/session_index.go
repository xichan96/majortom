package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// The session list only needs five fields per session (id/title/updated/turns/preview), but the
// only source of truth is sessions/<id>.json — a full history whose size grows with the
// conversation. Deriving the list from the JSON files means deserialising and cloning every
// session on every list request (docs/designs/harness-borrowing.md §3.2). This sidecar index
// keeps those five fields in <DataDir>/cache/sessions-index.json and is refreshed from the
// session files, so the list never needs to read a history it has already summarised.
//
// The index is a derived artefact: a missing, corrupt or version-mismatched file is simply
// rebuilt from the session files.

const (
	// sessionIndexVersion bumps whenever the on-disk shape of the index changes; a mismatch
	// discards the file and rebuilds it.
	sessionIndexVersion = 1
	// sessionIndexDirName and sessionIndexFileName locate the sidecar under the data dir.
	sessionIndexDirName  = "cache"
	sessionIndexFileName = "sessions-index.json"
)

// sessionIndexEntry is the cached summary of one sessions/<id>.json.
type sessionIndexEntry struct {
	ID      string    `json:"id"`
	Updated time.Time `json:"updated"`
	Turns   int       `json:"turns"`
	Preview string    `json:"preview"`
	Title   string    `json:"title,omitempty"`
	// Size and ModTime identify the session file revision this entry was derived from. A file
	// whose size or mtime no longer match is re-read and the entry refreshed.
	Size    int64 `json:"size"`
	ModTime int64 `json:"mod_time"`
}

// sessionIndexFile is the on-disk sidecar document.
type sessionIndexFile struct {
	Version int                 `json:"version"`
	Entries []sessionIndexEntry `json:"entries"`
}

// sessionIndex is the in-memory view of one data directory's index. Entries are keyed by
// session ID; the root the index belongs to is stored so a process serving several data
// directories (tests, mostly) keeps them apart.
type sessionIndex struct {
	mu      sync.Mutex
	root    string
	entries map[string]sessionIndexEntry
	// loaded reports whether entries reflects the on-disk sidecar (or a completed rebuild).
	loaded bool
	// dirty marks entries as needing a write-back to the sidecar.
	dirty bool
}

var sessionIndexes = struct {
	mu    sync.Mutex
	byDir map[string]*sessionIndex
}{byDir: map[string]*sessionIndex{}}

// sessionIndexFor returns the process-wide index for one data directory.
func sessionIndexFor(root string) *sessionIndex {
	key := root
	if abs, err := filepath.Abs(root); err == nil {
		key = abs
	}
	sessionIndexes.mu.Lock()
	defer sessionIndexes.mu.Unlock()
	idx := sessionIndexes.byDir[key]
	if idx == nil {
		idx = &sessionIndex{root: root, entries: map[string]sessionIndexEntry{}}
		sessionIndexes.byDir[key] = idx
	}
	return idx
}

func sessionIndexPath(root string) string {
	return filepath.Join(root, sessionIndexDirName, sessionIndexFileName)
}

// load reads the sidecar once. Any failure (missing file, bad JSON, stale version) leaves the
// index empty and marks it for a rebuild from the session files.
func (idx *sessionIndex) loadLocked() {
	if idx.loaded {
		return
	}
	idx.loaded = true
	raw, err := os.ReadFile(sessionIndexPath(idx.root))
	if err != nil {
		return
	}
	var doc sessionIndexFile
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Version != sessionIndexVersion {
		return
	}
	for _, e := range doc.Entries {
		if e.ID == "" {
			continue
		}
		idx.entries[e.ID] = e
	}
}

// saveLocked writes the index back to the sidecar. The write is atomic (temp file + rename) and
// best-effort: a failure only costs a rebuild on the next process start.
func (idx *sessionIndex) saveLocked() {
	if !idx.dirty {
		return
	}
	doc := sessionIndexFile{Version: sessionIndexVersion, Entries: make([]sessionIndexEntry, 0, len(idx.entries))}
	for _, e := range idx.entries {
		doc.Entries = append(doc.Entries, e)
	}
	sort.Slice(doc.Entries, func(i, j int) bool { return doc.Entries[i].ID < doc.Entries[j].ID })
	raw, err := json.Marshal(doc)
	if err != nil {
		return
	}
	raw = append(raw, '\n')
	path := sessionIndexPath(idx.root)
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

// sessionIndexPut records a summary derived from an in-memory session, so the list reflects a
// turn that has not been flushed to disk yet. The file stat is refreshed so the entry is not
// immediately re-derived from the (older) file on the next list.
func sessionIndexPut(root string, data SessionData, modTime time.Time) {
	if strings.TrimSpace(root) == "" || strings.TrimSpace(data.ID) == "" {
		return
	}
	entry, ok := sessionIndexEntryFrom(data, modTime)
	if !ok {
		// A session that has no user message yet is not listable; drop any stale summary so it
		// cannot outlive the history it described.
		sessionIndexForget(root, data.ID)
		return
	}
	if path, err := sessionFilePath(root, data.ID); err == nil {
		if info, err := os.Stat(path); err == nil {
			entry.Size = info.Size()
			entry.ModTime = info.ModTime().UnixNano()
		}
	}
	idx := sessionIndexFor(root)
	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.loadLocked()
	idx.entries[data.ID] = entry
	idx.dirty = true
	idx.saveLocked()
}

// sessionIndexForget drops a deleted session from the index so it disappears from the list
// without waiting for its file to be noticed as missing.
func sessionIndexForget(root, id string) {
	if strings.TrimSpace(root) == "" || strings.TrimSpace(id) == "" {
		return
	}
	idx := sessionIndexFor(root)
	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.loadLocked()
	if _, ok := idx.entries[id]; !ok {
		return
	}
	delete(idx.entries, id)
	idx.dirty = true
	idx.saveLocked()
}

// sessionIndexEntryFrom derives the list summary of one session. Sessions without a user
// message are not listable (Turns == 0), matching the file-scan behaviour it replaces.
func sessionIndexEntryFrom(data SessionData, modTime time.Time) (sessionIndexEntry, bool) {
	entry := sessionIndexEntry{ID: data.ID, Title: data.Title}
	if t, err := time.Parse(time.RFC3339, data.Updated); err == nil {
		entry.Updated = t
	} else {
		entry.Updated = modTime
	}
	for _, m := range data.Messages {
		if m.Role != "user" {
			continue
		}
		entry.Turns++
		if entry.Preview == "" {
			entry.Preview = sessionPreview(m.Content)
		}
	}
	if entry.Turns == 0 {
		return sessionIndexEntry{}, false
	}
	return entry, true
}

// listSessionsIndexed builds the session list from the sidecar index, refreshing only the
// session files whose size or mtime changed since they were last summarised.
func listSessionsIndexed(root string, limit int) []SessionMeta {
	dir := SessionsDir(root)
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	idx := sessionIndexFor(root)
	idx.mu.Lock()
	idx.loadLocked()

	// Drop entries whose session file is gone, so a session deleted outside this process does
	// not linger in the list.
	present := make(map[string]struct{}, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		present[strings.TrimSuffix(e.Name(), ".json")] = struct{}{}
	}
	for id := range idx.entries {
		if _, ok := present[id]; !ok {
			delete(idx.entries, id)
			idx.dirty = true
		}
	}

	out := make([]SessionMeta, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		info, err := e.Info()
		if err != nil {
			continue
		}
		cached, ok := idx.entries[id]
		if !ok || cached.Size != info.Size() || cached.ModTime != info.ModTime().UnixNano() {
			cached, ok = refreshSessionIndexEntry(root, id, info.ModTime())
			if !ok {
				delete(idx.entries, id)
				idx.dirty = true
				continue
			}
			cached.Size = info.Size()
			cached.ModTime = info.ModTime().UnixNano()
			idx.entries[id] = cached
			idx.dirty = true
		}
		out = append(out, SessionMeta{
			ID:      cached.ID,
			Updated: cached.Updated,
			Turns:   cached.Turns,
			Preview: cached.Preview,
			Title:   cached.Title,
		})
	}
	idx.saveLocked()
	idx.mu.Unlock()

	sort.Slice(out, func(i, j int) bool {
		if !out[i].Updated.Equal(out[j].Updated) {
			return out[i].Updated.After(out[j].Updated)
		}
		return out[i].ID > out[j].ID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// refreshSessionIndexEntry re-reads one session file and derives its summary. It returns false
// when the session is unreadable or has no user message (and so is not listable).
func refreshSessionIndexEntry(root, id string, modTime time.Time) (sessionIndexEntry, bool) {
	// Read the file directly: going through the cache would return the in-memory history, which
	// is exactly what this refresh exists to bypass.
	path, err := sessionFilePath(root, id)
	if err != nil {
		return sessionIndexEntry{}, false
	}
	data, err := readSessionFile(path, id)
	if err != nil {
		return sessionIndexEntry{}, false
	}
	if len(data.Messages) == 0 {
		return sessionIndexEntry{}, false
	}
	entry, ok := sessionIndexEntryFrom(data, modTime)
	if !ok {
		return sessionIndexEntry{}, false
	}
	if entry.Updated.IsZero() {
		entry.Updated = modTime
	}
	return entry, true
}
