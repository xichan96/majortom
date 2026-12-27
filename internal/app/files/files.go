// Package files exposes a read-only view of the majortom home and workspace directories:
// the same tree the settings modal browses (skills / roles / rules / sessions …).
//
// It is a host capability package living beside internal/app/agent (L4): it knows about the
// config home layout but must not import the runtime host (internal/app/agent/core).
package files

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/xichan96/majortom/internal/config"
)

// maxFileBytes caps a single file read; larger files are reported as truncated so the
// browser never has to download a multi-megabyte log through the settings modal.
const maxFileBytes = 512 << 10

// Entry is one row of a directory listing.
type Entry struct {
	Name     string `json:"name"`
	Path     string `json:"path"` // relative to the root, forward slashes
	IsDir    bool   `json:"is_dir"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified,omitempty"` // unix seconds
}

// File is the content of one file.
type File struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	Content   string `json:"content"`
	Size      int64  `json:"size"`
	Truncated bool   `json:"truncated,omitempty"`
}

// Root is a browsable directory exposed to the UI.
type Root struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// ErrOutsideRoot is returned when a requested path escapes the configured root.
var ErrOutsideRoot = errors.New("path is outside the browsable roots")

// ErrNotFound is returned when the requested path does not exist.
var ErrNotFound = errors.New("path does not exist")

// Roots returns the browsable roots: the majortom home plus the active workspace.
// The workspace is included only when it exists and differs from the home.
func Roots(workspace string) []Root {
	home := config.MajortomHome()
	roots := []Root{{ID: "home", Name: "majortom home", Path: home}}
	if ws := strings.TrimSpace(workspace); ws != "" {
		if abs, err := filepath.Abs(ws); err == nil {
			ws = abs
		}
		if ws != home {
			roots = append(roots, Root{ID: "workspace", Name: "workspace", Path: ws})
		}
	}
	return roots
}

// RootByID resolves a root id to its absolute directory.
func RootByID(workspace, id string) (Root, bool) {
	for _, r := range Roots(workspace) {
		if r.ID == id {
			return r, true
		}
	}
	return Root{}, false
}

// List returns the entries of dir (relative to the root; empty = root itself), sorted with
// directories first and then by name.
func List(root, dir string) ([]Entry, error) {
	abs, err := resolve(root, dir)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", dir)
	}
	items, err := os.ReadDir(abs)
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(items))
	for _, item := range items {
		info, err := item.Info()
		if err != nil {
			continue
		}
		entries = append(entries, Entry{
			Name:     item.Name(),
			Path:     relPath(root, filepath.Join(abs, item.Name())),
			IsDir:    item.IsDir(),
			Size:     info.Size(),
			Modified: info.ModTime().Unix(),
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	return entries, nil
}

// Read returns the content of a file under the root. Files larger than maxFileBytes are
// truncated and flagged.
func Read(root, path string) (File, error) {
	abs, err := resolve(root, path)
	if err != nil {
		return File{}, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return File{}, ErrNotFound
		}
		return File{}, err
	}
	if st.IsDir() {
		return File{}, fmt.Errorf("%s is a directory", path)
	}
	raw, err := os.ReadFile(filepath.Clean(abs))
	if err != nil {
		return File{}, err
	}
	out := File{
		Path:    relPath(root, abs),
		Name:    filepath.Base(abs),
		Size:    st.Size(),
		Content: string(raw),
	}
	if len(raw) > maxFileBytes {
		out.Content = string(raw[:maxFileBytes])
		out.Truncated = true
	}
	return out, nil
}

// resolve joins a root-relative path onto the root and rejects anything that escapes it
// (including symlinks pointing outside the root).
func resolve(root, path string) (string, error) {
	base, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	// macOS resolves /var → /private/var, so compare real paths on both sides; otherwise a
	// perfectly valid temp dir looks like it escapes its own root.
	if real, rerr := filepath.EvalSymlinks(base); rerr == nil {
		base = real
	}
	clean := filepath.Clean(strings.TrimSpace(path))
	target := base
	if clean != "" && clean != "." {
		target = filepath.Join(base, clean)
	}
	if !within(base, target) {
		return "", ErrOutsideRoot
	}
	// Symlinks may point outside the root: check the real path too when it exists.
	if real, rerr := filepath.EvalSymlinks(target); rerr == nil && !within(base, real) {
		return "", ErrOutsideRoot
	}
	return target, nil
}

func within(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// relPath turns an absolute path under root into the forward-slash relative form the UI uses.
func relPath(root, abs string) string {
	base, err := filepath.Abs(root)
	if err != nil {
		return filepath.ToSlash(abs)
	}
	if real, rerr := filepath.EvalSymlinks(base); rerr == nil {
		base = real
	}
	if real, rerr := filepath.EvalSymlinks(abs); rerr == nil {
		abs = real
	}
	rel, err := filepath.Rel(base, abs)
	if err != nil {
		return filepath.ToSlash(abs)
	}
	return filepath.ToSlash(rel)
}

// Walk is a small helper used by tests and callers that need every file under a root.
func Walk(root string, fn func(path string, entry fs.FileInfo) error) error {
	base, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	return filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		return fn(relPath(base, path), info)
	})
}
