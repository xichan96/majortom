package files

import (
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/xichan96/majortom/internal/appdto"
)

// Changes lists the files under the root that differ from HEAD, so the file tree can offer a
// "changed files" tab like dinotty's git-changes endpoint. A root outside a git work tree
// reports `is_git_repo: false` with an empty list rather than an error.
func (m *Manager) Changes(rootID string) (appdto.FileChanges, error) {
	if m == nil {
		return appdto.FileChanges{}, ErrNotFound
	}
	base, ok := resolveRoot(m.workspace, rootID, "")
	if !ok {
		return appdto.FileChanges{}, ErrNotFound
	}
	repo, head, inRepo := gitRepoInfo(base)
	out := appdto.FileChanges{IsGitRepo: inRepo, RepoRoot: repo, Head: head, Files: []appdto.ChangedFile{}}
	if !inRepo {
		return out, nil
	}

	// `--porcelain` gives "XY path" per entry. Paths are relative to the repo root, so they
	// are re-based onto the requested root before being handed to the UI. `-z` keeps paths
	// unquoted (a plain `git status` run outside a repo would also report nothing).
	raw, err := gitBytes(repo, "status", "--porcelain", "--untracked-files=all", "-z")
	if err != nil {
		return out, nil
	}
	if len(raw) == 0 {
		return out, nil
	}
	rootAbs, rerr := filepath.Abs(base)
	if rerr != nil {
		rootAbs = base
	}
	// macOS resolves /var → /private/var: compare real paths on both sides, or a perfectly
	// valid temp dir looks like it is outside its own root.
	if real, e := filepath.EvalSymlinks(rootAbs); e == nil {
		rootAbs = real
	}
	// -z separates entries with NUL and, for renames, emits "XY new\0old\0": the old path is
	// a bare path with no status prefix, so skip entries that do not start with a status.
	fields := strings.Split(string(raw), "\x00")
	for i := 0; i < len(fields); i++ {
		entry := fields[i]
		if len(entry) < 4 {
			continue
		}
		status := strings.TrimSpace(entry[:2])
		if status == "" {
			continue
		}
		path := strings.TrimSpace(entry[3:])
		if status[0] == 'R' || status[0] == 'C' {
			i++ // the old path follows as its own NUL-separated field
		}
		abs := filepath.Join(repo, filepath.FromSlash(path))
		rel, rerr := filepath.Rel(rootAbs, abs)
		if rerr != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		out.Files = append(out.Files, appdto.ChangedFile{
			Path:   filepath.ToSlash(rel),
			Name:   filepath.Base(abs),
			Status: statusOf(status),
		})
	}
	sort.Slice(out.Files, func(i, j int) bool { return out.Files[i].Path < out.Files[j].Path })
	return out, nil
}

// statusOf maps a porcelain XY code onto the single-letter status the UI shows.
func statusOf(xy string) string {
	switch {
	case xy == "??":
		return "A"
	case strings.Contains(xy, "D"):
		return "D"
	case strings.Contains(xy, "A"):
		return "A"
	case strings.Contains(xy, "R"):
		return "R"
	default:
		return "M"
	}
}

// ensure git is referenced when only Changes is compiled in isolation.
var _ = exec.LookPath
