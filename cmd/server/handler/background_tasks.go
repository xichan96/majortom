package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/xichan96/majortom/internal/app/agent"
)

// ListBackgroundTasksAPI serves GET /api/sessions/:id/background-tasks?status=...
func (h *Handler) ListBackgroundTasksAPI(c *gin.Context) {
	sessionID := c.Param("id")
	tasks := h.rt.BackgroundTasks(sessionID, c.Query("status"))
	if tasks == nil {
		tasks = []agent.BackgroundTaskRecord{}
	}
	c.JSON(http.StatusOK, gin.H{
		"tasks":                 tasks,
		"pending_notifications": h.rt.PendingBackgroundNotifications(sessionID),
	})
}

// GetBackgroundTaskAPI serves GET /api/sessions/:id/background-tasks/:task_id.
func (h *Handler) GetBackgroundTaskAPI(c *gin.Context) {
	rec, err := h.rt.BackgroundTaskStatus(c.Param("id"), c.Param("task_id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, rec)
}

// CancelBackgroundTaskAPI serves POST /api/sessions/:id/background-tasks/:task_id/cancel.
func (h *Handler) CancelBackgroundTaskAPI(c *gin.Context) {
	rec, err := h.rt.CancelBackgroundTask(c.Param("id"), c.Param("task_id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, rec)
}

func sendBackgroundTasks(rt *agent.Runtime, sessionID string, c *wsClient) {
	tasks := rt.BackgroundTasks(sessionID, "")
	if tasks == nil {
		tasks = []agent.BackgroundTaskRecord{}
	}
	c.send(map[string]any{
		"type": "background_tasks", "tasks": tasks,
		"pending_notifications": rt.PendingBackgroundNotifications(sessionID),
	})
}
