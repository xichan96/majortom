package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/xichan96/majortom/internal/app/agent"
	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/lipgloss"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/x/ansi"
	"github.com/xichan96/majortom/tui/styles"
)

func TestRenderMessages(t *testing.T) {
	renderer := newMarkdownRenderer(100)
	msgs := []chatMessage{
		{Role: "system", Content: "欢迎"},
		{Role: "user", Content: "检查 web-01 磁盘"},
		{Role: "assistant", Content: "先看一下磁盘使用情况。"},
		{Role: "tool", ToolName: "Bash", ToolSummary: `Bash(command=df -h)`, ToolStatus: "success", Content: "exit_code: 0\nFilesystem Use%"},
		{Role: "tool", ToolName: "Bash", ToolSummary: `Bash(command=systemctl restart nginx)`, ToolStatus: "pending"},
		{Role: "error", Content: "模型接口返回 HTTP 500"},
	}
	out := renderMessages(msgs, 100, renderer, renderDotMatrixStyled(dotMatrixThinking, 0.4, stylesFromDefault(), false, 0), true)
	for _, want := range []string{"欢迎", "检查 web-01 磁盘", "Bash", "df -h", "Filesystem", "模型接口返回 HTTP 500"} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered output missing %q:\n%s", want, out)
		}
	}
	if strings.TrimSpace(out) == "" {
		t.Fatal("empty render")
	}
}

func TestWelcomeAndApprovalRender(t *testing.T) {
	st := stylesFromDefault()
	welcome := renderWelcomeBanner("anthropic/ali-dsflash · manual", "~/project/majortom (main)", 100, &st)
	stripped := ansi.Strip(welcome)
	for _, want := range []string{"majortom dev", "anthropic/ali-dsflash · manual", "~/project/majortom (main)", "▗█▖"} {
		if !strings.Contains(stripped, want) {
			t.Fatalf("welcome banner missing %q:\n%s", want, stripped)
		}
	}
	p := pendingApproval{req: agent.ApprovalRequest{
		Title:  "执行修改类命令",
		Device: "web-01",
		Detail: "命令: systemctl restart nginx",
	}, resp: make(chan agent.ApprovalDecision, 1)}
	out := renderApproval(p, 100, st)
	if !strings.Contains(out, "Approval required") || !strings.Contains(out, "systemctl restart nginx") || !strings.Contains(out, "1. Allow") || !strings.Contains(out, "›") {
		t.Fatalf("unexpected approval box:\n%s", out)
	}
}

func TestTUIApprover(t *testing.T) {
	ctx := context.Background()
	ch := make(chan approvalReq)
	ap := &tuiApprover{ch: ch}

	result := make(chan bool, 1)
	errCh := make(chan error, 1)
	go func() {
		ok, err := ap.Approve(ctx, agent.ApprovalRequest{Title: "执行", Device: "web-01"})
		if err != nil {
			errCh <- err
			return
		}
		result <- ok
	}()
	select {
	case ar := <-ch:
		if ar.req.Device != "web-01" {
			t.Fatalf("unexpected request: %+v", ar.req)
		}
		ar.resp <- agent.ApprovalDecision{Allowed: true, Scope: "once"}
	case <-time.After(time.Second):
		t.Fatal("approval request not delivered")
	}
	select {
	case ok := <-result:
		if !ok {
			t.Fatal("expected approved")
		}
	case err := <-errCh:
		t.Fatal(err)
	case <-time.After(time.Second):
		t.Fatal("approval result timeout")
	}

	// 取消上下文应返回错误
	cancelCtx, cancel := context.WithCancel(context.Background())
	ch2 := make(chan approvalReq)
	ap2 := &tuiApprover{ch: ch2}
	go cancel()
	cancel()
	if _, err := ap2.Approve(cancelCtx, agent.ApprovalRequest{Title: "x"}); err == nil {
		t.Fatal("expected context error")
	}

	// autoApprove 直接放行
	ap3 := &tuiApprover{ch: ch2, autoApprove: true}
	if ok, err := ap3.Approve(ctx, agent.ApprovalRequest{Title: "x"}); err != nil || !ok {
		t.Fatalf("auto approve failed: %v %v", ok, err)
	}
}

