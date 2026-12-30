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
	shells := h.rt.BackgroundShells(sessionID)
	if shells == nil {
		shells = []agent.BackgroundShellInfo{}
	}
	c.JSON(http.StatusOK, gin.H{
		"tasks":                 tasks,
		"shells":                shells,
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
// The id may also name a background Bash shell started by the session.
func (h *Handler) CancelBackgroundTaskAPI(c *gin.Context) {
	sessionID := c.Param("id")
	id := c.Param("task_id")
	if rec, err := h.rt.CancelBackgroundTask(sessionID, id); err == nil {
		c.JSON(http.StatusOK, rec)
		return
	}
	if err := h.rt.CancelBackgroundShell(sessionID, id); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id, "status": "killed"})
}

func sendBackgroundTasks(rt *agent.Runtime, sessionID string, c *wsClient) {
	tasks := rt.BackgroundTasks(sessionID, "")
	if tasks == nil {
		tasks = []agent.BackgroundTaskRecord{}
	}
	shells := rt.BackgroundShells(sessionID)
	if shells == nil {
		shells = []agent.BackgroundShellInfo{}
	}
	c.send(map[string]any{
		"type": "background_tasks", "tasks": tasks, "shells": shells,
		"pending_notifications": rt.PendingBackgroundNotifications(sessionID),
	})
}
