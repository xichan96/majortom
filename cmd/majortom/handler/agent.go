package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/xichan96/majortom/internal/app/agent"
)

// ListSessionsAPI lists recent sessions.
func (h *Handler) ListSessionsAPI(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"sessions": agent.ListSessions(h.rt.Store, 50)})
}

// CreateSessionAPI creates an empty session.
func (h *Handler) CreateSessionAPI(c *gin.Context) {
	h.runMu.Lock()
	id, err := agent.NewEmptySession(h.rt.Store)
	h.runMu.Unlock()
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
