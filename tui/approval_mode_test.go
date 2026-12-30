package tui

import (
	"context"
	"testing"

	"github.com/xichan96/majortom/internal/app/agent"
	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"
)

// shift+tab 切换审批模式不能被其它面板/浮层吞掉：恢复 session 之后 m.pending、m.picker
// 等状态可能残留，按键必须仍然生效。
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
			if _, err := rt.SetApprovalMode("manual"); err != nil {
				t.Fatal(err)
			}
			m := newModel(context.Background(), rt, make(chan approvalReq), false)
			tc.setup(m)

			nm, _ := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
			got := nm.(*model)
			if got.rt.Policy.Mode() != agent.ApprovalAuto {
				t.Fatalf("policy mode = %q, want auto", got.rt.Policy.Mode())
			}
			if got.rt.Config.ApprovalMode != "auto" {
				t.Fatalf("config approval mode = %q, want auto", got.rt.Config.ApprovalMode)
			}
		})
	}
}
