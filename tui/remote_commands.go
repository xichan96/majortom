package tui

import (
	"fmt"
	"strings"

	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/tui/styles"
)

func (m *remoteModel) cycleApprovalMode() {
	next := string(agent.ApprovalAuto)
	if strings.EqualFold(m.mode, string(agent.ApprovalAuto)) {
		next = string(agent.ApprovalManual)
	}
	m.mode = next
	m.writeJSON(map[string]any{"type": "set_mode", "mode": next})
	_ = m.emit(chatMessage{Role: "system", Content: fmt.Sprintf("Approval mode switched: %s (shift+tab to cycle)", next)})
}

// cyclePermissionPreset 在权限预设之间轮换，包括需要二次确认的预设（yolo）：
// 第一次 shift+tab 只提示风险并记下待确认的预设，再按一次才真正下发 confirm。
// 服务端收到 set_permission_preset 后会回一帧 ready，把新 preset 同步回来。
func (m *remoteModel) cyclePermissionPreset() {
	names := remotePresetCycleNames(m.presets)
	if len(names) == 0 {
		_ = m.emit(chatMessage{Role: "system", Content: "Permission presets not ready yet; use /permission <preset>."})
		return
	}
	cur := strings.ToLower(strings.TrimSpace(m.permissionPreset))
	idx := 0
	for i, n := range names {
		if n == cur {
			idx = i
			break
		}
	}
	next := names[(idx+1)%len(names)]
	confirm := false
	if opt, ok := remotePresetOption(m.presets, next); ok && opt.RequiresConfirmation && !m.skipPresetConfirm {
		if m.pendingPresetConfirm != next {
			m.pendingPresetConfirm = next
			_ = m.emit(chatMessage{Role: "system", Content: fmt.Sprintf("Permission preset %s grants blanket allow (%s). Press shift+tab again to confirm, or use /permission %s.", next, opt.Description, next)})
			return
		}
		confirm = true
	}
	m.pendingPresetConfirm = ""
	m.permissionPreset = next
	m.writeJSON(map[string]any{"type": "set_permission_preset", "preset": next, "confirm": confirm})
	_ = m.emit(chatMessage{Role: "system", Content: fmt.Sprintf("Permission preset switched: %s (shift+tab to cycle)", next)})
}

// remotePresetOption returns one preset entry from the ready frame by name.
func remotePresetOption(presets []agent.PresetOption, name string) (agent.PresetOption, bool) {
	for _, p := range presets {
		if p.Name == name {
			return p, true
		}
	}
	return agent.PresetOption{}, false
}

// remotePresetCycleNames 返回可轮换的预设名（按服务端下发的顺序，含需要确认的 yolo）。
func remotePresetCycleNames(presets []agent.PresetOption) []string {
	names := make([]string, 0, len(presets))
	for _, p := range presets {
		names = append(names, p.Name)
	}
	return names
}

// handlePermissionCommand 处理远程 TUI 的 /permission：无参时打印本地已知的预设表与当前值，
// 带参时直接发 set_permission_preset（而不是把命令文本转给服务端），这样 /permission <preset>
// 和 shift+tab 走同一条路径，服务端回的 ready 帧会同步显示。
func (m *remoteModel) handlePermissionCommand(t string) tea.Cmd {
	_, rest := agent.SplitSlashCommand(t)
	arg := strings.ToLower(strings.TrimSpace(rest))
	if arg == "" {
		return m.emit(chatMessage{Role: "system", Content: m.permissionSummary()})
	}
	if len(m.presets) == 0 {
		return m.emit(chatMessage{Role: "system", Content: "Permission presets not ready yet; try again in a moment."})
	}
	for _, p := range m.presets {
		if p.Name != arg {
			continue
		}
		if p.RequiresConfirmation && !m.skipPresetConfirm {
			return m.emit(chatMessage{Role: "system", Content: fmt.Sprintf("Permission preset %q needs confirmation; use the web console or set permission_skip_confirmations.", p.Name)})
		}
		m.permissionPreset = p.Name
		m.writeJSON(map[string]any{"type": "set_permission_preset", "preset": p.Name, "confirm": p.RequiresConfirmation})
		return m.emit(chatMessage{Role: "system", Content: fmt.Sprintf("Permission preset switched: %s (shift+tab to cycle)", p.Name)})
	}
	return m.emit(chatMessage{Role: "error", Content: fmt.Sprintf("unknown permission preset %q (available: %s)", arg, strings.Join(remotePresetCycleNames(m.presets), " / "))})
}

// permissionSummary 是 /permission 无参输出：当前预设 + 可选预设表。
func (m *remoteModel) permissionSummary() string {
	cur := strings.TrimSpace(m.permissionPreset)
	if cur == "" {
		cur = "custom"
	}
	lines := []string{fmt.Sprintf("permission preset: %s", cur)}
	if m.permission != "" {
		lines = append(lines, fmt.Sprintf("permission profile: %s", m.permission))
	}
	names := make([]string, 0, len(m.presets))
	for _, p := range m.presets {
		label := p.Name
		if p.RequiresConfirmation {
			label += " (needs confirmation)"
		}
		names = append(names, label)
	}
	if len(names) > 0 {
		lines = append(lines, "presets: "+strings.Join(names, " / "))
	}
	lines = append(lines, "usage: /permission [preset]  ·  shift+tab cycles")
	return strings.Join(lines, "\n")
}

func (m *remoteModel) handleThemeCommand(t string) tea.Cmd {
	_, rest := agent.SplitSlashCommand(t)
	if strings.TrimSpace(rest) == "" {
		return m.emit(chatMessage{Role: "system", Content: fmt.Sprintf("Current theme: %s (available: %s)", styles.ThemeName(), strings.Join(styles.ThemeNames(), " / "))})
	}
	if err := applyTheme(rest); err != nil {
		return m.emit(chatMessage{Role: "error", Content: err.Error()})
	}
	// 需要刷新所有已打印历史：清屏后按新主题重绘
	m.transcript = append(m.transcript, chatMessage{Role: "system", Content: "Theme switched: " + styles.ThemeName()})
	return m.repaint()
}