func TestNarrowRenderingFitsWidth(t *testing.T) {
	const width = 45
	st := stylesFromDefault()
	welcome := renderWelcomeBanner("anthropic/ali-dsflash · manual", "~/project/majortom (main)", width, &st)
	for _, ln := range strings.Split(welcome, "\n") {
		if w := lipgloss.Width(ln); w > width {
			t.Fatalf("welcome line exceeds %d columns (%d): %q", width, w, ln)
		}
	}
	if strings.Contains(welcome, "可随意切\n") || strings.Contains(welcome, "换\n") {
		t.Fatalf("narrow welcome wraps awkwardly:\n%s", welcome)
	}

	content := "| 日期 | 天气 | 温度 |\n|---|---|---|\n| 今天（周五） | 中雨 | 12~18℃ |\n"
	rendered := renderSingleMessage(chatMessage{Role: "assistant", Content: content}, width, newMarkdownRenderer(width), "", &st)
	out := wrapTerminalLines(rendered, width)
	for _, ln := range strings.Split(out, "\n") {
		if w := lipgloss.Width(ln); w > width {
			t.Fatalf("rendered line exceeds %d columns (%d): %q", width, w, ln)
		}
	}

	in := NewInput(DefaultSuggestions())
	setInputPlaceholder(&in, width)
	if in.TextInput.Placeholder != "" {
		t.Fatalf("unexpected placeholder: %q", in.TextInput.Placeholder)
	}
}

func TestRemoteResizeTriggersRepaint(t *testing.T) {
	m := newRemoteModel("http://127.0.0.1:1", "")
	m.width, m.height = 120, 30
	m.sized, m.ready, m.welcomed = true, true, true
	m.provider, m.model, m.mode = "anthropic", "ali-dsflash", "manual"
	m.cwd, m.branch = "/Users/tester/project/majortom", "main"
	m.transcript = []chatMessage{{Role: "user", Content: "你好"}}
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 45, Height: 34})
	if cmd == nil {
		t.Fatal("expected repaint command after width change")
	}
	if m.width != 45 {
		t.Fatalf("width = %d, want 45", m.width)
	}
	scrollback := m.renderScrollback()
	stripped := ansi.Strip(scrollback)
	for _, want := range []string{"majortom dev", "anthropic/ali-dsflash · manual", "/Users/tester/project/majortom"} {
		if !strings.Contains(stripped, want) {
			t.Fatalf("expected narrow welcome after resize to contain %q:\n%s", want, stripped)
		}
	}
	for _, ln := range strings.Split(scrollback, "\n") {
		if w := lipgloss.Width(ln); w > 45 {
			t.Fatalf("scrollback line exceeds 45 columns (%d): %q", w, ln)
		}
	}
}

func TestMarkdownHeadingsRenderClean(t *testing.T) {
	st := stylesFromDefault()
	content := "# 一级标题\n\n正文段落。\n\n## 二级标题\n\n### 三级标题\n\n| A | B |\n|---|---|\n| 1 | 2 |\n"
	rendered := renderSingleMessage(chatMessage{Role: "assistant", Content: content}, 80, newMarkdownRenderer(80), "", &st)
	plain := ansi.Strip(rendered)
	for _, want := range []string{"一级标题", "二级标题", "三级标题", "正文段落。"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("missing heading/text %q in:\n%s", want, plain)
		}
	}
	for _, bad := range []string{"# 一级标题", "## 二级标题", "### 三级标题"} {
		if strings.Contains(plain, bad) {
			t.Fatalf("markdown marker leaked into rendered output: %q\n%s", bad, plain)
		}
	}
	for i, ln := range strings.Split(rendered, "\n") {
		if ln != trimTrailingSpacesANSI(ln) {
			t.Fatalf("line %d has trailing spaces: %q", i, ln)
		}
	}
}

func TestRemoteClearWipesTranscript(t *testing.T) {
	m := newRemoteModel("http://127.0.0.1:1", "s1")
	m.width, m.height = 80, 24
	m.sized, m.ready, m.welcomed = true, true, true
	m.transcript = []chatMessage{{Role: "user", Content: "旧内容"}}
	_, cmd := m.Update(remoteMsg{"type": "event", "kind": "cleared"})
	if cmd != nil {
		t.Fatal("cleared event should wait for repaint")
	}
	if len(m.transcript) != 0 || m.welcomed || !m.needsClear || !m.skipPrint {
		t.Fatalf("unexpected state after cleared: %+v", m)
	}
	_, cmd = m.Update(remoteMsg{"type": "message", "role": "system", "content": "已清空当前对话上下文"})
	if cmd != nil {
		t.Fatal("message during clear should be queued for repaint")
	}
	if len(m.transcript) != 1 {
		t.Fatalf("transcript len = %d, want 1", len(m.transcript))
	}
	_, cmd = m.Update(remoteMsg{"type": "ready", "session_id": "s1", "provider": "p", "model": "m", "role": "ops", "approval_mode": "manual"})
	if cmd == nil {
		t.Fatal("expected clear+repaint command on ready")
	}
	if !m.welcomed || m.needsClear || m.skipPrint {
		t.Fatalf("unexpected state after ready: %+v", m)
	}
	scrollback := m.renderScrollback()
	if strings.Contains(scrollback, "旧内容") || !strings.Contains(scrollback, "已清空当前对话上下文") {
		t.Fatalf("unexpected scrollback after clear:\n%s", scrollback)
	}
}

