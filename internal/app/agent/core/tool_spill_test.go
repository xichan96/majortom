package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xichan96/cortex/agent/pipeline"

	"github.com/xichan96/majortom/internal/config"
)

func TestToolResultSpillDirDefaultsUnderDataDir(t *testing.T) {
	dataDir := t.TempDir()
	got := toolResultSpillDir(config.Config{DataDir: dataDir})
	if want := filepath.Join(dataDir, "tool-results"); got != want {
		t.Fatalf("spill dir = %q, want %q", got, want)
	}
	custom := filepath.Join(dataDir, "elsewhere")
	if got := toolResultSpillDir(config.Config{DataDir: dataDir, ToolResultSpillDir: custom}); got != custom {
		t.Fatalf("spill dir = %q, want the configured %q", got, custom)
	}
}

func TestToolResultSpillWriterRespectsToggle(t *testing.T) {
	cfg := config.Config{DataDir: t.TempDir()}
	if cfg.ToolResultSpill {
		t.Fatal("zero value must not enable spilling")
	}
	if w := toolResultSpillWriter(cfg, "s1"); w != nil {
		t.Fatalf("writer = %v, want nil when spilling is off", w)
	}
	cfg.ToolResultSpill = true
	if w := toolResultSpillWriter(cfg, "s1"); w == nil {
		t.Fatal("writer is nil when spilling is on")
	}
}

func TestToolResultSpillWriterWritesUnderSessionDir(t *testing.T) {
	dataDir := t.TempDir()
	cfg := config.Config{DataDir: dataDir, ToolResultSpill: true}
	w := toolResultSpillWriter(cfg, "session-1")
	if w == nil {
		t.Fatal("writer is nil")
	}
	path, err := w.Spill(t.Context(), &pipeline.Call{ID: "call-1", Name: "Bash", SessionID: "task-abc"}, "big output")
	if err != nil {
		t.Fatalf("Spill: %v", err)
	}
	// The task- prefix is stripped so a task session shares its parent's dir.
	wantDir := filepath.Join(dataDir, "tool-results", "abc")
	if !strings.HasPrefix(path, wantDir+string(filepath.Separator)) {
		t.Fatalf("path = %q, want under %q", path, wantDir)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "big output" {
		t.Fatalf("read spill = %q, %v", data, err)
	}
}

func TestCleanupToolResultSpillDropsExpiredFiles(t *testing.T) {
	dataDir := t.TempDir()
	cfg := config.Config{DataDir: dataDir, ToolResultSpill: true, ToolResultSpillRetentionDays: 7}
	dir := filepath.Join(toolResultSpillDir(cfg), "s1")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	oldPath := filepath.Join(dir, "old.txt")
	newPath := filepath.Join(dir, "new.txt")
	for _, p := range []string{oldPath, newPath} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-8 * 24 * time.Hour)
	if err := os.Chtimes(oldPath, old, old); err != nil {
		t.Fatal(err)
	}
	if removed := cleanupToolResultSpill(cfg, time.Now()); removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatalf("expired spill still present: %v", err)
	}
	if _, err := os.Stat(newPath); err != nil {
		t.Fatalf("fresh spill was removed: %v", err)
	}
}

func TestCleanupToolResultSpillNoopWhenDisabled(t *testing.T) {
	dataDir := t.TempDir()
	cfg := config.Config{DataDir: dataDir}
	dir := filepath.Join(toolResultSpillDir(cfg), "s1")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	oldPath := filepath.Join(dir, "old.txt")
	if err := os.WriteFile(oldPath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(oldPath, old, old); err != nil {
		t.Fatal(err)
	}
	if removed := cleanupToolResultSpill(cfg, time.Now()); removed != 0 {
		t.Fatalf("removed = %d, want 0 when spilling is disabled", removed)
	}
}

func TestFactoryConfigInstallsSpillWriterAndReadRoot(t *testing.T) {
	dataDir := t.TempDir()
	cfg := Config{Provider: "openai", Model: "gpt-4o", DataDir: dataDir, ToolResultSpill: true}
	got := buildSessionFactoryConfig(cfg, t.TempDir(), nil)
	if got.ToolPipeline.SpillWriter == nil {
		t.Fatal("SpillWriter is nil with tool_result_spill on")
	}
	if got.ToolPipeline.SpillThresholdFactor != 1 {
		t.Fatalf("SpillThresholdFactor = %d, want 1", got.ToolPipeline.SpillThresholdFactor)
	}
	spillDir := toolResultSpillDir(cfg)
	found := false
	for _, root := range got.AllowedReadRoots {
		if root == spillDir {
			found = true
		}
	}
	if !found {
		t.Fatalf("AllowedReadRoots = %v, want it to contain %q", got.AllowedReadRoots, spillDir)
	}

	cfg.ToolResultSpill = false
	got = buildSessionFactoryConfig(cfg, t.TempDir(), nil)
	if got.ToolPipeline.SpillWriter != nil {
		t.Fatal("SpillWriter must stay nil when tool_result_spill is off")
	}
	for _, root := range got.AllowedReadRoots {
		if root == spillDir {
			t.Fatalf("AllowedReadRoots = %v, must not contain the spill dir when spilling is off", got.AllowedReadRoots)
		}
	}
}
