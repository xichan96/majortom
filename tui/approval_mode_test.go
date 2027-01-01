package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/xichan96/majortom/internal/app/agent"
	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"
)

// shift+tab 在权限模式之间轮换（ro / ask / auto，跳过 needs-confirm 的 yolo），
// 不能被其它面板/浮层吞掉：恢复 session 之后 m.pending、m.picker 等状态可能残留，
// 按键必须仍然生效。
func TestShiftTabTogglesApprovalModeDespiteOverlays(t *testing.T) {
	cases := []struct {
		name  string
		setup func(m *model)
	}{
		{"plain", func(m *model) {}},
		{"approval box open", func(m *model) { m.pending = &pendingApproval{} }},
		{"session picker open", func(m *model) { m.picker = &sessionPicker{} }},
		{"shortcuts overlay open", func(m *model) { m.showShortcuts = true }},
		{"agents panel open", func(m *model) { m.agentsOpen = true }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rt := newSteerTestRuntime(t, "http://127.0.0.1:1/v1")
			if err := rt.SetPermissionPreset("ask", false); err != nil {
				t.Fatal(err)
			}
			m := newModel(context.Background(), rt, make(chan approvalReq), false)
			tc.setup(m)

			nm, _ := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
			got := nm.(*model)
			if got.rt.CurrentPermissionPreset() != "auto" {
				t.Fatalf("preset = %q, want auto", got.rt.CurrentPermissionPreset())
			}
			if got.rt.Policy.Mode() != agent.ApprovalAuto {
				t.Fatalf("policy mode = %q, want auto", got.rt.Policy.Mode())
			}
			if got.rt.Config.ApprovalMode != "auto" {
				t.Fatalf("config approval mode = %q, want auto", got.rt.Config.ApprovalMode)
			}
		})
	}
}

// --session 走 remote 客户端：shift+tab 必须把 set_permission_preset 发给服务端并推进本地显示，
// 否则恢复会话后按键完全没反应（前两次只修了本地 model 的 keybinding）。
func TestRemoteShiftTabTogglesApprovalMode(t *testing.T) {
	m := newRemoteModel("http://127.0.0.1:1", "s1")
	m.width, m.height = 80, 24
	m.sized, m.ready, m.welcomed = true, true, true
	m.mode = "manual"
	m.permissionPreset = "ask"
	m.presets = []agent.PresetOption{
		{Name: "ro"}, {Name: "ask"}, {Name: "auto"},
		{Name: "yolo", RequiresConfirmation: true},
	}

	nm, _ := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	got := nm.(*remoteModel)
	if got.permissionPreset != "auto" {
		t.Fatalf("preset = %q, want auto", got.permissionPreset)
	}
	if len(got.transcript) == 0 || !strings.Contains(got.transcript[len(got.transcript)-1].Content, "auto") {
		t.Fatalf("expected system notice about auto preset, transcript=%+v", got.transcript)
	}

	nm, _ = got.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	got = nm.(*remoteModel)
	// auto 之后是 yolo：需要二次确认，第一次只提示风险，预设不变。
	if got.permissionPreset != "auto" {
		t.Fatalf("preset after auto = %q, want auto (yolo waits for confirm)", got.permissionPreset)
	}
	if got.pendingPresetConfirm != "yolo" {
		t.Fatalf("pendingPresetConfirm = %q, want yolo", got.pendingPresetConfirm)
	}
}