func TestRemoteReadyPopulatesSkillSuggestions(t *testing.T) {
	m := newRemoteModel("http://127.0.0.1:1", "s1")
	m.width, m.height = 80, 24
	m.sized = true
	_, _ = m.Update(remoteMsg{
		"type": "ready", "session_id": "s1", "provider": "p", "model": "m",
		"role": "ops", "approval_mode": "manual",
		"skills": []any{map[string]any{"name": "git-commit", "description": "提交规范"}},
		"roles":  []any{map[string]any{"name": "ops", "description": "运维"}},
	})
	foundSkill, foundRole := false, false
	for _, s := range m.input.Suggestions {
		if s.Command == "/git-commit" && s.Description == "提交规范" {
			foundSkill = true
		}
		if s.Command == "@ops" {
			foundRole = true
		}
	}
	if !foundSkill || !foundRole {
		t.Fatalf("skills/roles missing from suggestions: %+v", m.input.Suggestions)
	}
}

func TestFuzzySuggestionFilter(t *testing.T) {
	sugs := buildSuggestions([]agent.Skill{
		{Name: "git-commit", Description: "提交规范"},
		{Name: "deploy-ops", Description: "部署"},
	}, []agent.Role{{Name: "ops", Description: "运维"}})
	got := FilterSuggestions(sugs, "/gc")
	if len(got) == 0 || got[0].Command != "/git-commit" {
		t.Fatalf("expected /gc to fuzzy match /git-commit, got %+v", got)
	}
	got = FilterSuggestions(sugs, "@op")
	if len(got) == 0 || got[0].Command != "@ops" {
		t.Fatalf("expected @op to match @ops, got %+v", got)
	}
}

func TestSessionPickerSearch(t *testing.T) {
	p := &sessionPicker{sessions: []agent.SessionMeta{
		{ID: "s1", Preview: "检查 web-01 磁盘", Turns: 2},
		{ID: "s2", Preview: "部署 nginx 配置", Turns: 4},
		{ID: "s3", Preview: "查看日志", Turns: 1},
	}, query: "nginx"}
	if vis := p.visible(); len(vis) != 1 || vis[0].ID != "s2" {
		t.Fatalf("unexpected filtered sessions: %+v", vis)
	}
	out := renderSessionPicker(*p, 50, stylesFromDefault())
	if !strings.Contains(out, "filter") || !strings.Contains(out, "部署 nginx") {
		t.Fatalf("picker output missing query or item:\n%s", out)
	}
	p.query = "s3"
	if sel, ok := p.selectedSession(); !ok || sel.ID != "s3" {
		t.Fatalf("unexpected fuzzy selection: %+v %v", sel, ok)
	}
	for _, ln := range strings.Split(out, "\n") {
		if lipgloss.Width(ln) > 50 {
			t.Fatalf("picker line exceeds width: %q", ln)
		}
	}
}

func TestShortcutOverlayAndInputAreaNarrow(t *testing.T) {
	out := renderShortcutOverlay(45, stylesFromDefault())
	for _, want := range []string{"enter", "ctrl+o", "shift+tab"} {
		if !strings.Contains(out, want) {
			t.Fatalf("shortcut overlay missing %q:\n%s", want, out)
		}
	}
	for _, ln := range strings.Split(out, "\n") {
		if lipgloss.Width(ln) > 45 {
			t.Fatalf("shortcut overlay line exceeds 45: %q", ln)
		}
	}

	spin := renderDotMatrixStyled(dotMatrixThinking, 0.4, stylesFromDefault(), false, 0)
	in := RenderInputArea(InputAreaOptions{
		Width: 45, InputView: "  › hello",
		Provider: "openai", Model: "doubao", Role: "ops", ApprovalMode: "manual",
		Cwd: "/Users/tester/project/majortom", Branch: "main", DataDir: "/Users/tester/.majortom",
		Working: true, Spinner: spin, StatusText: "运行 Bash(git status)", Elapsed: 3 * time.Second,
		PromptTokens: 12345, CompletionTokens: 3456, ContextTokens: 12000, ContextWindow: 32000,
	}, stylesFromDefault())
	for _, want := range []string{spin, "运行", "3s", "@ops", "openai/doubao", "manual"} {
		if !strings.Contains(in, want) {
			t.Fatalf("input area missing %q:\n%s", want, in)
		}
	}
	if strings.Contains(in, "majortom (main)") {
		t.Fatalf("cwd path should not be shown in input area:\n%s", in)
	}
	for _, ln := range strings.Split(in, "\n") {
		if lipgloss.Width(ln) > 45 {
			t.Fatalf("input area line exceeds 45 (%d): %q", lipgloss.Width(ln), ln)
		}
	}

	wide := RenderInputArea(InputAreaOptions{
		Width: 90, InputView: "  › hello",
		Provider: "openai", Model: "doubao", Role: "ops", ApprovalMode: "auto",
		PromptTokens: 12345, CompletionTokens: 3456, ContextTokens: 12000, ContextWindow: 32000,
	}, stylesFromDefault())
	if !strings.Contains(wide, "ctx 38%") || !strings.Contains(wide, "shift+tab") {
		t.Fatalf("wide footer missing context/status:\n%s", wide)
	}
}

