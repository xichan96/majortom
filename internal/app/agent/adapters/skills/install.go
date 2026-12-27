// Package skills 负责把上传的技能包（zip / tar.gz）解压安装到技能目录。
//
// 安装规则：压缩包里必须恰好有一个 SKILL.md（可以在根目录，也可以在唯一的一层子目录里），
// 该目录整体被复制到 <skills-dir>/<skill-name>/，其余文件（references/、scripts/…）原样保留。
package skills

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// MaxArchiveBytes is the upload size ceiling for one skill package.
const MaxArchiveBytes = 20 << 20

// ErrBadArchive marks an upload that is not a usable skill package.
var ErrBadArchive = errors.New("invalid skill archive")

type entry struct {
	name string
	body []byte
}

// Install extracts an uploaded skill package into skillsDir and returns the installed
// directory. It never writes outside skillsDir.
func Install(archive []byte, filename, skillsDir string) (string, error) {
	if len(archive) == 0 {
		return "", fmt.Errorf("%w: uploaded content is empty", ErrBadArchive)
	}
	if len(archive) > MaxArchiveBytes {
		return "", fmt.Errorf("%w: archive exceeds %d MB", ErrBadArchive, MaxArchiveBytes>>20)
	}
	entries, err := readArchive(archive, filename)
	if err != nil {
		return "", err
	}
	root, files, err := locateSkill(entries)
	if err != nil {
		return "", err
	}
	name, err := skillName(files, root)
	if err != nil {
		return "", err
	}
	target := filepath.Join(skillsDir, name)
	if err := os.MkdirAll(target, 0o750); err != nil {
		return "", fmt.Errorf("failed to create skill directory: %w", err)
	}
	for _, f := range files {
		rel := strings.TrimPrefix(strings.TrimPrefix(f.name, root), "/")
		if rel == "" {
			continue
		}
		dest := filepath.Join(target, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
			return "", fmt.Errorf("failed to create directory: %w", err)
		}
		if err := os.WriteFile(dest, f.body, 0o600); err != nil {
			return "", fmt.Errorf("failed to write %s: %w", rel, err)
		}
	}
	return target, nil
}

func readArchive(data []byte, filename string) ([]entry, error) {
	lower := strings.ToLower(filename)
	switch {
	case strings.HasSuffix(lower, ".zip"):
		return readZip(data)
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return readTarGz(data)
	}
	// 文件名没有扩展名时按内容嗅探。
	if len(data) > 4 && data[0] == 'P' && data[1] == 'K' {
		return readZip(data)
	}
	if len(data) > 2 && data[0] == 0x1f && data[1] == 0x8b {
		return readTarGz(data)
	}
	return nil, fmt.Errorf("%w: only .zip / .tar.gz are supported", ErrBadArchive)
}

func readZip(data []byte) ([]entry, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("%w: cannot parse zip: %v", ErrBadArchive, err)
	}
	var out []entry
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name, ok := cleanEntryName(f.Name)
		if !ok {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("%w: failed to read %s: %v", ErrBadArchive, f.Name, err)
		}
		body, err := io.ReadAll(io.LimitReader(rc, MaxArchiveBytes))
		_ = rc.Close()
		if err != nil {
			return nil, fmt.Errorf("%w: failed to read %s: %v", ErrBadArchive, f.Name, err)
		}
		out = append(out, entry{name: name, body: body})
	}
	return out, nil
}

func readTarGz(data []byte) ([]entry, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: cannot parse tar.gz: %v", ErrBadArchive, err)
	}
	entries, err := readTarEntries(gz)
	if cerr := gz.Close(); cerr != nil && err == nil {
		return nil, fmt.Errorf("%w: cannot close tar.gz: %v", ErrBadArchive, cerr)
	}
	if err != nil {
		return nil, err
	}
	return entries, nil
}

