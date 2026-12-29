package core

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/xichan96/majortom/internal/config"
)

const (
	TaskStatusQueued      = "queued"
	TaskStatusRunning     = "running"
	TaskStatusDone        = "done"
	TaskStatusFailed      = "failed"
	TaskStatusCancelled   = "cancelled"
	TaskStatusTimeout     = "timeout"
	TaskStatusInterrupted = "interrupted"
)

func taskStatusTerminal(status string) bool {
	switch status {
	case TaskStatusDone, TaskStatusFailed, TaskStatusCancelled, TaskStatusTimeout, TaskStatusInterrupted:
		return true
	default:
		return false
	}
}

// BackgroundTaskRecord is the persisted state of one background agent task.
type BackgroundTaskRecord struct {
	ID                string    `json:"id"`
	OriginSessionID   string    `json:"origin_session_id"`
	TaskSessionID     string    `json:"task_session_id"`
	Instruction       string    `json:"instruction"`
	Model             string    `json:"model,omitempty"`
	PermissionProfile string    `json:"permission_profile"`
	Workspace         string    `json:"workspace"`
	OriginWorkspace   string    `json:"origin_workspace,omitempty"`
	Worktree          bool      `json:"worktree,omitempty"`
	Status            string    `json:"status"`
	CreatedAt         time.Time `json:"created_at"`
	StartedAt         time.Time `json:"started_at,omitempty"`
	FinishedAt        time.Time `json:"finished_at,omitempty"`
	DurationMS        int64     `json:"duration_ms,omitempty"`
	Output            string    `json:"output,omitempty"`
	Error             string    `json:"error,omitempty"`
	OwnerPID          int       `json:"owner_pid,omitempty"`
	Attempts          int       `json:"attempts,omitempty"`
	ToolCalls         int       `json:"tool_calls,omitempty"`
	PromptTokens      int       `json:"prompt_tokens,omitempty"`
	CompletionTokens  int       `json:"completion_tokens,omitempty"`
	TotalTokens       int       `json:"total_tokens,omitempty"`
	CostUSD           float64   `json:"cost_usd,omitempty"`
}

// inboxEntry is one pending notification for a conversation session. Summary
// is structured, bounded, and delivered as untrusted data (never as a user
// instruction).
type inboxEntry struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"` // background_task | background_shell
	TaskID    string    `json:"task_id,omitempty"`
	Status    string    `json:"status,omitempty"`
	Summary   string    `json:"summary"`
	CreatedAt time.Time `json:"created_at"`
	Delivered bool      `json:"delivered,omitempty"`
}

type backgroundTaskStore struct {
	tasksDir string
	inboxDir string
	mu       sync.Mutex
}

func newBackgroundTaskStore(dataDir string) *backgroundTaskStore {
	root := strings.TrimSpace(dataDir)
	if root == "" {
		root = config.DefaultDataDir()
	}
	return &backgroundTaskStore{
		tasksDir: filepath.Join(root, "tasks"),
		inboxDir: filepath.Join(root, "inbox"),
	}
}

func randomTaskID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

func validTaskID(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp." + randomTaskID()[:8]
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (s *backgroundTaskStore) taskPath(id string) (string, error) {
	if !validTaskID(id) {
		return "", fmt.Errorf("invalid task id %q", id)
	}
	return filepath.Join(s.tasksDir, id+".json"), nil
}

func (s *backgroundTaskStore) saveTask(rec BackgroundTaskRecord) error {
	path, err := s.taskPath(rec.ID)
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return withFileLock(path, func() error { return writeFileAtomic(path, raw) })
}

func (s *backgroundTaskStore) loadTask(id string) (BackgroundTaskRecord, error) {
	path, err := s.taskPath(id)
	if err != nil {
		return BackgroundTaskRecord{}, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return BackgroundTaskRecord{}, err
	}
	var rec BackgroundTaskRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return BackgroundTaskRecord{}, fmt.Errorf("parse task %s: %w", id, err)
	}
	if rec.ID == "" {
		rec.ID = id
	}
	return rec, nil
}