func TestThemeSwitch(t *testing.T) {
	t.Cleanup(func() { _ = applyTheme("tokyo") })
	if err := applyTheme("light"); err != nil {
		t.Fatal(err)
	}
	if styles.ThemeName() != "light" {
		t.Fatalf("theme = %q, want light", styles.ThemeName())
	}
	if err := applyTheme("no-such-theme"); err == nil {
		t.Fatal("expected error for unknown theme")
	}
}

func TestToolOutputExpandToggle(t *testing.T) {
	st := stylesFromDefault()
	var lines []string
	for i := 1; i <= 15; i++ {
		lines = append(lines, fmt.Sprintf("line-%02d", i))
	}
	msg := chatMessage{Role: "tool", ToolName: "Bash", ToolSummary: "Bash(cmd)", Content: strings.Join(lines, "\n"), ToolStatus: "success"}
	collapsed := renderToolMessage(msg, 80, "", &st)
	if !strings.Contains(collapsed, "ctrl+o expand") || strings.Contains(collapsed, "line-15") {
		t.Fatalf("collapsed tool output unexpected:\n%s", collapsed)
	}
	msg.Expanded = true
	expanded := renderToolMessage(msg, 80, "", &st)
	if strings.Contains(expanded, "ctrl+o expand") || !strings.Contains(expanded, "line-15") {
		t.Fatalf("expanded tool output unexpected:\n%s", expanded)
	}
	if collapsed == expanded {
		t.Fatal("cache key must include Expanded")
	}
}

func TestRemoteReadyModelCatalogAndPickerRender(t *testing.T) {
	m := newRemoteModel("http://127.0.0.1:1", "s1")
	m.width, m.height = 80, 24
	m.sized = true
	_, _ = m.Update(remoteMsg{
		"type": "ready", "session_id": "s1", "provider": "openai", "model": "gpt-4o",
		"role": "ops", "approval_mode": "manual", "reasoning": "high", "cost_usd": 0.0123,
		"context_tokens": float64(64000), "context_window": float64(128000),
		"models": []any{map[string]any{"provider": "openai", "id": "gpt-4o", "context_window": float64(128000), "reasoning": true}},
	})
	if len(m.models) != 1 || m.reasoning != "high" || m.costUSD <= 0 {
		t.Fatalf("ready metadata not parsed: models=%+v reasoning=%q cost=%v", m.models, m.reasoning, m.costUSD)
	}
	p := &modelPicker{models: m.models, currentProvider: m.provider, currentModel: m.model}
	out := renderModelPicker(*p, 60, stylesFromDefault())
	if !strings.Contains(out, "Select model") || !strings.Contains(out, "gpt-4o") || !strings.Contains(out, "[current]") {
		t.Fatalf("model picker render unexpected:\n%s", out)
	}
	for _, ln := range strings.Split(out, "\n") {
		if lipgloss.Width(ln) > 60 {
			t.Fatalf("model picker line exceeds 60: %q", ln)
		}
	}
}

func TestPlanAndAgentsPanelsRender(t *testing.T) {
	st := stylesFromDefault()
	goal := agent.GoalState{
		Goal: "修复 nginx 502", Status: "awaiting_approval",
		Steps:       []agent.PlanStep{{ID: "s1", Title: "检查错误日志", Status: "completed"}, {ID: "s2", Title: "修复 upstream", Status: "pending"}},
		Constraints: []string{"不能中断流量"},
	}
	out := renderPlanPanel(goal, 45, st)
	for _, want := range []string{"修复 nginx 502", "awaiting_approval", "检查错误日志", "/plan approve"} {
		if !strings.Contains(out, want) {
			t.Fatalf("plan panel missing %q:\n%s", want, out)
		}
	}
	for _, ln := range strings.Split(out, "\n") {
		if lipgloss.Width(ln) > 45 {
			t.Fatalf("plan panel line exceeds 45: %q", ln)
		}
	}
	tasks := []agent.SubagentInfo{
		{TaskID: "sa_1", TaskName: "检查日志", Agent: "general", Status: "running", Progress: "运行 Read(a.go)", StartedAtMS: time.Now().Add(-2 * time.Second).UnixMilli(), Output: "进行中"},
		{TaskID: "sa_2", TaskName: "总结", Agent: "general", Status: "completed", DurationMS: 1500, Output: "结论：正常"},
	}
	panel := renderAgentsPanel(tasks, 0, true, 45, st)
	for _, want := range []string{"Subagent tasks", "sa_1", "检查日志", "1 running", "Read(a.go)"} {
		if !strings.Contains(panel, want) {
			t.Fatalf("agents panel missing %q:\n%s", want, panel)
		}
	}
	for _, ln := range strings.Split(panel, "\n") {
		if lipgloss.Width(ln) > 45 {
			t.Fatalf("agents panel line exceeds 45: %q", ln)
		}
	}
}

