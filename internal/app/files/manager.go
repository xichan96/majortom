package files

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/xichan96/majortom/internal/appdto"
)

// absRootID is the pseudo root id used to browse an absolute directory that is not one of
// the configured roots (e.g. a skill living in ~/.claude/skills). The directory itself is
// passed as the `dir` / `path` argument and becomes the sandbox for that request.
const absRootID = "abs"

// Manager serves the read-only file browsing API for one workspace. It sits on top of the
// package-level helpers (Roots / List / Read) and adds the abs pseudo root plus the DTO
// conversion the HTTP layer returns.
type Manager struct {
	workspace string
}

// NewManager returns a file manager bound to the given workspace directory. An empty
// workspace still exposes the majortom home root.
func NewManager(workspace string) *Manager {
	return &Manager{workspace: strings.TrimSpace(workspace)}
}

// resolveRoot returns the directory to browse for a request. For the abs pseudo root the
// requested path itself is the root, so a caller can only ever see that subtree.
func resolveRoot(workspace, rootID, dirOrPath string) (string, bool) {
	if rootID == absRootID {
		abs := strings.TrimSpace(dirOrPath)
		if abs == "" || !filepath.IsAbs(abs) {
			return "", false
		}
		return filepath.Clean(abs), true
	}
	root, ok := RootByID(workspace, rootID)
	if !ok {
		return "", false
	}
	return root.Path, true
}

// Roots returns the directories the file browser may show: the majortom home plus the
// active workspace. The list is derived from the same roots the settings modal uses, so a
// /cd switch is reflected without restarting the service.
func (m *Manager) Roots() []appdto.FileRoot {
	if m == nil {
		return nil
	}
	roots := Roots(m.workspace)
	out := make([]appdto.FileRoot, 0, len(roots))
	for _, r := range roots {
		out = append(out, appdto.FileRoot{ID: r.ID, Name: r.Name, Path: r.Path})
	}
	return out
}

// List lists one directory under the given root. dir is relative to the root; an empty
// dir lists the root itself. With rootID == "abs", dir is an absolute directory and the
// listing is rooted at it. A file path is tolerated: the listing falls back to the file's
// parent directory, so a caller that only knows the file (e.g. a skill's SKILL.md) still
// gets a browsable listing instead of a 400.
func (m *Manager) List(rootID, dir string) (appdto.FileListing, error) {
	if m == nil {
		return appdto.FileListing{}, ErrNotFound
	}
	base, ok := resolveRoot(m.workspace, rootID, dir)
	if !ok {
		return appdto.FileListing{}, ErrNotFound
	}
	if rootID == absRootID {
		if st, statErr := os.Stat(base); statErr == nil && !st.IsDir() {
			base = filepath.Dir(base)
		}
	}
	rel := dir
	if rootID == absRootID {
		rel = ""
	}
	entries, err := List(base, rel)
	if err != nil {
		return appdto.FileListing{}, err
	}
	out := appdto.FileListing{
		Root:    rootID,
		Path:    rel,
		Entries: make([]appdto.FileEntry, 0, len(entries)),
	}
	for _, e := range entries {
		out.Entries = append(out.Entries, appdto.FileEntry{
			Name:     e.Name,
			Path:     entryPath(rootID, base, e),
			IsDir:    e.IsDir,
			Size:     e.Size,
			Modified: e.Modified,
		})
	}
	return out, nil
}

// entryPath returns the path the caller should use to reach one listing entry. For the
// configured roots that is the root-relative path the UI already speaks. For the abs pseudo
// root the entry path must be absolute: the browser passes it straight back as the next
// `dir` / `path`, and resolveRoot only accepts absolute paths there — a bare name would be
// rejected and every subdirectory or file click would fail.
func entryPath(rootID, base string, e Entry) string {
	if rootID != absRootID {
		return e.Path
	}
	return filepath.Join(base, e.Name)
}

// Read returns the content of one file under the given root. With rootID == "abs",
// path is an absolute file path.
func (m *Manager) Read(rootID, path string) (appdto.FileContent, error) {
	if m == nil {
		return appdto.FileContent{}, ErrNotFound
	}
	base, ok := resolveRoot(m.workspace, rootID, path)
	if !ok {
		return appdto.FileContent{}, ErrNotFound
	}
	rel := path
	if rootID == absRootID {
		rel = filepath.Base(base)
		base = filepath.Dir(base)
	}
	f, err := Read(base, rel)
	if err != nil {
		return appdto.FileContent{}, err
	}
	return appdto.FileContent{
		Root:      rootID,
		Path:      f.Path,
		Name:      f.Name,
		Content:   f.Content,
		Size:      f.Size,
		Truncated: f.Truncated,
	}, nil
}

// Raw returns the raw bytes of one file plus its base name, for previews that cannot go
// through the JSON `read` endpoint (images, PDFs, anything binary). The same root sandbox
// rules apply: a path escaping the root is rejected.
func (m *Manager) Raw(rootID, path string) ([]byte, string, error) {
	if m == nil {
		return nil, "", ErrNotFound
	}
	base, ok := resolveRoot(m.workspace, rootID, path)
	if !ok {
		return nil, "", ErrNotFound
	}
	rel := path
	if rootID == absRootID {
		rel = filepath.Base(base)
		base = filepath.Dir(base)
	}
	abs, err := resolve(base, rel)
	if err != nil {
		return nil, "", err
	}
	st, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, "", ErrNotFound
		}
		return nil, "", err
	}
	if st.IsDir() {
		return nil, "", ErrNotFound
	}
	raw, err := os.ReadFile(filepath.Clean(abs))
	if err != nil {
		return nil, "", err
	}
	return raw, filepath.Base(abs), nil
}