func (s *backgroundTaskStore) listTasks() []BackgroundTaskRecord {
	entries, err := os.ReadDir(s.tasksDir)
	if err != nil {
		return nil
	}
	out := make([]BackgroundTaskRecord, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		rec, err := s.loadTask(id)
		if err != nil {
			continue
		}
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out
}

func (s *backgroundTaskStore) deleteTask(id string) error {
	path, err := s.taskPath(id)
	if err != nil {
		return err
	}
	return withFileLock(path, func() error { return os.Remove(path) })
}

func inboxKey(sessionID string) string {
	sum := sha256.Sum256([]byte(sessionID))
	return hex.EncodeToString(sum[:16])
}

func (s *backgroundTaskStore) inboxPath(sessionID string) string {
	return filepath.Join(s.inboxDir, inboxKey(sessionID)+".json")
}

func (s *backgroundTaskStore) loadInboxLocked(sessionID string) []inboxEntry {
	raw, err := os.ReadFile(s.inboxPath(sessionID))
	if err != nil {
		return nil
	}
	var entries []inboxEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil
	}
	return entries
}

func (s *backgroundTaskStore) saveInboxLocked(sessionID string, entries []inboxEntry) error {
	if len(entries) == 0 {
		_ = os.Remove(s.inboxPath(sessionID))
		return nil
	}
	raw, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return writeFileAtomic(s.inboxPath(sessionID), raw)
}

// withFileLock serializes cross-process writers of one state file using an
// exclusive lock file next to it (cross-platform, stale-lock recovery).
func withFileLock(path string, fn func() error) error {
	lockPath := path + ".lock"
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return err
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_ = f.Close()
			defer os.Remove(lockPath)
			return fn()
		}
		if st, statErr := os.Stat(lockPath); statErr == nil && time.Since(st.ModTime()) > 10*time.Second {
			_ = os.Remove(lockPath)
			continue
		}
		if time.Now().After(deadline) {
			// Best effort: proceed rather than dropping a notification forever.
			return fn()
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func (s *backgroundTaskStore) appendInbox(sessionID string, entry inboxEntry) error {
	if strings.TrimSpace(sessionID) == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := s.inboxPath(sessionID)
	return withFileLock(path, func() error {
		return s.appendInboxLocked(sessionID, entry)
	})
}

func (s *backgroundTaskStore) appendInboxLocked(sessionID string, entry inboxEntry) error {
	entries := s.loadInboxLocked(sessionID)
	if entry.ID == "" {
		entry.ID = randomTaskID()
	}
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now()
	}
	// Deduplicate a retried completion notification for the same task/status.
	if entry.TaskID != "" {
		for i := range entries {
			if entries[i].TaskID == entry.TaskID && entries[i].Kind == entry.Kind && entries[i].Status == entry.Status && !entries[i].Delivered {
				return nil
			}
		}
	}
	entries = append(entries, entry)
	// Keep pending entries and a bounded tail of delivered history.
	pending := make([]inboxEntry, 0, len(entries))
	delivered := make([]inboxEntry, 0)
	for _, e := range entries {
		if e.Delivered {
			delivered = append(delivered, e)
		} else {
			pending = append(pending, e)
		}
	}
	if len(delivered) > 100 {
		delivered = delivered[len(delivered)-100:]
	}
	out := append(pending, delivered...)
	return s.saveInboxLocked(sessionID, out)
}

func (s *backgroundTaskStore) pendingInbox(sessionID string) []inboxEntry {
	if strings.TrimSpace(sessionID) == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entries := s.loadInboxLocked(sessionID)
	out := make([]inboxEntry, 0)
	for _, e := range entries {
		if !e.Delivered {
			out = append(out, e)
		}
	}
	return out
}

func (s *backgroundTaskStore) markInboxDelivered(sessionID string, ids []string) {
	if strings.TrimSpace(sessionID) == "" || len(ids) == 0 {
		return
	}
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := s.inboxPath(sessionID)
	_ = withFileLock(path, func() error {
		entries := s.loadInboxLocked(sessionID)
		for i := range entries {
			if want[entries[i].ID] {
				entries[i].Delivered = true
			}
		}
		return s.saveInboxLocked(sessionID, entries)
	})
}
