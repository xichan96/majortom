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

// FileRootsResponse is the GET /api/files/roots response.
type FileRootsResponse struct {
	Roots []FileRoot `json:"roots"`
}
