package core

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/xichan96/majortom/internal/pkg/util"
)

// DefaultPermissionProfile 是权限画像的默认值：未配置 permission_profile 时生效。
// 默认 ask 表示读操作免审批、高风险动作需要人工确认（docs/designs/harness-borrowing.md §3.4）。
const DefaultPermissionProfile = "ask"

func normalizePermissionProfile(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "ro", "readonly":
		return "ro"
	case "ask", "auto":
		return strings.ToLower(strings.TrimSpace(p))
	case "yolo", "full":
		return "yolo"
	default:
		return ""
	}
}

// EffectivePermissionProfile returns the effective permission profile: role override > workspace prefix override > global config.
func (rt *Runtime) EffectivePermissionProfile() string {
	if rt == nil {
		return DefaultPermissionProfile
	}
	if p := normalizePermissionProfile(rt.Config.RolePermissions[rt.activeRoleName()]); p != "" {
		return p
	}
	ws := rt.workspaceDir()
	bestLen := -1
	best := ""
	for rawPath, prof := range rt.Config.WorkspacePermissions {
		p := normalizePermissionProfile(prof)
		if p == "" {
			continue
		}
		path := util.ExpandHomePath(strings.TrimSpace(rawPath))
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}
		if path == "" {
			continue
		}
		if ws == path || strings.HasPrefix(ws, strings.TrimRight(path, string(filepath.Separator))+string(filepath.Separator)) {
			if len(path) > bestLen {
				bestLen = len(path)
				best = p
			}
		}
	}
	if best != "" {
		return best
	}
	if p := normalizePermissionProfile(rt.Config.PermissionProfile); p != "" {
		return p
	}
	// 未配置权限画像时默认 ask，而不是留空交给 approval_mode 决定。
	return DefaultPermissionProfile
}

// ApplyPermissionProfile syncs the effective permission profile to the Toolbox.
func (rt *Runtime) ApplyPermissionProfile() {
	if rt == nil || rt.Toolbox == nil {
		return
	}
	rt.Toolbox.PermissionProfile = rt.EffectivePermissionProfile()
}

// SetPermissionProfile sets the global permission profile and applies it immediately.
func (rt *Runtime) SetPermissionProfile(profile string) error {
	raw := strings.ToLower(strings.TrimSpace(profile))
	if raw != "" && normalizePermissionProfile(raw) == "" {
		return fmt.Errorf("unknown permission profile %q (expected ro / ask / auto / yolo)", profile)
	}
	rt.Config.PermissionProfile = normalizePermissionProfile(raw)
	rt.ApplyPermissionProfile()
	return nil
}

// PermissionSummary returns the /permission output.
func (rt *Runtime) PermissionSummary() string {
	effective := rt.EffectivePermissionProfile()
	lines := []string{
		fmt.Sprintf("effective permission profile: %s", effective),
		fmt.Sprintf("global permission_profile: %s", orDash(rt.Config.PermissionProfile)),
	}
	if p := rt.Config.RolePermissions[rt.activeRoleName()]; p != "" {
		lines = append(lines, fmt.Sprintf("role @%s override: %s", rt.activeRoleName(), p))
	}
	if len(rt.Config.WorkspacePermissions) > 0 {
		lines = append(lines, "workspace override rules:")
		for k, v := range rt.Config.WorkspacePermissions {
			lines = append(lines, fmt.Sprintf("  %s -> %s", k, v))
		}
	}
	lines = append(lines, fmt.Sprintf("permission preset: %s (default: %s)", rt.CurrentPermissionPreset(), rt.defaultPermissionPreset()))
	var names []string
	for _, p := range rt.permissionPresets() {
		names = append(names, p.Name)
	}
	lines = append(lines, "presets: "+strings.Join(names, " / "))
	lines = append(lines, "profile notes: ro=allow read-only commands, deny the rest; ask=manual confirmation; auto=allow/prompt run automatically, forbidden is denied; yolo=allow everything (use with care)")
	lines = append(lines, "usage: /permission [ro|ask|auto|yolo|<preset>]")
	return strings.Join(lines, "\n")
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

// PermissionCommand handles the /permission [profile] command.
func (rt *Runtime) PermissionCommand(rest string) string {
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return rt.PermissionSummary()
	}
	// A named preset (built-in or configured) bundles profile + approval mode; a bare
	// profile name still works and keeps the current approval mode.
	if _, ok := rt.findPermissionPreset(rest); ok {
		if err := rt.SetPermissionPreset(rest, false); err != nil {
			return "error: " + err.Error()
		}
		return "permission preset switched to: " + rt.CurrentPermissionPreset() + "\n" + rt.PermissionSummary()
	}
	if err := rt.SetPermissionProfile(rest); err != nil {
		return "error: " + err.Error()
	}
	return "permission profile switched to: " + normalizePermissionProfile(rest) + "\n" + rt.PermissionSummary()
}
