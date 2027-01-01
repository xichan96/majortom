package store

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/xichan96/cortex/session/chatstore"

	"github.com/xichan96/majortom/internal/appdto"
)

// sessionCache keeps hot session data in memory. The cortex engine rewrites
// the whole session JSON for every appended message and re-reads it before
// every model call; without a cache that is O(messages²) JSON work per turn.
// Mutations update memory synchronously and persist via a short write-behind
// flush (explicit flushes also happen at turn end / process close).
type sessionCacheEntry struct {
	mu          sync.Mutex
	path        string
	id          string
	data        SessionData
	loaded      bool
	dirty       bool
	cortexCache []chatstore.Message
	lastUsed    time.Time
}

var sessionCache = struct {
	mu      sync.Mutex
	entries map[string]*sessionCacheEntry
	// deleted marks session paths removed by DeleteSession until NewSessionFile reuses the id, so
	// a write-behind flush or a late turn write cannot resurrect a deleted session file.
	deleted map[string]time.Time
	started bool
}{entries: map[string]*sessionCacheEntry{}, deleted: map[string]time.Time{}}

// newSessionMu serializes session-id allocation in cachedNewSessionFile.
var newSessionMu sync.Mutex

func cacheKeyFor(path string) string {
	key := path
	if abs, absErr := filepath.Abs(path); absErr == nil {
		key = abs
	}
	return key
}

func cacheEntryFor(root, id string) (*sessionCacheEntry, error) {
	path, err := sessionFilePath(root, id)
	if err != nil {
		return nil, err
	}
	key := cacheKeyFor(path)
	sessionCache.mu.Lock()
	if _, gone := sessionCache.deleted[key]; gone {
		sessionCache.mu.Unlock()
		return nil, fmt.Errorf("%w: %s", ErrSessionNotFound, id)
	}
	entry := sessionCache.entries[key]
	if entry == nil {
		entry = &sessionCacheEntry{path: path, id: id, lastUsed: time.Now()}
		sessionCache.entries[key] = entry
	}
	if !sessionCache.started {
		sessionCache.started = true
		go sessionCacheFlushLoop()
	}
	sessionCache.mu.Unlock()
	return entry, nil
}

func sessionCacheFlushLoop() {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for range ticker.C {
		flushDirtySessions()
	}
}

func flushDirtySessions() {
	sessionCache.mu.Lock()
	pruneDeletedLocked()
	entries := make([]*sessionCacheEntry, 0, len(sessionCache.entries))
	for _, e := range sessionCache.entries {
		entries = append(entries, e)
	}
	deleted := make(map[string]struct{}, len(sessionCache.deleted))
	for k := range sessionCache.deleted {
		deleted[k] = struct{}{}
	}
	sessionCache.mu.Unlock()
	for _, e := range entries {
		e.mu.Lock()
		if _, gone := deleted[cacheKeyFor(e.path)]; !gone && e.dirty && e.loaded {
			if err := writeSessionFile(e.path, e.data); err == nil {
				e.dirty = false
			}
		}
		e.mu.Unlock()
	}
}

// sessionTombstoneTTL bounds how long a deleted session path stays tombstoned. By then every
// runtime that could still hold stale state has been dropped (the handler idle TTL is 10 minutes).
const sessionTombstoneTTL = time.Hour

// pruneDeletedLocked drops expired tombstones (caller holds sessionCache.mu).
func pruneDeletedLocked() {
	now := time.Now()
	for k, at := range sessionCache.deleted {
		if now.Sub(at) > sessionTombstoneTTL {
			delete(sessionCache.deleted, k)
		}
	}
}

// evictSessionCache drops one session's cached state and tombstones it so a write-behind flush or
// a late write cannot resurrect a deleted session. The flush loop may still hold the entry
// pointer, so the entry itself is marked clean under its lock.
func evictSessionCache(path string) {
	key := cacheKeyFor(path)
	sessionCache.mu.Lock()
	entry := sessionCache.entries[key]
	delete(sessionCache.entries, key)
	sessionCache.deleted[key] = time.Now()
	sessionCache.mu.Unlock()
	if entry != nil {
		entry.mu.Lock()
		entry.dirty = false
		entry.loaded = false
		entry.mu.Unlock()
	}
}

// unforgetSessionCache lifts the tombstone of a session path whose deletion failed.
func unforgetSessionCache(path string) {
	sessionCache.mu.Lock()
	delete(sessionCache.deleted, cacheKeyFor(path))
	sessionCache.mu.Unlock()
}

