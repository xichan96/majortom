package core

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/xichan96/majortom/internal/app/agent/adapters/store"
	"github.com/xichan96/majortom/internal/appdto"
)

// SessionLog manages the Markdown log file of the current session; structured history is persisted by adapters/store.
// mu guards the writer: a turn goroutine appends entries while a closing runtime
// flushes the file, so Write / Switch / Close must not race.
type SessionLog struct {
	mu  sync.Mutex
	f   *os.File
	w   *bufio.Writer
	dir string
	id  string
}

// NewSessionLog creates a new session file and opens its Markdown log.
func NewSessionLog(st *store.Store) *SessionLog {
	if st == nil {
		return nil
	}
	id, err := store.NewSessionFile(st.Dir)
	if err != nil {
		return nil
	}
	dir := store.SessionsDir(st.Dir)
	f, err := os.OpenFile(filepath.Join(dir, id+".md"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil
	}
	w := bufio.NewWriterSize(f, 32<<10)
	_, _ = fmt.Fprintf(w, "# Session %s\n\n", time.Now().Format(time.RFC3339))
	return &SessionLog{f: f, w: w, dir: dir, id: id}
}

// ID returns the current session ID.
func (s *SessionLog) ID() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.id
}

// SaveHistory writes the structured conversation history to <sessions>/<id>.json.
func (s *SessionLog) SaveHistory(history []Msg) {
	if s == nil {
		return
	}
	s.mu.Lock()
	dir, id := s.dir, s.id
	s.mu.Unlock()
	if dir == "" || id == "" {
		return
	}
	root := filepath.Dir(dir)
	data, err := store.LoadSession(root, id)
	if err != nil {
		data = SessionData{ID: id}
	}
	data.Messages = append([]Msg(nil), history...)
	_ = store.SaveSession(root, data)
}

// SaveGoal persists the goal/plan state of the current session (keeping the existing message history).
func (s *SessionLog) SaveGoal(goal *GoalState) {
	if s == nil {
		return
	}
	s.mu.Lock()
	dir, id := s.dir, s.id
	s.mu.Unlock()
	if dir == "" || id == "" {
		return
	}
	root := filepath.Dir(dir)
	_ = store.SaveSessionGoal(root, id, goal)
}

