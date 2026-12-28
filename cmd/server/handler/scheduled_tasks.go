package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/xichan96/majortom/internal/app/agent/scheduler"
)

// taskSummary is a task plus the summary of its most recent run (GET /api/scheduled-tasks).
type taskSummary struct {
	scheduler.Task
	LastRun *scheduler.Run `json:"last_run,omitempty"`
}

// schedulerEngine returns the scheduler engine the runtime host attached, or nil when the
// runtime has none (tests that build a bare runtime). The engine's lifecycle belongs to the
// runtime (docs/adr/0005-scheduler-host-wiring.md), so the handler only borrows it.
func (h *Handler) schedulerEngine() *scheduler.Engine {
	if h == nil || h.rt == nil {
		return nil
	}
	eng, _ := h.rt.Scheduler().(*scheduler.Engine)
	return eng
}

// noScheduler writes the 503 used when the engine was not started (tests, TUI hosts).
func noScheduler(c *gin.Context) {
	c.JSON(http.StatusServiceUnavailable, gin.H{"error": "scheduler is not available"})
}

// ListScheduledTasksAPI serves GET /api/scheduled-tasks: every task with its latest run summary.
func (h *Handler) ListScheduledTasksAPI(c *gin.Context) {
	eng := h.schedulerEngine()
	if eng == nil {
		noScheduler(c)
		return
	}
	tasks := eng.List()
	out := make([]taskSummary, 0, len(tasks))
	for _, t := range tasks {
		s := taskSummary{Task: t}
		if runs, err := eng.Runs(t.ID); err == nil && len(runs) > 0 {
			last := runs[len(runs)-1]
			s.LastRun = &last
		}
		out = append(out, s)
	}
	c.JSON(http.StatusOK, gin.H{"tasks": out})
}

// CreateScheduledTaskAPI serves POST /api/scheduled-tasks.
func (h *Handler) CreateScheduledTaskAPI(c *gin.Context) {
	eng := h.schedulerEngine()
	if eng == nil {
		noScheduler(c)
		return
	}
	var task scheduler.Task
	if err := c.ShouldBindJSON(&task); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	task.ID = ""
	created, err := eng.Create(task)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, created)
}

// GetScheduledTaskAPI serves GET /api/scheduled-tasks/:id.
func (h *Handler) GetScheduledTaskAPI(c *gin.Context) {
	eng := h.schedulerEngine()
	if eng == nil {
		noScheduler(c)
		return
	}
	task, ok := eng.Get(c.Param("id"))
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": scheduler.ErrNotFound.Error()})
		return
	}
	c.JSON(http.StatusOK, task)
}

// UpdateScheduledTaskAPI serves PUT /api/scheduled-tasks/:id (reloads the cron registration).
func (h *Handler) UpdateScheduledTaskAPI(c *gin.Context) {
	eng := h.schedulerEngine()
	if eng == nil {
		noScheduler(c)
		return
	}
	var task scheduler.Task
	if err := c.ShouldBindJSON(&task); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	updated, err := eng.Update(c.Param("id"), task)
	if err != nil {
		if errors.Is(err, scheduler.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, updated)
}

// DeleteScheduledTaskAPI serves DELETE /api/scheduled-tasks/:id (task + its run history).
func (h *Handler) DeleteScheduledTaskAPI(c *gin.Context) {
	eng := h.schedulerEngine()
	if eng == nil {
		noScheduler(c)
		return
	}
	if err := eng.Delete(c.Param("id")); err != nil {
		if errors.Is(err, scheduler.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// RunScheduledTaskAPI serves POST /api/scheduled-tasks/:id/run: one manual trigger. The run
// executes synchronously and its record is returned.
func (h *Handler) RunScheduledTaskAPI(c *gin.Context) {
	eng := h.schedulerEngine()
	if eng == nil {
		noScheduler(c)
		return
	}
	run, err := eng.RunNow(c.Param("id"))
	if err != nil {
		if errors.Is(err, scheduler.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, run)
}

// ScheduledTaskRunsAPI serves GET /api/scheduled-tasks/:id/runs: the recorded runs, oldest first.
func (h *Handler) ScheduledTaskRunsAPI(c *gin.Context) {
	eng := h.schedulerEngine()
	if eng == nil {
		noScheduler(c)
		return
	}
	id := c.Param("id")
	if _, ok := eng.Get(id); !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": scheduler.ErrNotFound.Error()})
		return
	}
	runs, err := eng.Runs(id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"runs": runs})
}