func TestShellModeRender(t *testing.T) {
	st := stylesFromDefault()
	cmdLine := renderSingleMessage(chatMessage{Role: "shell", Content: "echo hello"}, 45, nil, "", &st)
	if !strings.Contains(cmdLine, "!") || !strings.Contains(cmdLine, "echo hello") || lipgloss.Width(cmdLine) > 45 {
		t.Fatalf("unexpected shell command render: %q", cmdLine)
	}
	out := renderSingleMessage(chatMessage{Role: "shell_result", Content: "hello\nworld"}, 45, nil, "", &st)
	if !strings.Contains(out, "hello") || !strings.Contains(out, "│") {
		t.Fatalf("unexpected shell result render:\n%s", out)
	}
	for _, ln := range strings.Split(out, "\n") {
		if lipgloss.Width(ln) > 45 {
			t.Fatalf("shell result line exceeds 45: %q", ln)
		}
	}
}

func TestDefaultSuggestionsIncludeInit(t *testing.T) {
	for _, s := range DefaultSuggestions() {
		if s.Command == "/init" {
			return
		}
	}
	t.Fatal("/init missing from default suggestions")
}

func TestApprovalPolicyCollapsedByDefault(t *testing.T) {
	st := stylesFromDefault()
	detail := "command: cd /repo && git status\nworking directory: /repo\n\npolicy decision: prompt\n  · rule git-readonly (allow): git 只读命令\n  · rule read-only-commands (allow): 只读命令，不执行外部代码\n  · rule code-interpreters (prompt): 解释器可以执行任意代码\n  · reason: 没有匹配的规则，按最严兜底要求审批：cd"
	req := agent.ApprovalRequest{Title: "在本机执行命令", Device: "local", Detail: detail, AllowRemember: true}
	collapsed := renderApproval(pendingApproval{req: req}, 100, st)
	if !strings.Contains(collapsed, "3 rules matched") {
		t.Fatalf("expected compact policy summary:\n%s", collapsed)
	}
	if strings.Contains(collapsed, "rule git-readonly") {
		t.Fatalf("policy details should be collapsed by default:\n%s", collapsed)
	}
	if !strings.Contains(collapsed, "git status") {
		t.Fatalf("command should be visible:\n%s", collapsed)
	}
	expanded := renderApproval(pendingApproval{req: req, showDetail: true}, 100, st)
	if !strings.Contains(expanded, "rule git-readonly") {
		t.Fatalf("expanded approval should show policy rules:\n%s", expanded)
	}
}

func TestToolMessageReformatsRawJSON(t *testing.T) {
	st := stylesFromDefault()
	msg := chatMessage{
		Role: "tool", ToolName: "Bash", ToolSummary: "Bash(command=git status)",
		Content: `{"stderr":"","stdout":"hello\nworld","exit_code":0}`, ToolStatus: "success",
	}
	out := renderToolMessage(msg, 100, "", &st)
	if strings.Contains(out, `"stdout"`) || !strings.Contains(out, "stdout:") {
		t.Fatalf("raw JSON should be reformatted:\n%s", out)
	}
}

func TestToolMessageSyntaxHighlight(t *testing.T) {
	st := stylesFromDefault()
	// Read 工具：行号 + Go 代码
	readMsg := chatMessage{
		Role: "tool", ToolName: "Read", ToolSummary: "Read(file_path=/tmp/main.go)",
		Content: "1\tpackage main\n2\t\n3\tfunc main() {\n4\t\t// comment\n5\t\tx := 1\n6\t}", ToolStatus: "success",
	}
	out := renderToolMessage(readMsg, 100, "", &st)
	if !strings.Contains(out, "\x1b[") {
		t.Fatalf("expected ANSI syntax highlight in Read output:\n%q", out)
	}
	if !strings.Contains(out, "package") || !strings.Contains(out, "main") {
		t.Fatalf("highlighted Read output lost content:\n%s", out)
	}
	// Bash 工具 stdout 区块中的 Go 代码
	bashMsg := chatMessage{
		Role: "tool", ToolName: "Bash", ToolSummary: "Bash(command=sed -n '1,20p' main.go)",
		Content:    "command: cd /repo && sed -n '1,20p' main.go\nstdout:\n  package main\n  \n  func main() {\n  \t// hi\n  }\nexit_code: 0",
		ToolStatus: "success",
	}
	bashOut := renderToolMessage(bashMsg, 100, "", &st)
	if !strings.Contains(bashOut, "\x1b[38;5;") {
		t.Fatalf("expected ANSI syntax highlight in Bash stdout:\n%q", bashOut)
	}
}