// Switch switches to an existing session (appending to its Markdown log).
func (s *SessionLog) Switch(st *store.Store, id string) error {
	if st == nil {
		return fmt.Errorf("note store not initialized")
	}
	if _, err := store.LoadSession(st.Dir, id); err != nil {
		return err
	}
	dir := store.SessionsDir(st.Dir)
	f, err := os.OpenFile(filepath.Join(dir, id+".md"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.w != nil {
		_ = s.w.Flush()
	}
	if s.f != nil {
		_ = s.f.Close()
	}
	s.f = f
	s.w = bufio.NewWriterSize(f, 32<<10)
	s.dir = dir
	s.id = id
	_, _ = fmt.Fprintf(s.w, "\n---\n\n# Resumed session %s\n\n", time.Now().Format(time.RFC3339))
	return nil
}

// Write appends one entry.
func (s *SessionLog) Write(role, content string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.w == nil || strings.TrimSpace(content) == "" {
		return
	}
	_, _ = fmt.Fprintf(s.w, "## %s\n\n%s\n\n", role, content)
}

// Close flushes and closes the log file.
func (s *SessionLog) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.w != nil {
		_ = s.w.Flush()
		s.w = nil
	}
	if s.f != nil {
		_ = s.f.Close()
		s.f = nil
	}
}

// NewEmptySession creates a new session and returns its ID.
func NewEmptySession(st *store.Store) (string, error) {
	sl := NewSessionLog(st)
	if sl == nil {
		return "", fmt.Errorf("failed to create session")
	}
	id := sl.ID()
	sl.Close()
	return id, nil
}

// ResumeSession resumes the given session: switch the log file, restore the conversation history and goal state.
func (rt *Runtime) ResumeSession(id string) (SessionData, error) {
	if rt == nil || rt.Store == nil {
		return SessionData{}, errors.New("runtime not initialized")
	}
	data, err := store.LoadSession(rt.Store.Dir, id)
	if err != nil {
		return SessionData{}, err
	}
	rt.closeActiveSession()
	if rt.SessionLog == nil {
		rt.SessionLog = &SessionLog{dir: store.SessionsDir(rt.Store.Dir), id: data.ID}
	}
	if err := rt.SessionLog.Switch(rt.Store, data.ID); err != nil {
		return SessionData{}, err
	}
	rt.setActiveSessionID(data.ID)
	if rt.Agent != nil {
		rt.Agent.History = append([]Msg(nil), data.Messages...)
	}
	if rt.Toolbox != nil {
		rt.Toolbox.AuditSession = data.ID
		rt.Toolbox.AuditRole = rt.activeRoleName()
	}
	if rt.Goal != nil {
		rt.Goal.Load(data.Goal)
	}
	if strings.TrimSpace(data.Workspace) != "" {
		rt.restoreStoredWorkspace(data.Workspace)
	}
	return data, nil
}

func SaveSessionGoal(root, id string, goal *GoalState) error {
	return store.SaveSessionGoal(root, id, goal)
}

// TouchSession marks the session as updated now and makes its current in-memory state visible to
// ListSessions, so a session whose turn just started shows up in the list right away.
func TouchSession(st *store.Store, id string) error {
	if st == nil || strings.TrimSpace(id) == "" {
		return nil
	}
	return store.TouchSession(st.Dir, id)
}

// ListSessions lists recent sessions. Internal background-task sessions are
// hidden from user-facing lists.
func ListSessions(st *store.Store, limit int) []SessionMeta {
	if st == nil {
		return nil
	}
	all := store.ListSessions(st.Dir, 0)
	out := make([]SessionMeta, 0, len(all))
	for _, s := range all {
		if strings.HasPrefix(s.ID, "task-") {
			continue
		}
		out = append(out, s)
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// SearchSessions runs a full-text query over the persisted sessions. Internal background-task
// sessions are hidden from user-facing results, matching ListSessions.
func SearchSessions(st *store.Store, query string, fields []string, limit int) appdto.SearchResult {
	return SearchSessionsScoped(st, query, SearchScope{Fields: fields, Limit: limit})
}

// searchQueryTimeout bounds how long a search waits for the index to catch up with the session
// files. A query that runs out of time returns the already-indexed part with Complete=false
// instead of blocking the UI (docs/designs/harness-borrowing.md §3.2).
const searchQueryTimeout = 250 * time.Millisecond

// SearchScope narrows a full-text query. The zero value searches every session and workspace
// with the default field set.
type SearchScope struct {
	// Fields lists the searched fields; empty means the default field set.
	Fields []string
	// Limit caps the number of hits (0 = no cap).
	Limit int
	// Workspace restricts hits to sessions whose working directory is this path. Empty
	// searches every workspace.
	Workspace string
}

// SearchSessionsScoped runs a full-text query with an explicit scope.
func SearchSessionsScoped(st *store.Store, query string, scope SearchScope) appdto.SearchResult {
	if st == nil {
		return appdto.SearchResult{Query: query, Fields: scope.Fields, Hits: []appdto.SearchHit{}, Complete: false}
	}
	res := store.SearchSessionsWithOptions(st.Dir, query, store.SearchOptions{
		Fields:    scope.Fields,
		Limit:     scope.Limit,
		Workspace: scope.Workspace,
		Timeout:   searchQueryTimeout,
	})
	kept := make([]appdto.SearchHit, 0, len(res.Hits))
	for _, h := range res.Hits {
		if strings.HasPrefix(h.SessionID, "task-") {
			continue
		}
		kept = append(kept, h)
	}
	res.Hits = kept
	res.Total = len(kept)
	return res
}

// LoadSession reads the persisted data of the given session.
func LoadSession(st *store.Store, id string) (SessionData, error) {
	if st == nil {
		return SessionData{}, errors.New("note store not initialized")
	}
	return store.LoadSession(st.Dir, id)
}

// DeleteSession removes a session and its persisted history (JSON history + Markdown log).
func DeleteSession(st *store.Store, id string) error {
	if st == nil {
		return errors.New("note store not initialized")
	}
	return store.DeleteSession(st.Dir, id)
}

// RenameSession sets (or clears, with an empty title) the user-visible session title.
func RenameSession(st *store.Store, id, title string) (string, error) {
	if st == nil {
		return "", errors.New("note store not initialized")
	}
	return store.RenameSession(st.Dir, id, title)
}

// FormatSessionList formats the session list.
func FormatSessionList(sessions []SessionMeta, currentID string) string {
	return store.FormatSessionList(sessions, currentID)
}

// ResolveSessionRef resolves an index or session ID to a session ID.
func ResolveSessionRef(st *store.Store, ref string) (string, error) {
	if st == nil {
		return "", errors.New("note store not initialized")
	}
	return store.ResolveSessionRef(st.Dir, ref)
}