// yolo 在 shift+tab 轮换里，但需要二次确认：第一次只提示风险，再按一次才切过去。
func TestShiftTabReachesYoloAfterConfirm(t *testing.T) {
	rt := newSteerTestRuntime(t, "http://127.0.0.1:1/v1")
	if err := rt.SetPermissionPreset("auto", false); err != nil {
		t.Fatal(err)
	}
	m := newModel(context.Background(), rt, make(chan approvalReq), false)

	nm, _ := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	got := nm.(*model)
	if got.rt.CurrentPermissionPreset() != "auto" {
		t.Fatalf("preset = %q, want auto (yolo must wait for confirmation)", got.rt.CurrentPermissionPreset())
	}
	if got.pendingPresetConfirm != "yolo" {
		t.Fatalf("pendingPresetConfirm = %q, want yolo", got.pendingPresetConfirm)
	}
	last := got.messages[len(got.messages)-1].Content
	if !strings.Contains(last, "yolo") || !strings.Contains(last, "shift+tab again") {
		t.Fatalf("expected confirmation prompt, got %q", last)
	}

	nm, _ = got.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	got = nm.(*model)
	if got.rt.CurrentPermissionPreset() != "yolo" {
		t.Fatalf("preset = %q, want yolo after second shift+tab", got.rt.CurrentPermissionPreset())
	}
	if got.rt.EffectivePermissionProfile() != "yolo" || got.rt.Policy.Mode() != agent.ApprovalAuto {
		t.Fatalf("profile/mode = %q/%q, want yolo/auto", got.rt.EffectivePermissionProfile(), got.rt.Policy.Mode())
	}
	if got.pendingPresetConfirm != "" {
		t.Fatalf("pendingPresetConfirm = %q, want cleared", got.pendingPresetConfirm)
	}
}

// permission_skip_confirmations 打开时 shift+tab 直接切到 yolo，不再要二次确认。
func TestShiftTabYoloSkipsConfirmWhenConfigured(t *testing.T) {
	rt := newSteerTestRuntime(t, "http://127.0.0.1:1/v1")
	rt.Config.PermissionSkipConfirmations = true
	if err := rt.SetPermissionPreset("auto", false); err != nil {
		t.Fatal(err)
	}
	m := newModel(context.Background(), rt, make(chan approvalReq), false)

	nm, _ := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	got := nm.(*model)
	if got.rt.CurrentPermissionPreset() != "yolo" {
		t.Fatalf("preset = %q, want yolo", got.rt.CurrentPermissionPreset())
	}
}

// remote 客户端同样要能切到 yolo：第一次只提示，第二次带 confirm=true 下发。
func TestRemoteShiftTabReachesYoloAfterConfirm(t *testing.T) {
	m := newRemoteModel("http://127.0.0.1:1", "s1")
	m.width, m.height = 80, 24
	m.sized, m.ready, m.welcomed = true, true, true
	m.permissionPreset = "auto"
	m.presets = []agent.PresetOption{
		{Name: "ro"}, {Name: "ask"}, {Name: "auto"},
		{Name: "yolo", RequiresConfirmation: true, Description: "Yolo: allow everything, use with care"},
	}

	nm, _ := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	got := nm.(*remoteModel)
	if got.permissionPreset != "auto" {
		t.Fatalf("preset = %q, want auto (yolo must wait for confirmation)", got.permissionPreset)
	}
	if got.pendingPresetConfirm != "yolo" {
		t.Fatalf("pendingPresetConfirm = %q, want yolo", got.pendingPresetConfirm)
	}
	if last := got.transcript[len(got.transcript)-1].Content; !strings.Contains(last, "shift+tab again") {
		t.Fatalf("expected confirmation prompt, got %q", last)
	}

	nm, _ = got.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	got = nm.(*remoteModel)
	if got.permissionPreset != "yolo" {
		t.Fatalf("preset = %q, want yolo after second shift+tab", got.permissionPreset)
	}
	if got.pendingPresetConfirm != "" {
		t.Fatalf("pendingPresetConfirm = %q, want cleared", got.pendingPresetConfirm)
	}
}

// 服务端回帧的 approval_mode 必须覆盖本地显示，保持与服务端 Policy 一致。
func TestRemoteReadySyncsApprovalMode(t *testing.T) {
	m := newRemoteModel("http://127.0.0.1:1", "s1")
	m.width, m.height = 80, 24
	m.sized = true
	m.mode = "manual"
	_, _ = m.Update(remoteMsg{"type": "ready", "session_id": "s1", "provider": "p", "model": "m", "role": "ops", "approval_mode": "auto"})
	if m.mode != "auto" {
		t.Fatalf("mode = %q, want auto after ready frame", m.mode)
	}
}

