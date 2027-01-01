package core

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/xichan96/cortex/agent/pipeline"

	"github.com/xichan96/majortom/internal/config"
)

// toolResultSpillDir resolves the directory tool output is spilled to. An
// explicit tool_result_spill_dir wins; otherwise it lives under the data dir so
// it is cleaned up with the rest of majortom's state.
func toolResultSpillDir(cfg config.Config) string {
	if dir := strings.TrimSpace(cfg.ToolResultSpillDir); dir != "" {
		return dir
	}
	dataDir := strings.TrimSpace(cfg.DataDir)
	if dataDir == "" {
		dataDir = config.DefaultDataDir()
	}
	return filepath.Join(dataDir, "tool-results")
}

// toolResultSpillWriter returns the spill writer for a session, or nil when
// spilling is disabled. The writer keeps one private directory per session
// (0700 dirs, 0600 files, random names) so a spilled tool result can only be
// read back by the session that produced it.
func toolResultSpillWriter(cfg config.Config, sessionID string) pipeline.SpillWriter {
	if !cfg.ToolResultSpill {
		return nil
	}
	dir := toolResultSpillDir(cfg)
	if dir == "" {
		return nil
	}
	_ = os.MkdirAll(dir, 0o700)
	return pipeline.SecureSessionSpillWriter{
		Dir: dir,
		// Task sessions are named "task-<id>"; the prefix is not part of the
		// session identity and would only add a directory level.
		SessionKey: func(id string) string {
			if id == "" {
				id = sessionID
			}
			return strings.TrimPrefix(id, "task-")
		},
	}
}

// cleanupToolResultSpill drops spilled tool output older than the retention
// window. It runs once at runtime start; a failure is never fatal.
func cleanupToolResultSpill(cfg config.Config, now time.Time) int {
	if !cfg.ToolResultSpill {
		return 0
	}
	days := cfg.ToolResultSpillRetentionDays
	if days <= 0 {
		days = 7
	}
	return pipeline.CleanupSessionSpill(toolResultSpillDir(cfg), time.Duration(days)*24*time.Hour, now)
}
