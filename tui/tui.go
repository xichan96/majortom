// Package tui 提供 majortom 的终端交互界面（classic 内联渲染）。
package tui

import (
	"context"
	"fmt"
	"io"
	"strings"

	cortexlogger "github.com/xichan96/cortex/pkg/logger"

	"github.com/xichan96/majortom/internal/app/agent"
	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"
)

// Run 启动 TUI 交互界面。
func Run(ctx context.Context, rt *agent.Runtime) error {
	if rt == nil || rt.Agent == nil || rt.Toolbox == nil {
		return fmt.Errorf("majortom runtime is not initialized")
	}
	// TUI 独占终端：静默 cortex 全局日志（否则会打印到屏幕打断内联渲染）。
	prevLogger := cortexlogger.GetLogger()
	cortexlogger.SetGlobalLogger(cortexlogger.NewLoggerWithConfig(&cortexlogger.LoggerConfig{Silent: true}))
	defer cortexlogger.SetGlobalLogger(prevLogger)
	autoApprove := false
	if cp, ok := rt.Toolbox.Approver.(*agent.CLIPrompt); ok && cp.AutoApprove {
		autoApprove = true
	}
	approvalCh := make(chan approvalReq)
	rt.Toolbox.Approver = &tuiApprover{ch: approvalCh, autoApprove: autoApprove}
	questionCh := make(chan questionReq)
	rt.Toolbox.Questioner = &tuiQuestioner{ch: questionCh}

	m := newModel(ctx, rt, approvalCh, autoApprove)
	m.questionCh = questionCh
	// classic 内联渲染模式：
	// 历史消息通过 Println 写入终端滚动区，只重绘底部输入区/审批框；
	// 不回放 alt-screen 全屏，滚动和复制都交给终端原生能力，渲染数据量很小。
	rt.RunHook(ctx, agent.HookSessionStart, map[string]any{"platform": "tui"})
	if rt.Audit != nil {
		rt.Audit.Log(agent.AuditEntry{Event: "session_start", Role: rt.ActiveRole, Detail: "tui"})
	}
	defer func() {
		rt.RunHook(ctx, agent.HookSessionEnd, map[string]any{"platform": "tui"})
		if rt.Audit != nil {
			rt.Audit.Log(agent.AuditEntry{Event: "session_end", Role: rt.ActiveRole, Detail: "tui"})
		}
	}()
	p := tea.NewProgram(m)
	m.send = p.Send
	_, err := p.Run()
	printResumeHint(rt.Toolbox.Out, ResumeCommand(rt.ActiveSessionID(), ""))
	return err
}

// ResumeCommand returns the shell command that reopens the given session, or "" when there is
// nothing to resume. serverURL empty means the local agent; otherwise the remote TUI client.
func ResumeCommand(sessionID, serverURL string) string {
	id := strings.TrimSpace(sessionID)
	if id == "" {
		return ""
	}
	if base := strings.TrimRight(strings.TrimSpace(serverURL), "/"); base != "" {
		return fmt.Sprintf("majortom tui --server %s --session %s", base, id)
	}
	return "majortom --session " + id
}

// printResumeHint writes the resume command after the TUI has left the terminal.
func printResumeHint(out io.Writer, cmd string) {
	if out == nil || cmd == "" {
		return
	}
	_, _ = fmt.Fprintf(out, "\nResume this session: %s\n", cmd)
}
