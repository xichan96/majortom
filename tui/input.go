package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbles/textarea"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/lipgloss"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/x/ansi"
	"github.com/xichan96/majortom/tui/styles"
)

// Suggestion 是 `/` 命令候选项（内置命令或技能）。
type Suggestion struct {
	Command     string
	Description string
}

// InputModel 是底部多行输入框。
type InputModel struct {
	TextInput           textarea.Model
	ShowSuggestions     bool
	SuggestionIdx       int
	Suggestions         []Suggestion
	FilteredSuggestions []Suggestion
}

// DefaultSuggestions 返回交互模式内置命令。
func DefaultSuggestions() []Suggestion {
	return []Suggestion{
		{Command: "/help", Description: "Show help"},
		{Command: "/model", Description: "[name] view or switch model"},
		{Command: "/provider", Description: "[name] view or switch provider"},
		{Command: "/setup", Description: "configure the LLM interactively (provider / base_url / model / api_key)"},
		{Command: "/key", Description: "[api_key] view or set the API key"},
		{Command: "/baseurl", Description: "[url] view or set the provider base URL"},
		{Command: "/tools", Description: "List available tools"},
		{Command: "/policy", Description: "View approval policy & rules"},
		{Command: "/rules", Description: "View loaded global/project rules & trust status"},
		{Command: "/init", Description: "Analyze project and create/update rules (.mjt/AGENTS.md)"},
		{Command: "/trust", Description: "[on|off] trust/untrust current project rules"},
		{Command: "/cd", Description: "[dir] show or switch the working directory"},
		{Command: "/permission", Description: "[readonly|ask|auto|full] view or switch permission profile"},
		{Command: "/reasoning", Description: "[off|low|medium|high|xhigh] reasoning effort"},
		{Command: "/mode", Description: "[manual|auto] view or switch approval mode"},
		{Command: "/compact", Description: "[focus] manually compact conversation history"},
		{Command: "/summary", Description: "[clear] show or drop the compaction summary"},
		{Command: "/plan", Description: "[status|show|on|off|approve|cancel] plan mode & goals"},
		{Command: "/agents", Description: "Open subagent tasks panel (↑/↓ select · c cancel)"},
		{Command: "/tasks", Description: "Open background tasks panel (↑/↓ select · c cancel)"},
		{Command: "/theme", Description: "[tokyo|amber|light] switch theme"},
		{Command: "/mouse", Description: "[on|off] toggle mouse capture (off allows native copy)"},
		{Command: "/config", Description: "View current config (keys masked)"},
		{Command: "/usage", Description: "View cumulative token usage"},
		{Command: "/attach", Description: "<image path> attach image (or drag file / Ctrl+V paste)"},
		{Command: "/detach", Description: "[all] remove pending image attachment(s)"},
		{Command: "/resume", Description: "[index|session id] resume a session"},
		{Command: "/roles", Description: "List available roles"},
		{Command: "/role", Description: "[name] view or switch current role"},
		{Command: "/copy", Description: "Copy last assistant reply to clipboard"},
		{Command: "/clear", Description: "Clear current conversation context"},
		{Command: "/notes", Description: "List saved runbooks/notes"},
		{Command: "/skills", Description: "List available skills"},
		{Command: "/extensions", Description: "List installed extensions and their tools"},
		{Command: "/exit", Description: "Exit"},
	}
}

// setInputPlaceholder 保持输入框无占位文案。
func setInputPlaceholder(m *InputModel, width int) {
	_ = width
	m.TextInput.Placeholder = ""
}

// NewInput 创建输入组件。
func NewInput(suggestions []Suggestion) InputModel {
	ti := textarea.New()
	ti.Placeholder = ""
	ti.Prompt = "› "
	ti.Focus()
	ti.CharLimit = 4000
	ti.SetWidth(50)
	ti.SetHeight(1)
	ti.ShowLineNumbers = false
	return InputModel{TextInput: ti, Suggestions: suggestions}
}

func (m InputModel) Init() tea.Cmd { return textarea.Blink }

