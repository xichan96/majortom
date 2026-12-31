package handler

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/app/agent/adapters/store"
)

// PermissionPresetsAPI serves GET /api/permission-presets: the selectable permission presets
// (built-in readonly / ask / auto / full plus config overrides) and the host defaults.
func (h *Handler) PermissionPresetsAPI(c *gin.Context) {
	cat := h.rt.PermissionCatalog()
	cat.Current = ""
	c.JSON(http.StatusOK, cat)
}

// SessionPermissionAPI serves GET /api/sessions/:id/permission: the preset in effect for one
// session plus the selectable presets.
func (h *Handler) SessionPermissionAPI(c *gin.Context) {
	id := c.Param("id")
	if _, err := agent.LoadSession(h.rt.Store, id); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	cat := h.rt.PermissionCatalog()
	cat.Current = h.presetForSession(id)
	c.JSON(http.StatusOK, cat)
}

// presetForSession reports the preset in effect for one session: the live runtime's value
// when the session is open, else the host's current selection.
func (h *Handler) presetForSession(id string) string {
	h.mu.Lock()
	slot := h.sessions[id]
	h.mu.Unlock()
	if slot != nil && slot.rt != nil {
		return slot.rt.CurrentPermissionPreset()
	}
	// No live runtime: report the preset persisted on the session file, not the host default.
	if data, err := agent.LoadSession(h.rt.Store, id); err == nil && strings.TrimSpace(data.PermissionPreset) != "" {
		return data.PermissionPreset
	}
	return h.rt.CurrentPermissionPreset()
}

// SetSessionPermissionAPI serves PUT /api/sessions/:id/permission: switch the session to a
// named preset (profile + approval mode). A preset that needs confirmation (full) is refused
// with 409 unless the body sets confirm=true or permission_skip_confirmations is on.
func (h *Handler) SetSessionPermissionAPI(c *gin.Context) {
	id := c.Param("id")
	if _, err := agent.LoadSession(h.rt.Store, id); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	var req struct {
		Preset  string `json:"preset"`
		Confirm bool   `json:"confirm"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "request body is not valid JSON: " + err.Error()})
		return
	}
	// Persist first: the choice survives reconnects and resumes, and a session without a live
	// runtime still records it for its next turn.
	if err := h.rt.SaveSessionPermissionPreset(id, req.Preset, req.Confirm); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, store.ErrSessionNotFound) {
			status = http.StatusNotFound
		}
		if errors.Is(err, agent.ErrPresetNeedsConfirm) {
			status = http.StatusConflict
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	h.mu.Lock()
	slot := h.sessions[id]
	h.mu.Unlock()
	if slot != nil && slot.rt != nil {
		if err := slot.rt.SetPermissionPreset(req.Preset, req.Confirm); err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, agent.ErrPresetNeedsConfirm) {
				status = http.StatusConflict
			}
			c.JSON(status, gin.H{"error": err.Error()})
			return
		}
	}
	cat := h.rt.PermissionCatalog()
	cat.Current = h.presetForSession(id)
	c.JSON(http.StatusOK, cat)
}