func TestToolMessagePlainLogNotHighlighted(t *testing.T) {
	st := stylesFromDefault()
	msg := chatMessage{
		Role: "tool", ToolName: "Bash", ToolSummary: "Bash(command=echo hello)",
		Content: "command: echo hello\nstdout:\n  hello world\nexit_code: 0", ToolStatus: "success",
	}
	out := renderToolMessage(msg, 100, "", &st)
	if strings.Contains(out, "\x1b[38;5;") {
		t.Fatalf("plain log output should not be syntax highlighted:\n%q", out)
	}
}

func TestToolBlockIndentationAndWordWrap(t *testing.T) {
	st := stylesFromDefault()
	cmd := "cd /repo && git status --short | sort | uniq -c && echo done && grep -E 'name' frontend/package.json"
	msg := chatMessage{
		Role: "tool", ToolName: "Bash", ToolSummary: "Bash(command=" + cmd + ")",
		Content: "command: " + cmd + "\nstdout:\n  ok\nexit_code: 0", ToolStatus: "success",
	}
	const width = 60
	out := renderToolMessage(msg, width, "", &st)
	lines := strings.Split(ansi.Strip(out), "\n")
	if len(lines) < 2 {
		t.Fatalf("expected header and body lines:\n%s", out)
	}
	if !strings.HasPrefix(lines[0], "  ● Bash(") {
		t.Fatalf("header should have a single space after the icon: %q", lines[0])
	}
	headerNameCol := lipgloss.Width(strings.SplitN(lines[0], "Bash", 2)[0])
	bodyCol := lipgloss.Width(strings.SplitN(lines[1], "command:", 2)[0])
	if headerNameCol != bodyCol {
		t.Fatalf("tool name column %d must align with body content column %d:\n%s", headerNameCol, bodyCol, out)
	}
	for _, ln := range lines {
		if lipgloss.Width(ln) > width {
			t.Fatalf("line exceeds width %d (%d): %q", width, lipgloss.Width(ln), ln)
		}
	}
	// Long content should wrap on word boundaries instead of splitting tokens like "fro"/"ntend".
	if !strings.Contains(strings.Join(lines, "\n"), "frontend/package.json") {
		t.Fatalf("word should not be split across wrapped lines:\n%s", out)
	}
}

func TestToolCallFlushesStreamingText(t *testing.T) {
	m := &model{styles: stylesFromDefault(), width: 100}
	// 一次完整的「流式文本 -> 工具调用 -> 工具结果」迭代，文本必须排在工具卡片前
	m.handleOpEvent(agent.Event{Type: "assistant_delta", Content: "先制定计划。"})
	m.handleOpEvent(agent.Event{Type: "assistant", Content: "先制定计划。"})
	m.handleOpEvent(agent.Event{Type: "tool_call", ToolName: "Bash", Summary: "Bash(command=ls)"})
	m.handleOpEvent(agent.Event{Type: "tool_result", ToolName: "Bash", Summary: "Bash(command=ls)", Content: "ok"})

	if m.streamText.Len() != 0 {
		t.Fatalf("streamText should be cleared after tool call, got %q", m.streamText.String())
	}
	if len(m.messages) != 2 || m.messages[0].Role != "assistant" || m.messages[1].Role != "tool" {
		t.Fatalf("expected [assistant tool], got %+v", m.messages)
	}
}

func TestToolCallFlushesStreamingTextFallback(t *testing.T) {
	m := &model{styles: stylesFromDefault(), width: 100}
	// 即使事件流没有在 tool_call 前补发 assistant 分段，TUI 也要把流式文本固化到工具卡片之前
	m.handleOpEvent(agent.Event{Type: "assistant_delta", Content: "第一段。"})
	m.handleOpEvent(agent.Event{Type: "tool_call", ToolName: "Bash", Summary: "Bash(command=ls)"})
	m.handleOpEvent(agent.Event{Type: "tool_result", ToolName: "Bash", Summary: "Bash(command=ls)", Content: "ok"})
	m.handleOpEvent(agent.Event{Type: "assistant_delta", Content: "第二段。"})
	m.handleOpEvent(agent.Event{Type: "tool_call", ToolName: "Bash", Summary: "Bash(command=pwd)"})
	m.handleOpEvent(agent.Event{Type: "tool_result", ToolName: "Bash", Summary: "Bash(command=pwd)", Content: "ok"})

	if m.streamText.Len() != 0 {
		t.Fatalf("streamText should be cleared, got %q", m.streamText.String())
	}
	var roles []string
	for _, msg := range m.messages {
		roles = append(roles, msg.Role)
	}
	if got, want := strings.Join(roles, ","), "assistant,tool,assistant,tool"; got != want {
		t.Fatalf("message order = %s, want %s (%+v)", got, want, m.messages)
	}
	if m.messages[0].Content != "第一段。" || m.messages[2].Content != "第二段。" {
		t.Fatalf("unexpected segment contents: %+v", m.messages)
	}
}