// applyTextareaStyles 把全局配色应用到输入框。
func applyTextareaStyles(m *InputModel, s styles.Styles) {
	ti := &m.TextInput
	ti.FocusedStyle.Base = s.TextArea.Base
	ti.FocusedStyle.Text = s.TextArea.Text
	ti.FocusedStyle.Prompt = s.TextArea.Prompt
	ti.FocusedStyle.Placeholder = s.TextArea.Placeholder
	ti.FocusedStyle.CursorLine = s.TextArea.CursorLine
	ti.FocusedStyle.CursorLineNumber = s.TextArea.CursorLineNumber
	ti.FocusedStyle.LineNumber = s.TextArea.LineNumber
	ti.FocusedStyle.EndOfBuffer = s.TextArea.CursorLine
	ti.BlurredStyle.Base = s.TextArea.Base
	ti.BlurredStyle.Text = s.TextArea.Text
	ti.BlurredStyle.Prompt = s.TextArea.Prompt
	ti.BlurredStyle.Placeholder = s.TextArea.Placeholder
	ti.BlurredStyle.CursorLine = s.TextArea.CursorLine
	ti.BlurredStyle.CursorLineNumber = s.TextArea.LineNumber
	ti.BlurredStyle.LineNumber = s.TextArea.LineNumber
	ti.BlurredStyle.EndOfBuffer = s.TextArea.CursorLine
	ti.Cursor.Style = s.TextArea.Cursor
	// NewInput 返回的是 struct 值拷贝，textarea 内部的 style 指针仍指向拷贝前的
	// FocusedStyle（带 AdaptiveColor 默认样式）。重新 Focus 一次让它指向新拷贝，
	// 否则渲染占位符时会触发 lipgloss 向终端查询背景色。
	ti.Focus()
}

func (m InputModel) Update(msg tea.Msg) (InputModel, tea.Cmd) {
	var cmd tea.Cmd
	if key, ok := msg.(tea.KeyMsg); ok {
		switch key.Type {
		case tea.KeyTab, tea.KeyEnter:
			if m.ShowSuggestions && len(m.FilteredSuggestions) > 0 {
				m.TextInput.SetValue(m.FilteredSuggestions[m.SuggestionIdx].Command)
				m.ShowSuggestions = false
				return m, nil
			}
		case tea.KeyUp:
			if m.ShowSuggestions && len(m.FilteredSuggestions) > 0 {
				m.SuggestionIdx--
				if m.SuggestionIdx < 0 {
					m.SuggestionIdx = len(m.FilteredSuggestions) - 1
				}
				return m, nil
			}
		case tea.KeyDown:
			if m.ShowSuggestions && len(m.FilteredSuggestions) > 0 {
				m.SuggestionIdx++
				if m.SuggestionIdx >= len(m.FilteredSuggestions) {
					m.SuggestionIdx = 0
				}
				return m, nil
			}
		case tea.KeyEsc:
			if m.ShowSuggestions {
				m.ShowSuggestions = false
				return m, nil
			}
		}
	}

	m.TextInput, cmd = m.TextInput.Update(msg)
	m.syncHeight()

	v := strings.TrimSpace(m.TextInput.Value())
	if strings.HasPrefix(v, "/") || strings.HasPrefix(v, "@") {
		filtered := FilterSuggestions(m.Suggestions, v)
		if len(filtered) > 0 {
			m.ShowSuggestions = true
			m.FilteredSuggestions = filtered
			if m.SuggestionIdx >= len(filtered) {
				m.SuggestionIdx = 0
			}
		} else {
			m.ShowSuggestions = false
		}
	} else {
		m.ShowSuggestions = false
	}
	return m, cmd
}

// fuzzyMatch 判断 query 是否为 target 的子序列，并返回跳过的字符数（越小匹配越紧密）。
func fuzzyMatch(query, target string) (bool, int) {
	q := []rune(strings.ToLower(query))
	if len(q) == 0 {
		return true, 0
	}
	t := []rune(strings.ToLower(target))
	idx, gap, last := 0, 0, -1
	for _, qc := range q {
		found := -1
		for i := idx; i < len(t); i++ {
			if t[i] == qc {
				found = i
				break
			}
		}
		if found < 0 {
			return false, 0
		}
		if last >= 0 {
			gap += found - last - 1
		}
		last = found
		idx = found + 1
	}
	return true, gap
}

