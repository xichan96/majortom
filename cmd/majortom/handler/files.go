package handler

import (
	"errors"
	"net/http"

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
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 path 参数"})
		return
	}
	content, err := h.fileManager().Read(root, path)
	if err != nil {
		c.JSON(fileStatus(err), gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, content)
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
