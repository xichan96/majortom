package handler

import (
	"errors"
	"mime"
	"net/http"
	"path/filepath"

	"github.com/gin-gonic/gin"

	"github.com/xichan96/majortom/internal/app/files"
)

// fileManager returns the file-browsing capability bound to the runtime's current workspace,
// so a /cd switch is reflected without restarting the service.
func (h *Handler) fileManager() *files.Manager {
	return files.NewManager(h.rt.WorkspaceDir())
}

// FileRootsAPI serves GET /api/files/roots: the browsable roots (majortom home + workspace).
func (h *Handler) FileRootsAPI(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"roots": h.fileManager().Roots()})
}

// ListFilesAPI serves GET /api/files/list?root=&dir=: one directory listing.
func (h *Handler) ListFilesAPI(c *gin.Context) {
	root := c.DefaultQuery("root", "home")
	dir := c.Query("dir")
	listing, err := h.fileManager().List(root, dir)
	if err != nil {
		c.JSON(fileStatus(err), gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, listing)
}

// ReadFileAPI serves GET /api/files/read?root=&path=: one file's content.
func (h *Handler) ReadFileAPI(c *gin.Context) {
	root := c.DefaultQuery("root", "home")
	path := c.Query("path")
	if path == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "missing path parameter"})
		return
	}
	content, err := h.fileManager().Read(root, path)
	if err != nil {
		c.JSON(fileStatus(err), gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, content)
}

// RawFileAPI serves GET /api/files/raw?root=&path=: the raw bytes of one file, for previews
// that cannot go through the JSON read endpoint (images and other binary content).
func (h *Handler) RawFileAPI(c *gin.Context) {
	root := c.DefaultQuery("root", "home")
	path := c.Query("path")
	if path == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "missing path parameter"})
		return
	}
	raw, name, err := h.fileManager().Raw(root, path)
	if err != nil {
		c.JSON(fileStatus(err), gin.H{"error": err.Error()})
		return
	}
	c.Header("Content-Type", mime.TypeByExtension(filepath.Ext(name)))
	if c.Writer.Header().Get("Content-Type") == "" {
		c.Header("Content-Type", "application/octet-stream")
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, c.Writer.Header().Get("Content-Type"), raw)
}

// FileChangesAPI serves GET /api/files/changes?root=: the files under one root that differ
// from HEAD, for the file tree's "changed" tab.
func (h *Handler) FileChangesAPI(c *gin.Context) {
	root := c.DefaultQuery("root", "home")
	changes, err := h.fileManager().Changes(root)
	if err != nil {
		c.JSON(fileStatus(err), gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, changes)
}

// DiffFileAPI serves GET /api/files/diff?root=&path=: the whole-file HEAD-vs-working-tree
// comparison for one path (both sides' content, not a unified patch).
func (h *Handler) DiffFileAPI(c *gin.Context) {
	root := c.DefaultQuery("root", "home")
	path := c.Query("path")
	if path == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "missing path parameter"})
		return
	}
	diff, err := h.fileManager().Diff(root, path)
	if err != nil {
		c.JSON(fileStatus(err), gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, diff)
}

// fileStatus maps the file adapter's sentinel errors onto HTTP status codes.
func fileStatus(err error) int {
	switch {
	case errors.Is(err, files.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, files.ErrOutsideRoot):
		return http.StatusForbidden
	default:
		return http.StatusBadRequest
	}
}