func TestQuestionPanelArrowSelection(t *testing.T) {
	newModel := func(q agent.QuestionItem) (*model, chan map[string]string) {
		resp := make(chan map[string]string, 1)
		m := &model{
			styles: stylesFromDefault(),
			width:  100,
			input:  NewInput(DefaultSuggestions()),
			pendingQ: &pendingQuestionState{
				req:     agent.QuestionRequest{Questions: []agent.QuestionItem{q}},
				answers: map[string]string{},
				resp:    resp,
			},
		}
		return m, resp
	}

	q := agent.QuestionItem{ID: "q1", Question: "Choose one", Options: []agent.QuestionOption{
		{Label: "alpha"}, {Label: "beta"}, {Label: "gamma"},
	}}
	m, resp := newModel(q)
	if _, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyDown}); m.pendingQ.selected != 1 {
		t.Fatalf("down should move selection to 1, got %d", m.pendingQ.selected)
	}
	if _, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyUp}); m.pendingQ.selected != 0 {
		t.Fatalf("up should move selection back to 0, got %d", m.pendingQ.selected)
	}
	if _, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyUp}); m.pendingQ.selected != 2 {
		t.Fatalf("up should wrap to last option, got %d", m.pendingQ.selected)
	}
	if _, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyEnter}); m.pendingQ != nil {
		t.Fatal("enter should answer and close question panel")
	}
	if got := (<-resp)["q1"]; got != "gamma" {
		t.Fatalf("answer = %q, want gamma", got)
	}

	// 多选：上下选择 + 空格勾选 + 回车确认
	mq := agent.QuestionItem{ID: "q2", Question: "Choose many", MultiSelect: true, Options: []agent.QuestionOption{
		{Label: "alpha"}, {Label: "beta"}, {Label: "gamma"},
	}}
	m2, resp2 := newModel(mq)
	_, _ = m2.handleKey(tea.KeyMsg{Type: tea.KeySpace})
	_, _ = m2.handleKey(tea.KeyMsg{Type: tea.KeyDown})
	_, _ = m2.handleKey(tea.KeyMsg{Type: tea.KeySpace})
	_, _ = m2.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	if got := (<-resp2)["q2"]; got != "alpha, beta" {
		t.Fatalf("multi-select answer = %q, want \"alpha, beta\"", got)
	}
}

func TestQuestionPanelRendersSelectedMarker(t *testing.T) {
	st := stylesFromDefault()
	p := pendingQuestionState{
		req: agent.QuestionRequest{Questions: []agent.QuestionItem{{
			ID: "q1", Question: "Pick", Options: []agent.QuestionOption{{Label: "alpha"}, {Label: "beta"}},
		}}},
		selected: 1,
	}
	out := ansi.Strip(renderQuestionPanel(p, 80, st))
	if !strings.Contains(out, "› 2) beta") {
		t.Fatalf("selected option should have a marker:\n%s", out)
	}
	if !strings.Contains(out, "↑/↓ select · enter confirm") {
		t.Fatalf("hint should mention arrow selection:\n%s", out)
	}
}

// termDisplayWidth expands tabs the way a real terminal does (tabstop 8) and
// returns the resulting cell width, so tests can catch width drift between the
// TUI's own measurement and the terminal's rendering.
func termDisplayWidth(s string) int {
	col := 0
	for _, r := range s {
		if r == '\t' {
			col += 8 - col%8
			continue
		}
		col += ansi.StringWidth(string(r))
	}
	return col
}

func TestToolMessageTabsExpandedBeforeWrap(t *testing.T) {
	st := stylesFromDefault()
	content := strings.Join([]string{
		"22\tfunc TestServerChatAndT(t *testing.T) {",
		"23\t\tllm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {",
		"24\t\t\tt.Logf(\"LLM request %s\", r.URL.Path)",
		"25\t\t\tb, _ := json.Marshal(map[string]any{\"choices\": []any{map[string]any{\"delta\": map[string]any{\"content\": \"hello from server\"}}}})",
		"26\t\t\tw.Header().Set(\"Content-Type\", \"text/event-stream\")",
		"27\t\t\t_, _ = w.Write([]byte(\"data: \" + string(b) + \"\\n\\ndata: [DONE]\\n\\n\"))",
		"28\t\t})",
		"29\t\tdefer llm.Close()",
	}, "\n")
	msg := chatMessage{
		Role: "tool", ToolName: "Read",
		ToolSummary: "Read(file_path=cmd/server/router/router_test.go)",
		Content:     content, ToolStatus: "success",
	}
	for _, width := range []int{60, 80, 100, 120, 140} {
		out := wrapTerminalLines(renderToolMessage(msg, width, "", &st), width)
		plain := ansi.Strip(out)
		if strings.Contains(plain, "\t") {
			t.Fatalf("width=%d: rendered output still contains raw tabs:\n%q", width, plain)
		}
		for _, ln := range strings.Split(plain, "\n") {
			if w := ansi.StringWidth(ln); w > width {
				t.Fatalf("width=%d: ansi width %d exceeds width: %q", width, w, ln)
			}
			if w := termDisplayWidth(ln); w > width {
				t.Fatalf("width=%d: terminal width %d exceeds width: %q", width, w, ln)
			}
		}
	}
}