// 恢复 session 之后 shift+tab 仍必须能切换权限模式：/resume 会把 m.pendingClear 置位、
// 重建 welcome 消息并把 m.printed 归零，这些副作用不能让按键失效。
func TestShiftTabTogglesApprovalModeAfterResume(t *testing.T) {
	rt := newSteerTestRuntime(t, "http://127.0.0.1:1/v1")
	if err := rt.SetPermissionPreset("ask", false); err != nil {
		t.Fatal(err)
	}
	// 造一条已保存的 session，供 /resume 恢复。
	id := rt.ActiveSessionID()
	if id == "" {
		t.Fatal("runtime has no active session id")
	}
	if err := agent.SaveSession(rt.Store.Dir, agent.SessionData{
		ID:       id,
		Messages: []agent.Msg{{Role: "user", Content: "hello"}},
	}); err != nil {
		t.Fatal(err)
	}

	m := newModel(context.Background(), rt, make(chan approvalReq), false)
	if handled, _ := m.handleLocalCommand("/resume " + id); !handled {
		t.Fatal("/resume not handled")
	}
	if !m.pendingClear {
		t.Fatal("resume should set pendingClear")
	}

	nm, _ := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	got := nm.(*model)
	if got.rt.CurrentPermissionPreset() != "auto" {
		t.Fatalf("preset = %q, want auto", got.rt.CurrentPermissionPreset())
	}
	if got.rt.Policy.Mode() != agent.ApprovalAuto {
		t.Fatalf("policy mode = %q, want auto", got.rt.Policy.Mode())
	}
}

// remote 客户端的 /permission <preset> 必须走 set_permission_preset（和 shift+tab 同一条路），
// 而不是把命令文本当普通 command 帧丢给服务端；无参时打印本地已知的预设表。
func TestRemotePermissionCommandSwitchesPreset(t *testing.T) {
	m := newRemoteModel("http://127.0.0.1:1", "s1")
	m.width, m.height = 80, 24
	m.sized, m.ready, m.welcomed = true, true, true
	m.permissionPreset = "ask"
	m.permission = "ask"
	m.presets = []agent.PresetOption{
		{Name: "ro"}, {Name: "ask"}, {Name: "auto"},
		{Name: "yolo", RequiresConfirmation: true},
	}

	submit := func(m *remoteModel, text string) *remoteModel {
		t.Helper()
		m.input.SetValue(text)
		nm, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		return nm.(*remoteModel)
	}

	// /permission <preset> 走 set_permission_preset，本地显示立即推进。
	got := submit(m, "/permission auto")
	if got.permissionPreset != "auto" {
		t.Fatalf("preset = %q, want auto", got.permissionPreset)
	}

	// 无参：打印当前预设与可选表，不改状态。
	got = submit(got, "/permission")
	if got.permissionPreset != "auto" {
		t.Fatalf("bare /permission must not switch preset, got %q", got.permissionPreset)
	}
	last := got.transcript[len(got.transcript)-1].Content
	if !strings.Contains(last, "auto") || !strings.Contains(last, "yolo (needs confirmation)") {
		t.Fatalf("summary missing preset table: %q", last)
	}

	// yolo 需要确认：默认拒绝，不静默切过去。
	got = submit(got, "/permission yolo")
	if got.permissionPreset != "auto" {
		t.Fatalf("yolo must not switch without confirmation, got %q", got.permissionPreset)
	}

	// 未知预设报错。
	got = submit(got, "/permission nope")
	if got.transcript[len(got.transcript)-1].Role != "error" {
		t.Fatalf("unknown preset should be an error, got %+v", got.transcript[len(got.transcript)-1])
	}
}
