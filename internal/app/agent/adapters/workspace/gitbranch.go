// Package workspace adapts workspace-level helpers (git branch discovery, etc.).
package workspace

import (
	"os"
	"path/filepath"
	"strings"
)

// GitBranch reads the current branch name of the git repository containing dir (no external git binary; empty on failure).
func GitBranch(dir string) string {
	if strings.TrimSpace(dir) == "" {
		dir, _ = os.Getwd()
	}
	if dir == "" {
		return ""
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	for {
		gitPath := filepath.Join(dir, ".git")
		st, err := os.Stat(gitPath)
		if err == nil {
			gitDir := gitPath
			if !st.IsDir() {
				if raw, rerr := os.ReadFile(gitPath); rerr == nil {
					line := strings.TrimSpace(string(raw))
					if strings.HasPrefix(line, "gitdir:") {
						target := strings.TrimSpace(strings.TrimPrefix(line, "gitdir:"))
						if !filepath.IsAbs(target) {
							target = filepath.Join(dir, target)
						}
						gitDir = target
					}
				}
			}
			if raw, rerr := os.ReadFile(filepath.Join(gitDir, "HEAD")); rerr == nil {
				line := strings.TrimSpace(string(raw))
				if strings.HasPrefix(line, "ref: ") {
					ref := strings.TrimSpace(strings.TrimPrefix(line, "ref: "))
					return strings.TrimPrefix(ref, "refs/heads/")
				}
				if len(line) >= 7 {
					return line[:7]
				}
				return ""
			}
			return ""
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
