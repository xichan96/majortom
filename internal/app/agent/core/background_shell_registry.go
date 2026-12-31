package core

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/xichan96/cortex/pkg/shell"
)

// backgroundShellRecentWindow is how long a finished background shell stays
// visible in host listings (matches the TUI's recent window).
const backgroundShellRecentWindow = 5 * time.Minute

// BackgroundShellInfo describes one Bash run_in_background command started by a
// conversation session. It is the shell counterpart of BackgroundTaskRecord and
// lets hosts (TUI / web) render a unified background-activity list.
type BackgroundShellInfo struct {
	ID         string    `json:"id"`
	SessionID  string    `json:"session_id,omitempty"`
	Command    string    `json:"command"`
	Status     string    `json:"status"` // running | done | failed | timed_out | killed
	StartedAt  time.Time `json:"started_at,omitempty"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
	DurationMS int64     `json:"duration_ms,omitempty"`
	ExitCode   int       `json:"exit_code,omitempty"`
	Output     string    `json:"output,omitempty"`
	Error      string    `json:"error,omitempty"`
}

type backgroundShellEntry struct {
	info     BackgroundShellInfo
	mgr      *shell.BackgroundShellManager
	bs       *shell.BackgroundShell
	finished bool
}

// backgroundShellRegistry tracks the background shells of all sessions owned by
// a runtime tree. It is shared by the host runtime and its per-session children
// (the cortex session factory keeps the managers per session and does not expose
// them to hosts, so majortom records what the Bash tool starts).
type backgroundShellRegistry struct {
	mu     sync.Mutex
	shells map[string]*backgroundShellEntry
}

func newBackgroundShellRegistry() *backgroundShellRegistry {
	return &backgroundShellRegistry{shells: map[string]*backgroundShellEntry{}}
}

func (r *backgroundShellRegistry) register(sessionID, shellID, command string, mgr *shell.BackgroundShellManager, bs *shell.BackgroundShell) {
	if r == nil || strings.TrimSpace(shellID) == "" {
		return
	}
	started := time.Now()
	if bs != nil && !bs.StartedAt.IsZero() {
		started = bs.StartedAt
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.shells[shellID] = &backgroundShellEntry{
		info: BackgroundShellInfo{
			ID:        shellID,
			SessionID: sessionID,
			Command:   strings.TrimSpace(command),
			Status:    "running",
			StartedAt: started,
		},
		mgr: mgr,
		bs:  bs,
	}
	r.pruneLocked(time.Now())
}

func (r *backgroundShellRegistry) complete(shellID, status string, exitCode int, output string, err error) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.shells[shellID]
	if e == nil || e.finished {
		return
	}
	e.finishLocked(status, exitCode, output, err)
}

// markGone records a shell that left the cortex manager without a normal
// completion (job_kill, cancel, or session close).
func (r *backgroundShellRegistry) markGone(shellID string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.shells[shellID]
	if e == nil || e.finished {
		return
	}
	e.finishLocked("killed", 0, "", errors.New("killed"))
}

func (e *backgroundShellEntry) finishLocked(status string, exitCode int, output string, err error) {
	now := time.Now()
	e.finished = true
	e.info.Status = status
	e.info.ExitCode = exitCode
	if out := strings.TrimSpace(output); out != "" {
		e.info.Output = clipRunes(out, 4000)
	}
	if err != nil {
		e.info.Error = clipRunes(err.Error(), 500)
	}
	e.info.FinishedAt = now
	if !e.info.StartedAt.IsZero() {
		e.info.DurationMS = now.Sub(e.info.StartedAt).Milliseconds()
	}
}

func (r *backgroundShellRegistry) pruneLocked(now time.Time) {
	for id, e := range r.shells {
		if e.finished && !e.info.FinishedAt.IsZero() && now.Sub(e.info.FinishedAt) > backgroundShellRecentWindow {
			delete(r.shells, id)
		}
	}
}

func (r *backgroundShellRegistry) list(sessionID string) []BackgroundShellInfo {
	if r == nil {
		return nil
	}
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pruneLocked(now)
	out := make([]BackgroundShellInfo, 0, len(r.shells))
	for _, e := range r.shells {
		if sessionID != "" && e.info.SessionID != sessionID {
			continue
		}
		info := e.info
		if !e.finished && e.bs != nil {
			stdout, stderr, _, _ := e.bs.GetOutput()
			if live := strings.TrimSpace(stdout + stderr); live != "" {
				info.Output = clipRunes(live, 4000)
			}
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].StartedAt.Equal(out[j].StartedAt) {
			return out[i].StartedAt.After(out[j].StartedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out
}

func (r *backgroundShellRegistry) cancel(sessionID, shellID string) error {
	if r == nil {
		return fmt.Errorf("background shell %s not found", shellID)
	}
	r.mu.Lock()
	e := r.shells[shellID]
	if e == nil || (sessionID != "" && e.info.SessionID != sessionID) {
		r.mu.Unlock()
		return fmt.Errorf("background shell %s not found", shellID)
	}
	if e.finished {
		r.mu.Unlock()
		return fmt.Errorf("background shell %s already finished", shellID)
	}
	mgr := e.mgr
	r.mu.Unlock()
	if mgr != nil {
		if err := mgr.Kill(shellID); err != nil {
			return err
		}
	}
	r.markGone(shellID)
	return nil
}

// runningDuplicate reports whether sessionID already has an unfinished shell
// running the exact same command, so a second identical background launch can
// be rejected instead of running the same work twice.
func (r *backgroundShellRegistry) runningDuplicate(sessionID, command string) (BackgroundShellInfo, bool) {
	if r == nil {
		return BackgroundShellInfo{}, false
	}
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return BackgroundShellInfo{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.shells {
		if e.finished {
			continue
		}
		if sessionID != "" && e.info.SessionID != "" && e.info.SessionID != sessionID {
			continue
		}
		if strings.TrimSpace(e.info.Command) == cmd {
			return e.info, true
		}
	}
	return BackgroundShellInfo{}, false
}

// liveShell returns the tracked running BackgroundShell for shellID, or nil
// when the shell is unknown, finished or was started outside this registry.
func (r *backgroundShellRegistry) liveShell(shellID string) *shell.BackgroundShell {
	if r == nil || strings.TrimSpace(shellID) == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.shells[shellID]
	if e == nil || e.finished || e.bs == nil {
		return nil
	}
	return e.bs
}

// BackgroundShells lists Bash background shells started by sessionID (an empty
// sessionID returns every shell tracked by this runtime tree).
func (rt *Runtime) BackgroundShells(sessionID string) []BackgroundShellInfo {
	if rt == nil || rt.bgShells == nil {
		return nil
	}
	return rt.bgShells.list(sessionID)
}

// CancelBackgroundShell terminates a running background shell owned by sessionID.
func (rt *Runtime) CancelBackgroundShell(sessionID, shellID string) error {
	if rt == nil || rt.bgShells == nil {
		return errors.New("background shells not available")
	}
	return rt.bgShells.cancel(sessionID, shellID)
}
