package files

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// initRepo creates a git repository in dir with one committed file and returns it.
func initRepo(t *testing.T, dir string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "user.email", "t@example.com"},
		{"config", "user.name", "t"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func commit(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "-m", "c"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func TestManagerDiff(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MAJORTOM_HOME", home)
	ws := t.TempDir()
	initRepo(t, ws)
	commit(t, ws, map[string]string{"a.txt": "one\ntwo\n"})

	m := NewManager(ws)

	// 工作区改动后，HEAD 侧是提交内容、当前侧是磁盘内容。
	if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte("one\nTWO\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	diff, err := m.Diff("workspace", "a.txt")
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if !diff.IsGitRepo || !diff.Changed {
		t.Fatalf("expected a changed git file, got %+v", diff)
	}
	if diff.Original != "one\ntwo\n" || diff.Current != "one\nTWO\n" {
		t.Fatalf("unexpected sides: %+v", diff)
	}
	if diff.Added || diff.Deleted {
		t.Fatalf("unexpected added/deleted flags: %+v", diff)
	}
	if diff.RepoRoot == "" || diff.Head == "" {
		t.Fatalf("expected repo root and head: %+v", diff)
	}

	// 未跟踪的新文件：original 为空、added 为 true。
	if err := os.WriteFile(filepath.Join(ws, "new.txt"), []byte("fresh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	added, err := m.Diff("workspace", "new.txt")
	if err != nil {
		t.Fatalf("Diff new: %v", err)
	}
	if !added.Added || added.Original != "" || added.Current != "fresh\n" {
		t.Fatalf("unexpected added diff: %+v", added)
	}

	// 删除已跟踪文件：current 为空、deleted 为 true。
	if err := os.Remove(filepath.Join(ws, "a.txt")); err != nil {
		t.Fatal(err)
	}
	deleted, err := m.Diff("workspace", "a.txt")
	if err != nil {
		t.Fatalf("Diff deleted: %v", err)
	}
	if !deleted.Deleted || deleted.Current != "" || deleted.Original != "one\ntwo\n" {
		t.Fatalf("unexpected deleted diff: %+v", deleted)
	}
}

func TestManagerDiffOutsideRepo(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MAJORTOM_HOME", home)
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	diff, err := NewManager(ws).Diff("workspace", "a.txt")
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if diff.IsGitRepo {
		t.Fatalf("expected is_git_repo=false, got %+v", diff)
	}
	if diff.Changed {
		t.Fatalf("expected changed=false outside a repo: %+v", diff)
	}
}

func TestManagerDiffRejectsEscape(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MAJORTOM_HOME", home)
	m := NewManager(t.TempDir())
	if _, err := m.Diff("workspace", "../../etc/passwd"); err == nil {
		t.Fatal("expected an error for a path escaping the root")
	}
}
