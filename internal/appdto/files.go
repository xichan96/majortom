package appdto

// FileRoot is one browsable directory shown in the file browser.
type FileRoot struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// FileEntry is one row of a directory listing.
type FileEntry struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	IsDir    bool   `json:"is_dir"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified,omitempty"`
}

// FileListing is the GET /api/files/list response.
type FileListing struct {
	Root    string      `json:"root"`
	Path    string      `json:"path"`
	Entries []FileEntry `json:"entries"`
}

// FileContent is the GET /api/files/read response.
type FileContent struct {
	Root      string `json:"root"`
	Path      string `json:"path"`
	Name      string `json:"name"`
	Content   string `json:"content"`
	Size      int64  `json:"size"`
	Truncated bool   `json:"truncated,omitempty"`
}

// ChangedFile is one entry of the GET /api/files/changes response.
type ChangedFile struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	Additions int    `json:"additions,omitempty"`
	Deletions int    `json:"deletions,omitempty"`
	Binary    bool   `json:"binary,omitempty"`
}

// FileChanges is the GET /api/files/changes response: the working-tree changes under one root.
type FileChanges struct {
	IsGitRepo bool          `json:"is_git_repo"`
	RepoRoot  string        `json:"repo_root,omitempty"`
	Head      string        `json:"head,omitempty"`
	Files     []ChangedFile `json:"files"`
}

// FileDiff is the GET /api/files/diff response: one file as it is at HEAD plus its current
// working-tree content (whole file, not a unified patch), so the UI can render a side-by-side
// diff. Mirrors dinotty's `/api/workspace/git-file-diff` contract.
type FileDiff struct {
	Root      string `json:"root"`
	Path      string `json:"path"`
	Name      string `json:"name"`
	IsGitRepo bool   `json:"is_git_repo"`
	RepoRoot  string `json:"repo_root,omitempty"`
	Head      string `json:"head,omitempty"`
	Original  string `json:"original"`
	Current   string `json:"current"`
	Added     bool   `json:"added,omitempty"`
	Deleted   bool   `json:"deleted,omitempty"`
	Changed   bool   `json:"changed"`
	Truncated bool   `json:"truncated,omitempty"`
}

// FileRootsResponse is the GET /api/files/roots response.
type FileRootsResponse struct {
	Roots []FileRoot `json:"roots"`
}
