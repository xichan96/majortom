package handler

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/xichan96/majortom/internal/app/agent"
)

// SessionTracesAPI serves GET /api/sessions/:id/traces: the persisted trace of
// one session, newest turns first (docs/internals/inspector.md §4.2).
//
// The session must exist: deleting a session does not clean its trace file, so
// a query for a deleted or unknown session is a 404 rather than stale data.
// Capture being switched off does not hide history — the response reports
// capture_enabled=false together with whatever traces the file still holds.
func (h *Handler) SessionTracesAPI(c *gin.Context) {
	id := c.Param("id")
	if _, err := agent.LoadSession(h.rt.Store, id); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	limit := 0
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "limit must be a positive integer"})
			return
		}
		limit = n
	}
	trace := h.rt.LoadSessionTraces(id, limit)
	// ongoing is a runtime hint only: the file cannot know whether a turn is
	// still running, so it comes from the active runtime when there is one.
	if active := h.activeTurnID(id); active != "" {
		for i := range trace.Turns {
			if trace.Turns[i].TurnID == active {
				trace.Turns[i].Ongoing = true
			}
		}
	}
	c.JSON(http.StatusOK, trace)
}

// activeTurnID returns the turn running in the session's live runtime, or "".
func (h *Handler) activeTurnID(sessionID string) string {
	h.mu.Lock()
	slot := h.sessions[sessionID]
	h.mu.Unlock()
	if slot == nil || slot.rt == nil {
		return ""
	}
	return slot.rt.CurrentTurnID()
}
