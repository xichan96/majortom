package files

import (
	"os"
	"path/filepath"
	"testing"
)

func TestManagerRootsIncludesHomeAndWorkspace(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MAJORTOM_HOME", home)
	ws := t.TempDir()

	m := NewManager(ws)
	roots := m.Roots()
	if len(roots) != 2 || roots[0].ID != "home" || roots[1].ID != "workspace" {
		t.Fatalf("unexpected roots: %+v", roots)
	}
	if roots[1].Path != ws {
		t.Fatalf("workspace root = %q, want %q", roots[1].Path, ws)
	}
}

func TestManagerListAndRead(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MAJORTOM_HOME", home)
	if err := os.WriteFile(filepath.Join(home, "AGENTS.md"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewManager(t.TempDir())
	listing, err := m.List("home", "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(listing.Entries) != 1 || listing.Entries[0].Name != "AGENTS.md" {
		t.Fatalf("unexpected entries: %+v", listing.Entries)
	}

	content, err := m.Read("home", "AGENTS.md")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if content.Content != "hello" || content.Name != "AGENTS.md" {
		t.Fatalf("unexpected content: %+v", content)
	}

	if _, err := m.Read("home", "../../../etc/passwd"); err != ErrOutsideRoot {
		t.Fatalf("escape err = %v, want ErrOutsideRoot", err)
	}
	if _, err := m.List("nope", ""); err != ErrNotFound {
		t.Fatalf("unknown root err = %v, want ErrNotFound", err)
	}
}

func TestManagerAbsRoot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MAJORTOM_HOME", home)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("# skill"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewManager(t.TempDir())
	listing, err := m.List("abs", dir)
	if err != nil {
		t.Fatalf("abs List: %v", err)
	}
	if len(listing.Entries) != 1 || listing.Entries[0].Name != "SKILL.md" {
		t.Fatalf("unexpected abs entries: %+v", listing.Entries)
	}

	content, err := m.Read("abs", filepath.Join(dir, "SKILL.md"))
	if err != nil {
		t.Fatalf("abs Read: %v", err)
	}
	if content.Name != "SKILL.md" || content.Content != "# skill" {
		t.Fatalf("unexpected abs content: %+v", content)
	}

	if _, err := m.List("abs", "relative/dir"); err != ErrNotFound {
		t.Fatalf("relative abs root err = %v, want ErrNotFound", err)
	}
}
