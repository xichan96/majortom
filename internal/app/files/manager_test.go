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
	// abs 条目的 path 必须是绝对路径：前端会把它原样当作下一次 dir/path 传回来。
	if want := filepath.Join(dir, "SKILL.md"); listing.Entries[0].Path != want {
		t.Fatalf("abs entry path = %q, want %q", listing.Entries[0].Path, want)
	}

	content, err := m.Read("abs", filepath.Join(dir, "SKILL.md"))
	if err != nil {
		t.Fatalf("abs Read: %v", err)
	}
	if content.Name != "SKILL.md" || content.Content != "# skill" {
		t.Fatalf("unexpected abs content: %+v", content)
	}

	// 传文件路径（技能详情页只持有 SKILL.md）时回退到父目录，而不是报「不是目录」。
	fileListing, err := m.List("abs", filepath.Join(dir, "SKILL.md"))
	if err != nil {
		t.Fatalf("abs List(file): %v", err)
	}
	if len(fileListing.Entries) != 1 || fileListing.Entries[0].Name != "SKILL.md" {
		t.Fatalf("unexpected abs file entries: %+v", fileListing.Entries)
	}

	// 子目录：前端展开时把条目的 path 传回来，必须能列进去。
	sub := filepath.Join(dir, "docs")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "a.md"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	subListing, err := m.List("abs", sub)
	if err != nil {
		t.Fatalf("abs List(sub): %v", err)
	}
	if len(subListing.Entries) != 1 || subListing.Entries[0].Name != "a.md" {
		t.Fatalf("unexpected abs sub entries: %+v", subListing.Entries)
	}
	if want := filepath.Join(sub, "a.md"); subListing.Entries[0].Path != want {
		t.Fatalf("abs sub entry path = %q, want %q", subListing.Entries[0].Path, want)
	}

	if _, err := m.List("abs", "relative/dir"); err != ErrNotFound {
		t.Fatalf("relative abs root err = %v, want ErrNotFound", err)
	}
}