// FuzzyFilter 按模糊子序列过滤任意条目，返回匹配项（保持原顺序用于同分）。
func FuzzyFilter[T any](items []T, query string, key func(T) string) []T {
	query = strings.TrimSpace(query)
	if query == "" {
		return items
	}
	type scored struct {
		item  T
		rank  int
		order int
	}
	var out []scored
	lowerQ := strings.ToLower(query)
	for i, it := range items {
		hay := strings.ToLower(key(it))
		rank := -1
		if hay == lowerQ {
			rank = 0
		} else if strings.HasPrefix(hay, lowerQ) {
			rank = 1
		} else if ok, gap := fuzzyMatch(lowerQ, hay); ok {
			rank = 100 + gap
		}
		if rank >= 0 {
			out = append(out, scored{item: it, rank: rank, order: i})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].rank != out[j].rank {
			return out[i].rank < out[j].rank
		}
		return out[i].order < out[j].order
	})
	res := make([]T, len(out))
	for i, s := range out {
		res[i] = s.item
	}
	return res
}

// FilterSuggestions 按输入前缀过滤 `/` 命令与 `@` 角色建议，支持模糊子序列匹配。
func FilterSuggestions(suggestions []Suggestion, prefix string) []Suggestion {
	trimmed := strings.TrimSpace(prefix)
	if trimmed == "" || (trimmed[0] != '/' && trimmed[0] != '@') {
		return nil
	}
	// 已经输入参数（含空白）后不再弹出建议
	if strings.ContainsAny(trimmed, " \t\n") {
		return nil
	}
	sigil := trimmed[:1]
	q := strings.ToLower(strings.TrimPrefix(trimmed, sigil))
	type scored struct {
		sg    Suggestion
		rank  int
		order int
	}
	var out []scored
	for i, sg := range suggestions {
		if !strings.HasPrefix(sg.Command, sigil) {
			continue
		}
		body := strings.ToLower(strings.TrimPrefix(sg.Command, sigil))
		rank := -1
		switch {
		case body == q:
			rank = 0
		case strings.HasPrefix(body, q):
			rank = 1
		default:
			if ok, gap := fuzzyMatch(q, body); ok {
				rank = 100 + gap
			}
		}
		if rank >= 0 {
			out = append(out, scored{sg: sg, rank: rank, order: i})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].rank != out[j].rank {
			return out[i].rank < out[j].rank
		}
		return out[i].order < out[j].order
	})
	res := make([]Suggestion, len(out))
	for i, sc := range out {
		res[i] = sc.sg
	}
	return res
}

func (m InputModel) View() string { return m.TextInput.View() }

// syncHeight 让输入框高度跟随软换行后的可视行数（1..5 行）。
// LineCount 只数硬换行，单行超宽时高度会停在 1 行，viewport 只显示光标所在的
// 那一截，前面的内容就看不见了，所以这里用 WrappedLineCount。
func (m *InputModel) syncHeight() {
	h := m.TextInput.WrappedLineCount()
	if h < 1 {
		h = 1
	}
	if h > 5 {
		h = 5
	}
	m.TextInput.SetHeight(h)
}

// SetWidth 设置输入框宽度；宽度变了换行结果也会变，所以顺带重算高度。
func (m *InputModel) SetWidth(w int) {
	m.TextInput.SetWidth(w)
	m.syncHeight()
}

// SetValue 设置输入框内容。
func (m *InputModel) SetValue(s string) {
	m.TextInput.SetValue(s)
	m.syncHeight()
}

// Value 返回输入框内容。
func (m InputModel) Value() string { return m.TextInput.Value() }

// SuggestionList 返回当前需要展示的建议列表。
func (m InputModel) SuggestionList() []Suggestion {
	if !m.ShowSuggestions {
		return nil
	}
	return m.FilteredSuggestions
}