// readTarEntries drains the tar stream behind gz until EOF or the first malformed header.
func readTarEntries(gz io.Reader) ([]entry, error) {
	tr := tar.NewReader(gz)
	var out []entry
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: cannot parse tar.gz: %v", ErrBadArchive, err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		name, ok := cleanEntryName(h.Name)
		if !ok {
			continue
		}
		body, err := io.ReadAll(io.LimitReader(tr, MaxArchiveBytes))
		if err != nil {
			return nil, fmt.Errorf("%w: failed to read %s: %v", ErrBadArchive, h.Name, err)
		}
		out = append(out, entry{name: name, body: body})
	}
	return out, nil
}

// cleanEntryName normalises an archive path and rejects anything that could escape the target
// directory (absolute paths, "..", macOS resource forks).
func cleanEntryName(raw string) (string, bool) {
	name := strings.ReplaceAll(raw, "\\", "/")
	name = strings.TrimPrefix(name, "./")
	if name == "" || strings.HasPrefix(name, "/") {
		return "", false
	}
	if strings.HasPrefix(name, "__MACOSX/") || path.Base(name) == ".DS_Store" {
		return "", false
	}
	clean := path.Clean(name)
	if clean == "." || strings.HasPrefix(clean, "../") || clean == ".." {
		return "", false
	}
	return clean, true
}

// locateSkill finds the single directory holding SKILL.md and returns its prefix ("" for the
// archive root) plus the files under it.
func locateSkill(entries []entry) (string, []entry, error) {
	var roots []string
	for _, e := range entries {
		if path.Base(e.name) != "SKILL.md" {
			continue
		}
		dir := path.Dir(e.name)
		if dir == "." {
			dir = ""
		}
		roots = append(roots, dir)
	}
	switch len(roots) {
	case 0:
		return "", nil, fmt.Errorf("%w: archive contains no SKILL.md", ErrBadArchive)
	case 1:
	default:
		return "", nil, fmt.Errorf("%w: archive must contain exactly one skill (found %d SKILL.md)", ErrBadArchive, len(roots))
	}
	root := roots[0]
	var files []entry
	for _, e := range entries {
		if root == "" {
			files = append(files, e)
			continue
		}
		prefix := root + "/"
		if strings.HasPrefix(e.name, prefix) {
			files = append(files, e)
		}
	}
	return root, files, nil
}

// skillName prefers the name declared in SKILL.md front matter and falls back to the directory
// the package was extracted from.
func skillName(files []entry, root string) (string, error) {
	declared := ""
	for _, f := range files {
		if path.Base(f.name) == "SKILL.md" {
			declared = frontMatterName(string(f.body))
			break
		}
	}
	candidates := []string{declared}
	if root != "" {
		candidates = append(candidates, path.Base(root))
	}
	for _, c := range candidates {
		if n, ok := sanitizeName(c); ok {
			return n, nil
		}
	}
	return "", fmt.Errorf("%w: cannot determine skill name (SKILL.md has no name and the archive has no subdirectory name)", ErrBadArchive)
}

func frontMatterName(body string) string {
	text := strings.ReplaceAll(body, "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return ""
	}
	rest := text[len("---\n"):]
	idx := strings.Index(rest, "\n---")
	if idx < 0 {
		return ""
	}
	for _, line := range strings.Split(rest[:idx], "\n") {
		kv := strings.SplitN(line, ":", 2)
		if len(kv) != 2 {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(kv[0]), "name") {
			return strings.Trim(strings.TrimSpace(kv[1]), `"'`)
		}
	}
	return ""
}

// sanitizeName keeps a skill directory name to [a-z0-9._-] so it can never traverse.
func sanitizeName(raw string) (string, bool) {
	n := strings.ToLower(strings.TrimSpace(raw))
	n = strings.Trim(n, "/")
	if n == "" || n == "." || n == ".." {
		return "", false
	}
	for _, r := range n {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
		default:
			return "", false
		}
	}
	return n, true
}