func TestToolMessageTabIndentIsConsistent(t *testing.T) {
	st := stylesFromDefault()
	msg := chatMessage{
		Role: "tool", ToolName: "Read",
		ToolSummary: "Read(file_path=/tmp/main.go)",
		Content:     "1\tpackage main\n2\t\n3\tfunc main() {\n4\t\tx := 1\n5\t}",
		ToolStatus:  "success",
	}
	out := ansi.Strip(renderToolMessage(msg, 100, "", &st))
	lines := strings.Split(out, "\n")
	if len(lines) < 2 {
		t.Fatalf("expected header + body:\n%s", out)
	}
	colOf := func(substr string) int {
		for _, ln := range lines[1:] {
			if idx := strings.Index(ln, substr); idx >= 0 {
				return ansi.StringWidth(ln[:idx])
			}
		}
		return -1
	}
	base := colOf("package")
	if base < 0 {
		t.Fatalf("package line not found:\n%s", out)
	}
	// Same depth → same column; one tab deeper → exactly tabStop columns more.
	if got := colOf("func main"); got != base {
		t.Fatalf("top-level func col = %d, want %d:\n%s", got, base, out)
	}
	if got := colOf("x := 1"); got != base+tabStop {
		t.Fatalf("indented line col = %d, want %d (base %d + tabStop %d):\n%s", got, base+tabStop, base, tabStop, out)
	}
	if got := colOf("}"); got != base {
		t.Fatalf("closing brace col = %d, want %d:\n%s", got, base, out)
	}
}

func TestToolMessageWideLineNumbersAlign(t *testing.T) {
	st := stylesFromDefault()
	msg := chatMessage{
		Role: "tool", ToolName: "Read",
		ToolSummary: "Read(file_path=/tmp/main.go)",
		Content:     "8\tpackage main\n9\tfunc a() {}\n10\tfunc b() {}\n100\tfunc c() {}",
		ToolStatus:  "success",
	}
	out := ansi.Strip(renderToolMessage(msg, 100, "", &st))
	cols := map[int]bool{}
	for _, ln := range strings.Split(out, "\n")[1:] {
		for _, tok := range []string{"package", "func"} {
			if idx := strings.Index(ln, tok); idx >= 0 {
				cols[ansi.StringWidth(ln[:idx])] = true
				break
			}
		}
	}
	if len(cols) != 1 {
		t.Fatalf("line numbers of different digit widths should right-align, got columns %v:\n%s", cols, out)
	}
}

func TestWrapTerminalLinesExpandsTabs(t *testing.T) {
	out := wrapTerminalLines("ab\tcd\tEFGH\tijkl", 20)
	if strings.Contains(out, "\t") {
		t.Fatalf("wrapTerminalLines should expand tabs: %q", out)
	}
	for _, ln := range strings.Split(out, "\n") {
		if termDisplayWidth(ln) > 20 {
			t.Fatalf("terminal width exceeds limit: %q", ln)
		}
	}
}

// TestThinkingDeltaStaysOutOfTranscript proves thinking is collapsed into a
// one-line hint in the dynamic area and never enters the assistant body or the
// scrollback transcript.
func TestThinkingDeltaStaysOutOfTranscript(t *testing.T) {
	m := &model{styles: stylesFromDefault(), width: 100}
	m.handleOpEvent(agent.Event{Type: "thinking_delta", Content: "先看 cortex 的 pipeline"})
	m.handleOpEvent(agent.Event{Type: "thinking_delta", Content: "\n再确认 spillFactor"})

	if m.streamText.Len() != 0 {
		t.Fatalf("thinking leaked into streamText: %q", m.streamText.String())
	}
	if len(m.messages) != 0 {
		t.Fatalf("thinking must not be committed to the transcript: %+v", m.messages)
	}
	hint := renderThinkingHint(m.thinkingText.String(), m.width, &m.styles)
	if !strings.Contains(hint, "thinking") || !strings.Contains(hint, "spillFactor") {
		t.Fatalf("hint should show the last thinking line, got %q", hint)
	}
	if strings.Contains(hint, "\n") {
		t.Fatalf("hint must stay on one line, got %q", hint)
	}

	// The final assistant message clears the hint.
	m.handleOpEvent(agent.Event{Type: "assistant", Content: "done"})
	if m.thinkingText.Len() != 0 {
		t.Fatalf("thinkingText should be reset after the assistant message, got %q", m.thinkingText.String())
	}
}
