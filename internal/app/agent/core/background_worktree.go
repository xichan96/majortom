package core

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// createTaskWorktree creates an isolated git worktree for a background task.
// It requires the origin workspace to be inside a git repository.
func createTaskWorktree(host *Runtime, originWorkspace, taskID string) (string, error) {
	ws := strings.TrimSpace(originWorkspace)
	if ws == "" {
		ws = host.workspaceDir()
	}
	out, err := exec.Command("git", "-C", ws, "rev-parse", "--is-inside-work-tree").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "true" {
		return "", fmt.Errorf("background_task_worktree requires a git workspace: %v %s", err, strings.TrimSpace(string(out)))
	}
	dir := filepath.Join(host.Config.DataDir, "worktrees", taskID)
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return "", err
	}
	if out, err := exec.Command("git", "-C", ws, "worktree", "add", "--detach", dir, "HEAD").CombinedOutput(); err != nil {
		return "", fmt.Errorf("git worktree add failed: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return dir, nil
}

func removeTaskWorktree(originWorkspace, path string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	if strings.TrimSpace(originWorkspace) != "" {
		_ = exec.Command("git", "-C", originWorkspace, "worktree", "remove", "--force", path).Run()
	}
	_ = os.RemoveAll(path)
}