// InputAreaOptions 汇总底部输入区所需的状态（本地/远程 TUI 共用）。
type InputAreaOptions struct {
	Width         int
	InputView     string
	Suggestions   []Suggestion
	SuggestionIdx int
	Provider      string
	Model         string
	DataDir       string
	Role          string
	ApprovalMode  string
	Permission    string
	// PermissionPreset is the named preset in effect (readonly / ask / auto / full / custom).
	PermissionPreset string
	Cwd              string
	Branch           string
	PromptTokens     int
	CompletionTokens int
	ContextTokens    int
	ContextWindow    int
	Reasoning        string
	CostUSD          float64
	PlanMode         bool
	Goal             *agent.GoalState
	Working          bool
	Spinner          string
	StatusText       string
	Elapsed          time.Duration
	Queued           []string
}

func compactTokens(n int) string {
	if n < 1000 {
		return fmt.Sprintf("%d", n)
	}
	if n < 10000 {
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	}
	if n < 1000000 {
		return fmt.Sprintf("%dk", n/1000)
	}
	if n < 10000000 {
		return fmt.Sprintf("%.1fM", float64(n)/1000000)
	}
	return fmt.Sprintf("%dM", n/1000000)
}

func shortenHomePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if p == home {
			return "~"
		}
		prefix := home + string(filepath.Separator)
		if strings.HasPrefix(p, prefix) {
			return "~" + string(filepath.Separator) + strings.TrimPrefix(p, prefix)
		}
	}
	return p
}

func formatElapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	sec := int(d.Seconds())
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	min := sec / 60
	sec = sec % 60
	if min < 60 {
		return fmt.Sprintf("%dm%02ds", min, sec)
	}
	return fmt.Sprintf("%dh%02dm", min/60, min%60)
}

func singleLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func padRightANSI(s string, width int) string {
	if w := lipgloss.Width(s); w < width {
		return s + strings.Repeat(" ", width-w)
	}
	return s
}

func joinLeftRight(left, right string, width int) string {
	lw, rw := lipgloss.Width(left), lipgloss.Width(right)
	if rw == 0 || lw+rw+2 > width {
		return left
	}
	return left + strings.Repeat(" ", width-lw-rw) + right
}

// renderSuggestions 渲染双列命令/技能建议列表。
func renderSuggestions(suggestions []Suggestion, idx, contentWidth int, s styles.Styles) string {
	if len(suggestions) == 0 {
		return ""
	}
	limit := 8
	if contentWidth < 60 {
		limit = 5
	}
	start := 0
	if idx >= limit {
		start = idx - limit + 1
	}
	if start+limit > len(suggestions) {
		start = len(suggestions) - limit
	}
	if start < 0 {
		start = 0
	}
	end := start + limit
	if end > len(suggestions) {
		end = len(suggestions)
	}

	maxCmd := 0
	for _, sg := range suggestions[start:end] {
		if w := lipgloss.Width(sg.Command); w > maxCmd {
			maxCmd = w
		}
	}
	cmdCol := maxCmd + 2
	maxCmdCol := contentWidth / 2
	if maxCmdCol < 12 {
		maxCmdCol = 12
	}
	if cmdCol > maxCmdCol {
		cmdCol = maxCmdCol
	}
	if cmdCol < 8 {
		cmdCol = 8
	}

	var lines []string
	for i := start; i < end; i++ {
		sg := suggestions[i]
		selected := i == idx
		prefix := "  "
		cmdStyle := lipgloss.NewStyle().Foreground(s.Foreground)
		descStyle := s.Subtle
		if selected {
			prefix = lipgloss.NewStyle().Foreground(s.Primary).Bold(true).Render("› ")
			cmdStyle = lipgloss.NewStyle().Foreground(s.Primary).Bold(true)
			descStyle = s.Muted
		}
		cmd := truncateDisplay(sg.Command, cmdCol-1)
		line := prefix + padRightANSI(cmdStyle.Render(cmd), cmdCol)
		remain := contentWidth - 2 - cmdCol - 1
		if sg.Description != "" && remain > 6 {
			line += " " + descStyle.Render(truncateDisplay(singleLine(sg.Description), remain))
		}
		lines = append(lines, line)
	}
	more := len(suggestions) - limit
	if more < 0 {
		more = 0
	}
	hint := "↑/↓ select · enter/tab complete · esc close"
	if more > 0 {
		hint = fmt.Sprintf("↑/↓ select · enter complete · esc close · %d more", more)
	}
	lines = append(lines, s.Subtle.Render(truncateDisplay("  "+hint, contentWidth)))
	return strings.Join(lines, "\n")
}

