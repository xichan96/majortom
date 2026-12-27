package files

import (
	"os"
	"path/filepath"
	"testing"
)

func TestManagerChanges(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MAJORTOM_HOME", home)
	ws := t.TempDir()
	initRepo(t, ws)
	commit(t, ws, map[string]string{"a.txt": "one\n", "b.txt": "two\n"})

	m := NewManager(ws)
	if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte("one\nTWO\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(ws, "b.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "new.txt"), []byte("fresh\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	changes, err := m.Changes("workspace")
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if !changes.IsGitRepo {
		t.Fatalf("expected a git repo: %+v", changes)
	}
	got := map[string]string{}
	for _, f := range changes.Files {
		got[f.Path] = f.Status
	}
	if got["a.txt"] != "M" || got["b.txt"] != "D" || got["new.txt"] != "A" {
		t.Fatalf("unexpected statuses: %+v", got)
	}
}

func TestManagerChangesOutsideRepo(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MAJORTOM_HOME", home)
	changes, err := NewManager(t.TempDir()).Changes("workspace")
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if changes.IsGitRepo || len(changes.Files) != 0 {
		t.Fatalf("expected no repo and no files: %+v", changes)
	}
}
