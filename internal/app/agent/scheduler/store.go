package scheduler

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Store persists tasks.json and the per-task runs/*.jsonl files under
// <data_dir>/scheduled_tasks.
type Store struct {
	dir string
	mu  sync.Mutex
}

// NewStore prepares the scheduled_tasks directory layout.
func NewStore(dataDir string) (*Store, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("data dir must not be empty")
	}
	dir := filepath.Join(dataDir, "scheduled_tasks")
	if err := os.MkdirAll(filepath.Join(dir, "runs"), 0o700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o700); err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

// Dir returns the scheduled_tasks root directory.
func (s *Store) Dir() string { return s.dir }

// ScriptsDir is the working directory of script tasks.
func (s *Store) ScriptsDir() string { return filepath.Join(s.dir, "scripts") }

func (s *Store) tasksPath() string { return filepath.Join(s.dir, "tasks.json") }

func (s *Store) runsDir() string { return filepath.Join(s.dir, "runs") }

func (s *Store) runPath(taskID string) string {
	return filepath.Join(s.runsDir(), taskID+".jsonl")
}

// LoadTasks reads tasks.json; a missing file is an empty task list.
func (s *Store) LoadTasks() ([]Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadTasksLocked()
}

func (s *Store) loadTasksLocked() ([]Task, error) {
	b, err := os.ReadFile(s.tasksPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return nil, nil
	}
	var tasks []Task
	if err := json.Unmarshal(b, &tasks); err != nil {
		return nil, err
	}
	return tasks, nil
}

// SaveTasks writes tasks.json atomically (temp file + rename).
func (s *Store) SaveTasks(tasks []Task) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveTasksLocked(tasks)
}

func (s *Store) saveTasksLocked(tasks []Task) error {
	if tasks == nil {
		tasks = []Task{}
	}
	b, err := json.MarshalIndent(tasks, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(s.tasksPath(), b, 0o600)
}

// writeFileAtomic writes data to a temporary sibling file and renames it into place.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, perm); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// AppendRun appends one run record and trims the file to the newest MaxRunsPerTask entries.
func (s *Store) AppendRun(run Run) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.appendRunLocked(run)
}

func (s *Store) appendRunLocked(run Run) error {
	if strings.TrimSpace(run.TaskID) == "" {
		return errors.New("run task id must not be empty")
	}
	if err := os.MkdirAll(s.runsDir(), 0o700); err != nil {
		return err
	}
	line, err := json.Marshal(run)
	if err != nil {
		return err
	}
	path := s.runPath(run.TaskID)
	// #nosec G304 -- the path is <runs dir>/<validated task id>.jsonl, built inside the store.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return s.trimRunsLocked(run.TaskID)
}

// trimRunsLocked keeps at most MaxRunsPerTask lines, dropping the oldest.
func (s *Store) trimRunsLocked(taskID string) error {
	path := s.runPath(taskID)
	lines, err := readLines(path)
	if err != nil {
		return err
	}
	if len(lines) <= MaxRunsPerTask {
		return nil
	}
	kept := lines[len(lines)-MaxRunsPerTask:]
	return writeFileAtomic(path, []byte(strings.Join(kept, "\n")+"\n"), 0o600)
}

func readLines(path string) ([]string, error) {
	// #nosec G304 -- the path is always built by the store under its own runs dir.
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var out []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line != "" {
			out = append(out, line)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// ListRuns returns the recorded runs of a task, oldest first.
func (s *Store) ListRuns(taskID string) ([]Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listRunsLocked(taskID)
}

func (s *Store) listRunsLocked(taskID string) ([]Run, error) {
	lines, err := readLines(s.runPath(taskID))
	if err != nil {
		return nil, err
	}
	out := make([]Run, 0, len(lines))
	for _, line := range lines {
		var r Run
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			continue // skip corrupt lines rather than losing the whole history
		}
		out = append(out, r)
	}
	return out, nil
}

// DeleteRuns removes the run history of a task.
func (s *Store) DeleteRuns(taskID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := os.Remove(s.runPath(taskID))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// RecoverInterrupted marks runs left in status "running" (the process was killed) as failed.
// It returns the number of runs it rewrote.
func (s *Store) RecoverInterrupted() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.runsDir())
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	fixed := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		fixed += s.recoverFileLocked(filepath.Join(s.runsDir(), e.Name()))
	}
	return fixed, nil
}

// recoverFileLocked rewrites one runs/*.jsonl file, turning stale "running" entries into
// "failed". It returns how many entries it changed.
func (s *Store) recoverFileLocked(path string) int {
	lines, err := readLines(path)
	if err != nil {
		return 0
	}
	fixed := 0
	for i, line := range lines {
		if next, ok := markInterrupted(line); ok {
			lines[i] = next
			fixed++
		}
	}
	if fixed > 0 {
		_ = writeFileAtomic(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
	}
	return fixed
}

// markInterrupted rewrites one JSONL line when it is a stale "running" run.
func markInterrupted(line string) (string, bool) {
	var r Run
	if err := json.Unmarshal([]byte(line), &r); err != nil || r.Status != StatusRunning {
		return "", false
	}
	r.Status = StatusFailed
	r.Error = "interrupted: process exited while the run was in progress"
	if !r.StartedAt.IsZero() {
		r.FinishedAt = time.Now()
		r.DurationMS = r.FinishedAt.Sub(r.StartedAt).Milliseconds()
	}
	b, err := json.Marshal(r)
	if err != nil {
		return "", false
	}
	return string(b), true
}

// newID returns a 12-hex random identifier.
func newID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return hex.EncodeToString([]byte(time.Now().Format("150405.000")))
	}
	return hex.EncodeToString(b)
}

// truncateHeadTail keeps the first and last maxBytes of s (head + tail ring buffer semantics).
func truncateHeadTail(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= 2*maxBytes {
		return s
	}
	return s[:maxBytes] + "\n…\n" + s[len(s)-maxBytes:]
}