func renderRuleWithStatus(contentWidth int, opt InputAreaOptions, s styles.Styles) string {
	if !opt.Working {
		return s.Subtle.Render(strings.Repeat("─", contentWidth))
	}
	spin := strings.TrimRight(opt.Spinner, " ")
	if spin == "" {
		spin = renderDotMatrixStyled(dotMatrixThinking, 0, s, false, 3)
	}
	label := strings.TrimSpace(opt.StatusText)
	if label == "" {
		label = "Working"
	}
	suffix := ""
	if opt.Elapsed > 0 {
		suffix += " · " + formatElapsed(opt.Elapsed)
	}
	if contentWidth >= 34 {
		suffix += " · esc to interrupt"
	}
	prefix := "── "
	prefixW := lipgloss.Width(prefix)
	suffixW := lipgloss.Width(suffix)
	maxLabel := contentWidth - prefixW - lipgloss.Width(spin) - 1 - suffixW - 2
	if maxLabel < 4 {
		maxLabel = 4
	}
	// Keep multi-cell Braille loaders inside narrow terminals: truncate the
	// spinner (ANSI-aware) if the status line lacks room for it.
	maxSpinW := contentWidth - prefixW - 1 - suffixW - 2 - maxLabel
	if maxSpinW < 1 {
		maxSpinW = 1
	}
	if lipgloss.Width(spin) > maxSpinW {
		spin = ansi.Truncate(spin, maxSpinW, "")
		if spin == "" {
			spin = "·"
		}
	}
	spinW := lipgloss.Width(spin)
	maxLabel = contentWidth - prefixW - spinW - 1 - suffixW - 2
	if maxLabel < 4 {
		maxLabel = 4
	}
	label = truncateDisplay(singleLine(label), maxLabel)
	mid := lipgloss.NewStyle().Foreground(s.Primary).Bold(true).Render(spin) + " " +
		lipgloss.NewStyle().Foreground(s.Foreground).Render(label) +
		s.Muted.Render(suffix)
	line := s.Subtle.Render(prefix) + mid
	remain := contentWidth - lipgloss.Width(line)
	if remain >= 2 {
		line += s.Subtle.Render(" " + strings.Repeat("─", remain-1))
	} else if remain == 1 {
		line += s.Subtle.Render("─")
	}
	return line
}

