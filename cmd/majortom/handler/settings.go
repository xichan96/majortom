package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/xichan96/majortom/internal/appdto"
)

// GetSettingsAPI serves GET /api/settings: the effective configuration plus the discovered
// roles / skills / rules shown in the settings modal.
func (h *Handler) GetSettingsAPI(c *gin.Context) {
	c.JSON(http.StatusOK, h.rt.SettingsSnapshot())
}

// PutSettingsAPI serves PUT /api/settings: validates the draft, writes config.toml (and the
// global rules file when supplied), applies what can be applied live, and returns the fresh
// snapshot plus the keys that need a restart.
func (h *Handler) PutSettingsAPI(c *gin.Context) {
	var up appdto.SettingsUpdate
	if err := c.ShouldBindJSON(&up); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体不是有效的设置 JSON: " + err.Error()})
		return
	}
	res, err := h.rt.SaveSettings(up)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, appdto.SettingsSaveResponse{SettingsApplyResult: res, Snapshot: h.rt.SettingsSnapshot()})
}

// TestConnectionAPI serves POST /api/settings/test: probe the provider /models endpoint with
// the connection draft from the modal (empty fields use the stored config).
func (h *Handler) TestConnectionAPI(c *gin.Context) {
	var req appdto.ConnectionTestRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体不是有效的 JSON: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, h.rt.TestConnection(req))
}

// SaveRoleAPI serves POST /api/settings/roles: write one role to <configDir>/roles/<name>.md.
func (h *Handler) SaveRoleAPI(c *gin.Context) {
	var draft appdto.RoleDraft
	if err := c.ShouldBindJSON(&draft); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体不是有效的角色 JSON: " + err.Error()})
		return
	}
	path, err := h.rt.SaveRole(draft)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"path": path, "snapshot": h.rt.SettingsSnapshot()})
}

// DeleteRoleAPI serves DELETE /api/settings/roles/:name: remove a user-authored role file.
func (h *Handler) DeleteRoleAPI(c *gin.Context) {
	if err := h.rt.DeleteRole(c.Param("name")); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"snapshot": h.rt.SettingsSnapshot()})
}
