package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/xichan96/majortom/internal/app/agent/adapters/skills"
	"github.com/xichan96/majortom/internal/config"
)

// SkillInstallTarget describes one directory the settings UI can install an uploaded skill into.
type SkillInstallTarget struct {
	Key   string `json:"key"`
	Path  string `json:"path"`
	Label string `json:"label"`
}

// SkillInstallTargets lists the writable skill directories offered by the upload dialog:
// the user-level ~/.majortom/skills and the project-level ./.majortom/skills.
func (rt *Runtime) SkillInstallTargets() []SkillInstallTarget {
	home := config.MajortomHome()
	if strings.TrimSpace(rt.ConfigPath) != "" {
		home = filepath.Dir(rt.ConfigPath)
	}
	targets := []SkillInstallTarget{
		{Key: "user", Path: filepath.Join(home, "skills"), Label: "~/.majortom/skills"},
	}
	if ws := rt.workspaceDir(); strings.TrimSpace(ws) != "" {
		targets = append(targets, SkillInstallTarget{
			Key:   "project",
			Path:  filepath.Join(ws, ".majortom", "skills"),
			Label: "./.majortom/skills",
		})
	}
	return targets
}

// InstallSkill unpacks an uploaded skill package into the requested install target ("" or an
// unknown key falls back to the user-level directory) and refreshes skill discovery.
func (rt *Runtime) InstallSkill(archive []byte, filename, target string) (string, error) {
	targets := rt.SkillInstallTargets()
	dir := targets[0].Path
	for _, t := range targets {
		if strings.EqualFold(strings.TrimSpace(target), t.Key) {
			dir = t.Path
			break
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("failed to create skill directory: %w", err)
	}
	installed, err := skills.Install(archive, filename, dir)
	if err != nil {
		return "", err
	}
	rt.RefreshSkills()
	return installed, nil
}