// RenderInputArea 渲染输入区：
// 命令建议 + 工作状态嵌入上横线 + 输入框 + 两行信息 footer。
func RenderInputArea(opt InputAreaOptions, s styles.Styles) string {
	width := opt.Width
	contentWidth := width - 4
	if contentWidth < 12 {
		contentWidth = 12
	}

	var parts []string
	if sug := renderSuggestions(opt.Suggestions, opt.SuggestionIdx, contentWidth, s); sug != "" {
		parts = append(parts, sug)
	}

	// 排队消息预览（↳）
	if len(opt.Queued) > 0 {
		shown := 0
		for _, q := range opt.Queued {
			if shown >= 2 {
				break
			}
			text := truncateDisplay(singleLine(q), contentWidth-6)
			parts = append(parts, s.Subtle.Render("  ↳ ")+s.Muted.Render(text))
			shown++
		}
		if len(opt.Queued) > shown {
			parts = append(parts, s.Subtle.Render(fmt.Sprintf("    … %d more queued", len(opt.Queued)-shown)))
		}
	}

	pad := "  "
	if opt.PlanMode {
		parts = append(parts, pad+lipgloss.NewStyle().Foreground(s.Warning).Bold(true).Render("◆ Plan mode")+s.Subtle.Render(" · read-only research, /plan approve to execute"))
	}
	if opt.Goal != nil && opt.Goal.Goal != "" && opt.Goal.Status != "awaiting_approval" {
		parts = append(parts, pad+s.Muted.Render(truncateDisplay(opt.Goal.CompactLine(), contentWidth)))
	}
	// 工作状态/输入区与上方滚动区内容之间保留一个空行，避免紧贴。
	parts = append(parts, "")
	parts = append(parts, pad+renderRuleWithStatus(contentWidth, opt, s))
	parts = append(parts, opt.InputView)
	parts = append(parts, pad+s.Subtle.Render(strings.Repeat("─", contentWidth)))

	// Footer：角色/模型 + token 统计 + 审批模式（当前路径显示在欢迎区）
	roleModel := opt.Provider + "/" + opt.Model
	if roleModel == "/" {
		roleModel = ""
	}
	if opt.Reasoning != "" && opt.Reasoning != "off" {
		roleModel += " · " + opt.Reasoning
	}
	var left string
	if opt.Role != "" {
		left = lipgloss.NewStyle().Foreground(s.Accent).Bold(true).Render("@" + opt.Role)
		if roleModel != "" {
			left += s.Muted.Render(" · ") + lipgloss.NewStyle().Foreground(s.Secondary).Render(roleModel)
		}
	} else {
		left = lipgloss.NewStyle().Foreground(s.Secondary).Render(roleModel)
	}

	modeColor := lipgloss.NewStyle().Foreground(s.Warning)
	if strings.EqualFold(opt.ApprovalMode, "auto") {
		modeColor = lipgloss.NewStyle().Foreground(s.Success).Bold(true)
	}
	// 底部只显示一个统一的模式名：preset 名就是 profile 名
	// （readonly / ask / auto / full），没有 preset 时才回落到 approval_mode。
	modeText := opt.PermissionPreset
	if modeText == "" {
		modeText = opt.Permission
	}
	if modeText == "" {
		modeText = opt.ApprovalMode
		if modeText == "" {
			modeText = "manual"
		}
	}
	modeStyled := modeColor.Render(modeText)
	hintStyled := ""
	if contentWidth >= 72 {
		hintStyled = s.Subtle.Render(" · shift+tab")
	}
	tokens := ""
	if opt.PromptTokens > 0 || opt.CompletionTokens > 0 {
		tokens = s.Muted.Render("↑" + compactTokens(opt.PromptTokens) + " ↓" + compactTokens(opt.CompletionTokens))
	}
	if opt.CostUSD > 0 {
		cost := fmt.Sprintf("$%.4f", opt.CostUSD)
		if tokens != "" {
			tokens += " " + cost
		} else {
			tokens = cost
		}
	}
	if opt.ContextTokens > 0 && opt.ContextWindow > 0 {
		pct := float64(opt.ContextTokens) / float64(opt.ContextWindow) * 100
		if pct > 100 {
			pct = 100
		}
		ctxStyle := lipgloss.NewStyle().Foreground(s.Info)
		if pct > 90 {
			ctxStyle = lipgloss.NewStyle().Foreground(s.Error).Bold(true)
		} else if pct > 70 {
			ctxStyle = lipgloss.NewStyle().Foreground(s.Warning)
		}
		ctxPart := ctxStyle.Render(fmt.Sprintf("ctx %.0f%%", pct))
		if tokens != "" {
			tokens += " " + ctxPart
		} else {
			tokens = ctxPart
		}
	}

	right := modeStyled + hintStyled
	if tokens != "" {
		right = tokens + s.Subtle.Render("  ") + right
	}
	leftW := lipgloss.Width(left)
	rightW := lipgloss.Width(right)
	if leftW+rightW+2 > contentWidth {
		// 先去掉 token，再去掉快捷键提示
		right = modeStyled + hintStyled
		rightW = lipgloss.Width(right)
	}
	if leftW+rightW+2 > contentWidth {
		right = modeStyled
		rightW = lipgloss.Width(right)
	}
	if leftW+rightW+2 > contentWidth && tokens != "" {
		// 极端窄屏仅保留模型与模式
		left = lipgloss.NewStyle().Foreground(s.Secondary).Render(truncateDisplay(roleModel, contentWidth-rightW-2))
		leftW = lipgloss.Width(left)
	}
	line2 := joinLeftRight(left, right, contentWidth)
	if leftW+rightW+2 > contentWidth {
		line2 = left
	}
	parts = append(parts, pad+line2)

	return strings.Join(parts, "\n")
}
