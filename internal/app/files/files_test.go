package files

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestListSortsDirsFirstThenByName(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "config.toml"), []byte("provider = \"openai\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("# rules\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	entries, err := List(root, "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("got %d entries, want 3", len(entries))
	}
	if !entries[0].IsDir || entries[0].Name != "skills" {
		t.Fatalf("first entry = %+v, want directory skills", entries[0])
	}
	if entries[1].Name != "AGENTS.md" || entries[2].Name != "config.toml" {
		t.Fatalf("files not sorted by name: %q, %q", entries[1].Name, entries[2].Name)
	}
	if entries[0].Path != "skills" {
		t.Fatalf("path = %q, want skills", entries[0].Path)
	}
}

func TestListRejectsEscape(t *testing.T) {
	root := t.TempDir()
	if _, err := List(root, "../.."); !errors.Is(err, ErrOutsideRoot) {
		t.Fatalf("List(../..) error = %v, want ErrOutsideRoot", err)
	}
	if _, err := List(root, "a/../../b"); !errors.Is(err, ErrOutsideRoot) {
		t.Fatalf("List(a/../../b) error = %v, want ErrOutsideRoot", err)
	}
}

func TestReadReturnsContentAndFlagsTruncation(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "note.md"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Read(root, "note.md")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if got.Content != "hello" || got.Name != "note.md" || got.Truncated {
		t.Fatalf("unexpected file: %+v", got)
	}

	big := strings.Repeat("x", maxFileBytes+16)
	if err := os.WriteFile(filepath.Join(root, "big.log"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = Read(root, "big.log")
	if err != nil {
		t.Fatalf("Read big: %v", err)
	}
	if !got.Truncated {
		t.Fatal("expected Truncated for oversized file")
	}
	if len(got.Content) != maxFileBytes {
		t.Fatalf("content length = %d, want %d", len(got.Content), maxFileBytes)
	}
}

func TestReadRejectsDirectoryAndMissing(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(root, "skills"); err == nil {
		t.Fatal("expected error reading a directory")
	}
	if _, err := Read(root, "nope.md"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("error = %v, want ErrNotFound", err)
	}
}

func TestResolveFollowsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("s"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "escape.txt")
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), link); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if _, err := Read(root, "escape.txt"); !errors.Is(err, ErrOutsideRoot) {
		t.Fatalf("error = %v, want ErrOutsideRoot", err)
	}
}

func TestRootsIncludeHomeAndWorkspace(t *testing.T) {
	t.Setenv("MAJORTOM_HOME", t.TempDir())
	ws := t.TempDir()
	roots := Roots(ws)
	if len(roots) != 2 {
		t.Fatalf("got %d roots, want 2", len(roots))
	}
	if roots[0].ID != "home" || roots[1].ID != "workspace" {
		t.Fatalf("unexpected roots: %+v", roots)
	}
	if _, ok := RootByID(ws, "workspace"); !ok {
		t.Fatal("RootByID(workspace) not found")
	}
	if _, ok := RootByID(ws, "nope"); ok {
		t.Fatal("RootByID(nope) should not resolve")
	}
}

func TestRootsSkipWorkspaceEqualToHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MAJORTOM_HOME", home)
	roots := Roots(home)
	if len(roots) != 1 {
		t.Fatalf("got %d roots, want 1 when workspace == home", len(roots))
	}
}