// FlushSession forces the current in-memory state of one session to disk.
func FlushSession(root, id string) error {
	path, err := sessionFilePath(root, id)
	if err != nil {
		return err
	}
	key := cacheKeyFor(path)
	sessionCache.mu.Lock()
	entry := sessionCache.entries[key]
	sessionCache.mu.Unlock()
	if entry == nil {
		return nil
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if !entry.dirty || !entry.loaded {
		return nil
	}
	if err := writeSessionFile(entry.path, entry.data); err != nil {
		return err
	}
	entry.dirty = false
	return nil
}

// FlushAllSessions forces every cached session state to disk.
func FlushAllSessions() {
	flushDirtySessions()
}

func (e *sessionCacheEntry) ensureLoadedLocked() error {
	if e.loaded {
		return nil
	}
	data, err := readSessionFile(e.path, e.id)
	if err != nil {
		return err
	}
	e.data = data
	e.loaded = true
	return nil
}

func (e *sessionCacheEntry) markDirtyLocked() {
	e.data.Updated = time.Now().Format(time.RFC3339)
	e.dirty = true
	e.cortexCache = nil
}

func cloneSessionData(in SessionData) SessionData {
	out := in
	if in.Messages != nil {
		out.Messages = make([]Msg, len(in.Messages))
		copy(out.Messages, in.Messages)
		for i := range out.Messages {
			if len(in.Messages[i].ToolCalls) > 0 {
				out.Messages[i].ToolCalls = append([]ToolCall(nil), in.Messages[i].ToolCalls...)
			}
			if len(in.Messages[i].Attachments) > 0 {
				out.Messages[i].Attachments = append([]Attachment(nil), in.Messages[i].Attachments...)
			}
		}
	}
	if in.Goal != nil {
		out.Goal = in.Goal.Clone()
	}
	if len(in.Todos) > 0 {
		out.Todos = append([]appdto.TodoTask(nil), in.Todos...)
	}
	return out
}

func cachedLoadSession(root, id string) (SessionData, error) {
	entry, err := cacheEntryFor(root, id)
	if err != nil {
		return SessionData{}, err
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	entry.lastUsed = time.Now()
	if err := entry.ensureLoadedLocked(); err != nil {
		return SessionData{}, err
	}
	return cloneSessionData(entry.data), nil
}

func cachedSaveSession(root string, data SessionData) error {
	entry, err := cacheEntryFor(root, data.ID)
	if err != nil {
		return err
	}
	data.Updated = time.Now().Format(time.RFC3339)
	if data.Messages == nil {
		data.Messages = []Msg{}
	}
	entry.mu.Lock()
	entry.data = cloneSessionData(data)
	entry.loaded = true
	entry.cortexCache = nil
	if err := writeSessionFile(entry.path, entry.data); err != nil {
		entry.dirty = true
		entry.mu.Unlock()
		return err
	}
	entry.dirty = false
	sessionIndexPut(root, entry.data, time.Now())
	indexed := cloneSessionData(entry.data)
	entry.mu.Unlock()
	searchIndexMarkDirty(root, indexed)
	return nil
}

// cachedTouchSession refreshes the Updated stamp of one session and flushes it, so the session
// list (which reads the cache) reflects a just-started turn immediately.
func cachedTouchSession(root, id string) error {
	entry, err := cacheEntryFor(root, id)
	if err != nil {
		return err
	}
	entry.mu.Lock()
	if err := entry.ensureLoadedLocked(); err != nil {
		entry.mu.Unlock()
		return err
	}
	entry.markDirtyLocked()
	if err := writeSessionFile(entry.path, entry.data); err != nil {
		entry.mu.Unlock()
		return err
	}
	entry.dirty = false
	sessionIndexPut(root, entry.data, time.Now())
	entry.mu.Unlock()
	searchIndexTouch(root, id)
	return nil
}

func cachedSaveSessionGoal(root, id string, goal *appdto.GoalState) error {
	entry, err := cacheEntryFor(root, id)
	if err != nil {
		return err
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if err := entry.ensureLoadedLocked(); err != nil {
		entry.data = SessionData{ID: id, Messages: []Msg{}}
		entry.loaded = true
	}
	if goal == nil {
		entry.data.Goal = nil
	} else {
		entry.data.Goal = goal.Clone()
	}
	entry.markDirtyLocked()
	return nil
}

func cachedSaveSessionWorkspace(root, id, workspace string) error {
	entry, err := cacheEntryFor(root, id)
	if err != nil {
		return err
	}
	entry.mu.Lock()
	if err := entry.ensureLoadedLocked(); err != nil {
		entry.data = SessionData{ID: id, Messages: []Msg{}}
		entry.loaded = true
	}
	entry.data.Workspace = workspace
	entry.markDirtyLocked()
	indexed := cloneSessionData(entry.data)
	entry.mu.Unlock()
	// The workspace backs the search index' scope filter, so a /cd must reach the index
	// right away instead of waiting for the next stat-based reconciliation.
	searchIndexMarkDirty(root, indexed)
	return nil
}

// cachedSaveSessionTodos stores the todo snapshot without touching Updated: updating the
// checklist must not reorder the session list.
func cachedSaveSessionTodos(root, id string, tasks []appdto.TodoTask) error {
	entry, err := cacheEntryFor(root, id)
	if err != nil {
		return err
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if err := entry.ensureLoadedLocked(); err != nil {
		return err
	}
	if len(tasks) == 0 {
		entry.data.Todos = nil
	} else {
		entry.data.Todos = append([]appdto.TodoTask(nil), tasks...)
	}
	entry.dirty = true
	entry.cortexCache = nil
	return nil
}

// cachedSaveSessionPermissionPreset stores the per-session permission preset without touching
// Updated: switching the preset must not reorder the session list.
func cachedSaveSessionPermissionPreset(root, id, preset string) error {
	entry, err := cacheEntryFor(root, id)
	if err != nil {
		return err
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if err := entry.ensureLoadedLocked(); err != nil {
		return err
	}
	entry.data.PermissionPreset = preset
	entry.dirty = true
	entry.cortexCache = nil
	return nil
}

// cachedSaveSessionTitle stores the user-assigned title without touching Updated: renaming must
// not reorder the session list (markDirtyLocked bumps the timestamp, so it is not used here).
func cachedSaveSessionTitle(root, id, title, source string) error {
	entry, err := cacheEntryFor(root, id)
	if err != nil {
		return err
	}
	entry.mu.Lock()
	if err := entry.ensureLoadedLocked(); err != nil {
		entry.mu.Unlock()
		return err
	}
	entry.data.Title = title
	entry.data.TitleSource = source
	entry.data.TitleUpdatedAt = time.Now().Format(time.RFC3339)
	entry.dirty = true
	entry.cortexCache = nil
	sessionIndexPut(root, entry.data, time.Now())
	indexed := cloneSessionData(entry.data)
	entry.mu.Unlock()
	searchIndexMarkDirty(root, indexed)
	return nil
}

// cachedSaveGeneratedSessionTitle writes a generated title only when the session is not pinned
// by a user rename. The source check and the write happen under the same cache lock, so a
// concurrent RenameSession either wins (and the generated title is dropped) or loses (and the
// user's title overwrites it).
func cachedSaveGeneratedSessionTitle(root, id, title, source, expectedSource string) (string, bool, error) {
	entry, err := cacheEntryFor(root, id)
	if err != nil {
		return "", false, err
	}
	entry.mu.Lock()
	if err := entry.ensureLoadedLocked(); err != nil {
		entry.mu.Unlock()
		return "", false, err
	}
	if entry.data.TitleSource == TitleSourceUser {
		title, written := entry.data.Title, false
		entry.mu.Unlock()
		return title, written, nil
	}
	if expectedSource != "" && entry.data.TitleSource != expectedSource {
		title, written := entry.data.Title, false
		entry.mu.Unlock()
		return title, written, nil
	}
	entry.data.Title = title
	entry.data.TitleSource = source
	entry.data.TitleUpdatedAt = time.Now().Format(time.RFC3339)
	entry.dirty = true
	entry.cortexCache = nil
	sessionIndexPut(root, entry.data, time.Now())
	indexed := cloneSessionData(entry.data)
	entry.mu.Unlock()
	searchIndexMarkDirty(root, indexed)
	return title, true, nil
}

// cachedNewSessionFile creates and registers an empty session file.
// The id is second-granular, so concurrent creators (parallel POST /api/sessions, parallel WS
// handshakes without session_id) must be serialized or they would pick the same id.
func cachedNewSessionFile(root string) (string, error) {
	newSessionMu.Lock()
	defer newSessionMu.Unlock()
	dir := SessionsDir(root)
	if dir == "" {
		return "", fmt.Errorf("note store not initialized")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	base := time.Now().Format("20060102-150405")
	id := base
	for i := 1; ; i++ {
		_, errJSON := os.Stat(filepath.Join(dir, id+".json"))
		_, errMD := os.Stat(filepath.Join(dir, id+".md"))
		if os.IsNotExist(errJSON) && os.IsNotExist(errMD) {
			break
		}
		id = fmt.Sprintf("%s-%d", base, i)
	}
	data := SessionData{ID: id, Messages: []Msg{}, Updated: time.Now().Format(time.RFC3339)}
	path := filepath.Join(dir, id+".json")
	if err := writeSessionFile(path, data); err != nil {
		return "", err
	}
	// The id loop may reuse a previously deleted session's id: clear its tombstone first.
	sessionCache.mu.Lock()
	delete(sessionCache.deleted, cacheKeyFor(path))
	sessionCache.mu.Unlock()
	entry, err := cacheEntryFor(root, id)
	if err != nil {
		return "", err
	}
	entry.mu.Lock()
	entry.data = data
	entry.loaded = true
	entry.dirty = false
	entry.cortexCache = nil
	entry.mu.Unlock()
	// The id may have been reused from a deleted session: drop any stale summary so the fresh
	// (empty) session is re-derived from its file instead of inheriting the old one.
	sessionIndexForget(root, id)
	searchIndexForget(root, id)
	return id, nil
}
