package config

import "strings"

// PermissionPreset 是一个具名权限预设：把权限画像（profile）与审批模式（approval_mode）捆绑在一起。
// 内置预设见 BuiltinPermissionPresets；配置里的同名条目覆盖内置预设。
type PermissionPreset struct {
	Name                 string `toml:"name"`
	Profile              string `toml:"profile"`                 // ro / ask / auto / yolo
	ApprovalMode         string `toml:"approval_mode,omitempty"` // manual / auto
	Label                string `toml:"label,omitempty"`
	Description          string `toml:"description,omitempty"`
	RequiresConfirmation bool   `toml:"requires_confirmation,omitempty"`
}

// BuiltinPermissionPresets 返回内置的四个权限预设（ro / ask / auto / yolo）。
//
// 模式名与底层 profile 名保持一致：ro / ask / auto / yolo。
// 旧名 full 仍作为兼容输入被接受并归一化为 yolo。
func BuiltinPermissionPresets() []PermissionPreset {
	return []PermissionPreset{
		{Name: "ro", Profile: "ro", ApprovalMode: "manual", Label: "ro", Description: "Read-only: allow reads, deny every write and prompt command"},
		{Name: "ask", Profile: "ask", ApprovalMode: "manual", Label: "ask", Description: "Ask: reads run without approval, high-risk actions need user confirmation"},
		{Name: "auto", Profile: "auto", ApprovalMode: "auto", Label: "auto", Description: "Auto: run allow / prompt automatically, deny forbidden (classifier checked)"},
		{Name: "yolo", Profile: "yolo", ApprovalMode: "auto", Label: "yolo", Description: "Yolo: allow everything, use with care", RequiresConfirmation: true},
	}
}

// EffectivePermissionPresets 返回内置预设叠加配置覆盖后的预设表（按内置顺序，自定义预设追加在后）。
func (c Config) EffectivePermissionPresets() []PermissionPreset {
	out := BuiltinPermissionPresets()
	index := make(map[string]int, len(out))
	for i, p := range out {
		index[p.Name] = i
	}
	for _, p := range c.PermissionPresets {
		name := strings.ToLower(strings.TrimSpace(p.Name))
		if name == "" {
			continue
		}
		p.Name = name
		p.Profile = strings.ToLower(strings.TrimSpace(p.Profile))
		p.ApprovalMode = strings.ToLower(strings.TrimSpace(p.ApprovalMode))
		if i, ok := index[name]; ok {
			out[i] = p
			continue
		}
		index[name] = len(out)
		out = append(out, p)
	}
	return out
}

// normalizePermissionPresets 归一化预设名 / profile / approval_mode，并丢弃缺少 name 或 profile 无效的条目。
func normalizePermissionPresets(in []PermissionPreset) []PermissionPreset {
	if len(in) == 0 {
		return nil
	}
	out := make([]PermissionPreset, 0, len(in))
	for _, p := range in {
		p.Name = strings.ToLower(strings.TrimSpace(p.Name))
		p.Profile = strings.ToLower(strings.TrimSpace(p.Profile))
		p.ApprovalMode = strings.ToLower(strings.TrimSpace(p.ApprovalMode))
		if p.Name == "" {
			continue
		}
		switch p.Profile {
		case "ro", "readonly":
			p.Profile = "ro"
		case "ask", "auto":
		case "yolo", "full":
			p.Profile = "yolo"
		default:
			continue
		}
		if p.ApprovalMode != "manual" && p.ApprovalMode != "auto" {
			p.ApprovalMode = ""
		}
		out = append(out, p)
	}
	return out
}
