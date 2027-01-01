package core

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// BackgroundTasks lists background tasks owned by sessionID (empty sessionID
// returns all tasks; only hosts/API callers use that for diagnostics).
func (rt *Runtime) BackgroundTasks(sessionID, status string) []BackgroundTaskRecord {
	if rt == nil || rt.taskMgr == nil {
		return nil
	}
	if strings.TrimSpace(sessionID) == "" {
		records := rt.taskMgr.store.listTasks()
		out := make([]BackgroundTaskRecord, 0, len(records))
		for _, rec := range records {
			if strings.TrimSpace(status) == "" || rec.Status == strings.TrimSpace(status) {
				out = append(out, rec)
			}
		}
		return out
	}
	return rt.taskMgr.List(sessionID, status)
}

// BackgroundTaskStatus returns one task owned by sessionID.
func (rt *Runtime) BackgroundTaskStatus(sessionID, taskID string) (BackgroundTaskRecord, error) {
	if rt == nil || rt.taskMgr == nil {
		return BackgroundTaskRecord{}, errors.New("background task manager not available")
	}
	return rt.taskMgr.Status(sessionID, taskID)
}

// CancelBackgroundTask cancels a task owned by sessionID.
func (rt *Runtime) CancelBackgroundTask(sessionID, taskID string) (BackgroundTaskRecord, error) {
	if rt == nil || rt.taskMgr == nil {
		return BackgroundTaskRecord{}, errors.New("background task manager not available")
	}
	return rt.taskMgr.Cancel(sessionID, taskID)
}

// PendingBackgroundNotifications returns the number of undelivered inbox
// notifications for sessionID.
func (rt *Runtime) PendingBackgroundNotifications(sessionID string) int {
	if rt == nil || rt.taskMgr == nil {
		return 0
	}
	return len(rt.taskMgr.store.pendingInbox(sessionID))
}

// FormatBackgroundTasks renders the task list for the /tasks command.
func (rt *Runtime) FormatBackgroundTasks(sessionID string) string {
	tasks := rt.BackgroundTasks(sessionID, "")
	shells := rt.BackgroundShells(sessionID)
	if len(tasks) == 0 && len(shells) == 0 {
		return "(no background tasks)"
	}
	running := 0
	var b strings.Builder
	for _, t := range tasks {
		if t.Status == TaskStatusRunning || t.Status == TaskStatusQueued {
			running++
		}
	}
	for _, sh := range shells {
		if sh.Status == "running" {
			running++
		}
	}
	fmt.Fprintf(&b, "Background tasks (active %d / total %d):\n", running, len(tasks)+len(shells))
	for _, t := range tasks {
		line := fmt.Sprintf("  [%s] %s profile=%s workspace=%s", t.Status, t.ID, t.PermissionProfile, t.Workspace)
		if t.DurationMS > 0 {
			line += fmt.Sprintf(" · %s", (time.Duration(t.DurationMS) * time.Millisecond).Round(100*time.Millisecond))
		}
		if t.Worktree {
			line += " · worktree"
		}
		b.WriteString(line + "\n")
		if t.Error != "" {
			fmt.Fprintf(&b, "    error: %s\n", clipRunes(t.Error, 200))
		}
		if preview := strings.TrimSpace(t.Output); preview != "" {
			fmt.Fprintf(&b, "    output: %s\n", clipRunes(preview, 200))
		}
	}
	for _, sh := range shells {
		line := fmt.Sprintf("  [%s] %s shell %s", sh.Status, sh.ID, clipRunes(sh.Command, 200))
		if sh.DurationMS > 0 {
			line += fmt.Sprintf(" · %s", (time.Duration(sh.DurationMS) * time.Millisecond).Round(100*time.Millisecond))
		}
		b.WriteString(line + "\n")
		if sh.Error != "" {
			fmt.Fprintf(&b, "    error: %s\n", clipRunes(sh.Error, 200))
		}
		if preview := strings.TrimSpace(sh.Output); preview != "" {
			fmt.Fprintf(&b, "    output: %s\n", clipRunes(preview, 200))
		}
	}
	return strings.TrimRight(b.String(), "\n")
}
