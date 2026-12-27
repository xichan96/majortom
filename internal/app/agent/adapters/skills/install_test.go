package skills

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func tarGzOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatalf("header %s: %v", name, err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	return buf.Bytes()
}

const skillMD = "---\nname: code-review\ndescription: 评审改动\n---\n\n# 评审\n"

func TestInstallZipWithSingleRootDir(t *testing.T) {
	dir := t.TempDir()
	pkg := zipOf(t, map[string]string{
		"code-review/SKILL.md":            skillMD,
		"code-review/references/style.md": "style",
		"__MACOSX/._SKILL.md":             "junk",
		".DS_Store":                       "junk",
	})
	got, err := Install(pkg, "code-review.zip", dir)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if want := filepath.Join(dir, "code-review"); got != want {
		t.Fatalf("installed dir = %q, want %q", got, want)
	}
	body, err := os.ReadFile(filepath.Join(got, "SKILL.md")) //nolint:gosec // G304: got is the install dir under the test temp dir
	if err != nil || string(body) != skillMD {
		t.Fatalf("SKILL.md = %q, %v", body, err)
	}
	if _, err := os.Stat(filepath.Join(got, "references", "style.md")); err != nil {
		t.Fatalf("references/style.md missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(got, ".DS_Store")); err == nil {
		t.Fatal(".DS_Store should be skipped")
	}
}

func TestInstallTarGzAtArchiveRoot(t *testing.T) {
	dir := t.TempDir()
	pkg := tarGzOf(t, map[string]string{
		"SKILL.md":       skillMD,
		"scripts/run.sh": "echo hi",
	})
	got, err := Install(pkg, "skill.tar.gz", dir)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if filepath.Base(got) != "code-review" {
		t.Fatalf("installed dir = %q, want .../code-review", got)
	}
	if _, err := os.Stat(filepath.Join(got, "scripts", "run.sh")); err != nil {
		t.Fatalf("scripts/run.sh missing: %v", err)
	}
}

func TestInstallNameFallsBackToDirectory(t *testing.T) {
	dir := t.TempDir()
	pkg := zipOf(t, map[string]string{
		"my-skill/SKILL.md": "# no front matter\n",
	})
	got, err := Install(pkg, "whatever.zip", dir)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if filepath.Base(got) != "my-skill" {
		t.Fatalf("installed dir = %q", got)
	}
}

func TestInstallRejectsBadPackages(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name string
		pkg  []byte
		file string
	}{
		{"empty", nil, "a.zip"},
		{"unknown format", []byte("not an archive"), "a.txt"},
		{"no skill md", zipOf(t, map[string]string{"a/README.md": "x"}), "a.zip"},
		{"two skills", zipOf(t, map[string]string{
			"a/SKILL.md": skillMD,
			"b/SKILL.md": skillMD,
		}), "a.zip"},
		{"traversal only", zipOf(t, map[string]string{"../evil/SKILL.md": skillMD}), "a.zip"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Install(tc.pkg, tc.file, dir); !errors.Is(err, ErrBadArchive) {
				t.Fatalf("err = %v, want ErrBadArchive", err)
			}
		})
	}
}

func TestInstallRejectsUnsafeSkillName(t *testing.T) {
	dir := t.TempDir()
	pkg := zipOf(t, map[string]string{
		"SKILL.md": "---\nname: ../escape\n---\nbody\n",
	})
	if _, err := Install(pkg, "a.zip", dir); !errors.Is(err, ErrBadArchive) {
		t.Fatalf("err = %v, want ErrBadArchive", err)
	}
}
