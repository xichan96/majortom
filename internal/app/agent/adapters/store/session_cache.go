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
	started bool
}{entries: map[string]*sessionCacheEntry{}}

// newSessionMu serializes session-id allocation in cachedNewSessionFile.
var newSessionMu sync.Mutex

func cacheEntryFor(root, id string) (*sessionCacheEntry, error) {
	path, err := sessionFilePath(root, id)
	if err != nil {
		return nil, err
	}
	key := path
	if abs, absErr := filepath.Abs(path); absErr == nil {
		key = abs
	}
	sessionCache.mu.Lock()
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
	entries := make([]*sessionCacheEntry, 0, len(sessionCache.entries))
	for _, e := range sessionCache.entries {
		entries = append(entries, e)
	}
	sessionCache.mu.Unlock()
	for _, e := range entries {
		e.mu.Lock()
		if e.dirty && e.loaded {
			if err := writeSessionFile(e.path, e.data); err == nil {
				e.dirty = false
			}
		}
		e.mu.Unlock()
	}
}

// FlushSession forces the current in-memory state of one session to disk.
func FlushSession(root, id string) error {
	path, err := sessionFilePath(root, id)
	if err != nil {
		return err
	}
	key := path
	if abs, absErr := filepath.Abs(path); absErr == nil {
		key = abs
	}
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
	defer entry.mu.Unlock()
	entry.data = cloneSessionData(data)
	entry.loaded = true
	entry.cortexCache = nil
	if err := writeSessionFile(entry.path, entry.data); err != nil {
		entry.dirty = true
		return err
	}
	entry.dirty = false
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
	defer entry.mu.Unlock()
	if err := entry.ensureLoadedLocked(); err != nil {
		entry.data = SessionData{ID: id, Messages: []Msg{}}
		entry.loaded = true
	}
	entry.data.Workspace = workspace
	entry.markDirtyLocked()
	return nil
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
	return id, nil
}
