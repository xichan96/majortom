package handler

import (
	"io"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/xichan96/majortom/internal/appdto"
)

// maxSkillUploadBytes caps one skill package upload (the installer enforces the same ceiling).
const maxSkillUploadBytes = 24 << 20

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
		c.JSON(http.StatusBadRequest, gin.H{"error": "request body is not valid settings JSON: " + err.Error()})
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
		c.JSON(http.StatusBadRequest, gin.H{"error": "request body is not valid JSON: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, h.rt.TestConnection(req))
}

// SaveRoleAPI serves POST /api/settings/roles: write one role to <configDir>/roles/<name>.md.
func (h *Handler) SaveRoleAPI(c *gin.Context) {
	var draft appdto.RoleDraft
	if err := c.ShouldBindJSON(&draft); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "request body is not valid role JSON: " + err.Error()})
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

// SkillTargetsAPI serves GET /api/settings/skills/targets: the directories an uploaded skill
// package can be installed into.
func (h *Handler) SkillTargetsAPI(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"targets": h.rt.SkillInstallTargets()})
}

// UploadSkillAPI serves POST /api/settings/skills/upload: multipart form with a "file" part
// (.zip / .tar.gz) and an optional "target" key, installing the package into a skill directory.
func (h *Handler) UploadSkillAPI(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxSkillUploadBytes)
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "missing upload file (form field file): " + err.Error()})
		return
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(file)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to read uploaded file: " + err.Error()})
		return
	}
	installed, err := h.rt.InstallSkill(data, header.Filename, c.PostForm("target"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"path": installed, "snapshot": h.rt.SettingsSnapshot()})
}
