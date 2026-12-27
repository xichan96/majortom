package files

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/xichan96/majortom/internal/appdto"
)

// maxDiffBytes caps the content handed to the diff engine on either side. A file larger than
// this is compared truncated and flagged, mirroring the read endpoint's cap.
const maxDiffBytes = 512 << 10

// Diff returns the whole-file HEAD-vs-working-tree comparison for one path under the root.
//
// The contract follows dinotty's `/api/workspace/git-file-diff`: the response carries both
// sides' full content (so the UI can render a side-by-side diff) instead of a unified patch.
// A path that is not tracked by git yet yields an empty `original` and `added` = true; a
// deleted file yields an empty `current` and `deleted` = true. Paths outside a git work tree
// report `is_git_repo: false` rather than an error.
func (m *Manager) Diff(rootID, path string) (appdto.FileDiff, error) {
	if m == nil {
		return appdto.FileDiff{}, ErrNotFound
	}
	base, ok := resolveRoot(m.workspace, rootID, path)
	if !ok {
		return appdto.FileDiff{}, ErrNotFound
	}
	rel := path
	if rootID == absRootID {
		rel = filepath.Base(base)
		base = filepath.Dir(base)
	}
	abs, err := resolve(base, rel)
	if err != nil {
		return appdto.FileDiff{}, err
	}
	out := appdto.FileDiff{Root: rootID, Path: relPath(base, abs), Name: filepath.Base(abs)}

	repo, head, inRepo := gitRepoInfo(base)
	out.IsGitRepo = inRepo
	out.RepoRoot = repo
	out.Head = head
	if !inRepo {
		return out, nil
	}

	// HEAD side: an untracked path has no blob at HEAD, which git reports as an error.
	orig, origErr := gitShow(repo, head, relPath(repo, abs))
	switch {
	case origErr != nil:
		out.Added = true
	case len(orig) > maxDiffBytes:
		out.Original = string(orig[:maxDiffBytes])
		out.Truncated = true
	default:
		out.Original = string(orig)
	}

	// Working-tree side: a deleted file has no bytes on disk.
	raw, readErr := os.ReadFile(filepath.Clean(abs))
	switch {
	case readErr != nil:
		if !os.IsNotExist(readErr) {
			return appdto.FileDiff{}, readErr
		}
		out.Deleted = true
	case len(raw) > maxDiffBytes:
		out.Current = string(raw[:maxDiffBytes])
		out.Truncated = true
	default:
		out.Current = string(raw)
	}

	if out.Added || out.Deleted || out.Original != out.Current {
		out.Changed = true
	}
	return out, nil
}

// gitRepoInfo reports the work-tree root and HEAD commit for dir. inRepo is false when dir is
// not inside a git work tree (or when git is unavailable), so callers degrade instead of
// failing.
func gitRepoInfo(dir string) (repo, head string, inRepo bool) {
	if _, err := exec.LookPath("git"); err != nil {
		return "", "", false
	}
	top, err := gitOutput(dir, "rev-parse", "--show-toplevel")
	if err != nil || top == "" {
		return "", "", false
	}
	repo = top
	// A repository without any commit has no HEAD to diff against; keep the repo but leave
	// head empty so gitShow falls back to the empty tree.
	if h, herr := gitOutput(dir, "rev-parse", "HEAD"); herr == nil {
		head = h
	}
	return repo, head, true
}

// gitShow returns the content of rel as it is at head. An empty head (repository with no
// commits) yields the empty tree, so every file reads as added.
func gitShow(repo, head, rel string) ([]byte, error) {
	rev := head
	if rev == "" {
		rev = emptyTree
	}
	return gitBytes(repo, "show", rev+":"+filepath.ToSlash(rel))
}

// emptyTree is git's well-known hash of the empty tree, usable as a tree-ish in `git show`.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

func gitOutput(dir string, args ...string) (string, error) {
	out, err := gitBytes(dir, args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func gitBytes(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	// Keep the environment minimal: no pager, no prompts, no user config side effects.
	cmd.Env = append(os.Environ(), "GIT_PAGER=cat", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return stdout.Bytes(), nil
}
