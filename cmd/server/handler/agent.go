package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/app/agent/adapters/store"
)

// ListSessionsAPI lists recent sessions.
func (h *Handler) ListSessionsAPI(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"sessions": agent.ListSessions(h.rt.Store, 50)})
}

// CreateSessionAPI creates an empty session.
func (h *Handler) CreateSessionAPI(c *gin.Context) {
	id, err := agent.NewEmptySession(h.rt.Store)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id})
}

// GetSessionAPI returns the persisted session data (message history and goal state).
func (h *Handler) GetSessionAPI(c *gin.Context) {
	data, err := agent.LoadSession(h.rt.Store, c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, data)
}

// DeleteSessionAPI deletes a persisted session (history and Markdown log) and drops its live runtime.
func (h *Handler) DeleteSessionAPI(c *gin.Context) {
	id := c.Param("id")
	if err := agent.DeleteSession(h.rt.Store, id); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, store.ErrSessionNotFound) {
			status = http.StatusNotFound
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	h.dropSession(id)
	c.JSON(http.StatusOK, gin.H{"deleted": id})
}

// RenameSessionAPI serves PATCH /api/sessions/:id: set (or clear, with an empty title) the
// user-visible session title. History and list ordering are untouched.
func (h *Handler) RenameSessionAPI(c *gin.Context) {
	var req struct {
		Title string `json:"title"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "request body is not valid JSON: " + err.Error()})
		return
	}
	id := c.Param("id")
	title, err := agent.RenameSession(h.rt.Store, id, req.Title)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, store.ErrSessionNotFound) {
			status = http.StatusNotFound
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id, "title": title})
}

// RefreshSessionTitleAPI serves POST /api/sessions/:id/title/refresh: regenerate the session
// title from its first user message. A user-pinned title is left alone unless ?force=1.
func (h *Handler) RefreshSessionTitleAPI(c *gin.Context) {
	id := c.Param("id")
	force := c.Query("force") == "1" || c.Query("force") == "true"
	title, err := h.rt.RefreshSessionTitle(c.Request.Context(), id, force)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, store.ErrSessionNotFound) {
			status = http.StatusNotFound
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id, "title": title})
}
