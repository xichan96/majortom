package tui

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/glamour"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/lipgloss"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/x/ansi"
	"github.com/xichan96/majortom/internal/pkg/toolfmt"
	"github.com/xichan96/majortom/tui/styles"
)

const maxTextWidth = 120

var renderStyles = styles.DefaultStyles()

var messageRenderCache = &renderCache{items: make(map[string]string)}

type renderCache struct {
	mu    sync.Mutex
	items map[string]string
}

func (c *renderCache) get(key string) (string, bool) {
	c.mu.Lock()
	v, ok := c.items[key]
	c.mu.Unlock()
	return v, ok
}

func (c *renderCache) clear() {
	c.mu.Lock()
	c.items = make(map[string]string)
	c.mu.Unlock()
}

// applyTheme switches the theme and refreshes the global render styles and caches.
func applyTheme(name string) error {
	if err := styles.SetTheme(name); err != nil {
		return err
	}
	renderStyles = styles.DefaultStyles()
	messageRenderCache.clear()
	return nil
}

func (c *renderCache) put(key, val string) {
	c.mu.Lock()
	if len(c.items) >= 500 {
		c.items = make(map[string]string)
	}
	c.items[key] = val
	c.mu.Unlock()
}

// chatMessage is one message shown in the TUI.
type chatMessage struct {
	Role        string // user / assistant / tool / system / error / welcome
	Content     string
	Subtitle    string // welcome subtitle (model · approval mode)
	ToolID      string
	ToolName    string
	ToolSummary string
	ToolStatus  string // pending / success / error / cancelled
	IsError     bool
	Expanded    bool
	Images      []agent.Attachment
}

// trimTrailingSpacesANSI trims trailing spaces on each line (keeping trailing ANSI escapes).
func trimTrailingSpacesANSI(line string) string {
	end := len(line)
	start := end
	for start > 0 {
		// Strip consecutive trailing CSI sequences (such as \x1b[0m)
		if line[start-1] == 'm' {
			esc := strings.LastIndexByte(line[:start-1], 0x1b)
			if esc >= 0 && esc+1 < start-1 && line[esc+1] == '[' {
				ok := true
				for _, c := range line[esc+2 : start-1] {
					if (c < '0' || c > '9') && c != ';' {
						ok = false
						break
					}
				}
				if ok {
					start = esc
					continue
				}
			}
		}
		break
	}
	body := strings.TrimRight(line[:start], " \t")
	return body + line[start:]
}

func trimRenderedLines(out string) string {
	lines := strings.Split(out, "\n")
	for i, ln := range lines {
		if strings.TrimSpace(ansi.Strip(ln)) == "" {
			lines[i] = ""
			continue
		}
		lines[i] = trimTrailingSpacesANSI(ln)
	}
	return strings.Join(lines, "\n")
}

// wrapTerminalLines hard-wraps lines by terminal display width so over-wide lines (such as Markdown tables)
// are not auto-wrapped or truncated by the terminal and break line positioning in classic inline mode.
func wrapTerminalLines(out string, width int) string {
	if width <= 0 {
		return out
	}
	lines := strings.Split(out, "\n")
	for i, ln := range lines {
		if isInlineImageLine(ln) {
			continue
		}
		if ansi.StringWidth(ln) > width {
			lines[i] = ansi.Hardwrap(ln, width, true)
		}
	}
	return strings.Join(lines, "\n")
}

func cappedMessageWidth(width int) int {
	w := width - 8
	if w > maxTextWidth {
		w = maxTextWidth
	}
	if w < 20 {
		w = 20
	}
	return w
}

func newMarkdownRenderer(width int) *glamour.TermRenderer {
	renderer, err := glamour.NewTermRenderer(
		glamour.WithStyles(styles.DefaultStyles().Markdown),
		glamour.WithWordWrap(cappedMessageWidth(width)),
	)
	if err != nil {
		return nil
	}
	return renderer
}

func renderMessages(messages []chatMessage, width int, renderer *glamour.TermRenderer, spinnerView string, thinking bool) string {
	s := &renderStyles
	lastPendingTool := -1
	for i := range messages {
		if messages[i].Role == "tool" && messages[i].ToolStatus == "pending" {
			lastPendingTool = i
		}
	}
	type renderedBlock struct {
		role string
		text string
	}
	var blocks []renderedBlock
	for i, msg := range messages {
		var spinner string
		if i == lastPendingTool && thinking {
			spinner = spinnerView
		}
		rendered := renderSingleMessage(msg, width, renderer, spinner, s)
		if strings.TrimSpace(rendered) != "" {
			blocks = append(blocks, renderedBlock{role: msg.Role, text: rendered})
		}
	}
	if thinking && lastPendingTool == -1 {
		style := s.Chat.Message.Thinking.PaddingLeft(2)
		line := spinnerView + " Thinking…"
		if avail := width - 2; avail > 0 && lipgloss.Width(line) > avail {
			line = ansi.Truncate(line, avail, "")
		}
		blocks = append(blocks, renderedBlock{role: "system", text: style.Render(line)})
	}
	var b strings.Builder
	for i, blk := range blocks {
		if i > 0 {
			// Keep one blank line between message blocks
			b.WriteString("\n\n")
		}
		b.WriteString(blk.text)
	}
	return b.String()
}

func renderSingleMessage(msg chatMessage, width int, renderer *glamour.TermRenderer, spinnerView string, s *styles.Styles) string {
	bodyWidth := width - 4
	if bodyWidth < 20 {
		bodyWidth = 20
	}
	switch msg.Role {
	case "welcome":
		return renderWelcomeBanner(msg.Subtitle, msg.Content, width, s)
	case "plan":
		return renderPlanCard(msg.Content, width, *s)
	case "shell":
		gutter := lipgloss.NewStyle().Foreground(s.Warning).Bold(true).Render("! ")
		return trimRenderedLines(lipgloss.NewStyle().PaddingLeft(2).Width(bodyWidth).Render(gutter + lipgloss.NewStyle().Foreground(s.Foreground).Render(msg.Content)))
	case "shell_result":
		return renderShellResult(msg.Content, msg.IsError, width, s)
	case "tool":
		return renderToolMessage(msg, width, spinnerView, s)
	case "system":
		return trimRenderedLines(renderSystemNotice(msg.Content, bodyWidth, s))
	case "error":
		return trimRenderedLines(s.Chat.Message.Error.PaddingLeft(2).Width(bodyWidth).Render("✗ " + msg.Content))
	case "user":
		// User input uses a light gray background block to stand apart from assistant text.
		bg := s.UserBg
		gutter := lipgloss.NewStyle().Foreground(s.Primary).Bold(true).Background(bg).Render("› ")
		text := lipgloss.NewStyle().Foreground(s.Foreground).Background(bg)
		block := lipgloss.NewStyle().
			Background(bg).
			Padding(1, 1).
			Width(bodyWidth - 2)
		textBlock := trimRenderedLines(lipgloss.NewStyle().PaddingLeft(2).Render(block.Render(gutter + text.Render(msg.Content))))
		if len(msg.Images) > 0 {
			if inline := renderInlineImageBlocks(msg.Images, width, s, "🖼 image"); inline != "" {
				return inline + "\n" + textBlock
			}
			if previews := renderAttachmentPreviews(msg.Images, width, s, "🖼 image", messagePreviewMaxCols, messagePreviewMaxRows); previews != "" {
				return previews + "\n" + textBlock
			}
		}
		return textBlock
	}

	// assistant: render Markdown directly, no bubble, no border (with a render cache to avoid re-rendering on spinner ticks)
	key := fmt.Sprintf("assistant|%d|%s", width, msg.Content)
	if cached, ok := messageRenderCache.get(key); ok {
		return cached
	}
	out := msg.Content
	if renderer != nil {
		if rendered, err := renderer.Render(msg.Content); err == nil {
			out = trimRenderedLines(strings.TrimSpace(rendered))
		}
	}
	rendered := trimRenderedLines(lipgloss.NewStyle().PaddingLeft(2).Width(bodyWidth).Render(out))
	messageRenderCache.put(key, rendered)
	return rendered
}

func renderToolMessage(msg chatMessage, width int, spinnerView string, s *styles.Styles) string {
	cacheKey := ""
	if msg.ToolStatus != "pending" {
		cacheKey = fmt.Sprintf("tool|%d|%s|%s|%s|%s|%s|%t|%t", width, msg.ToolName, msg.ToolSummary, msg.ToolStatus, msg.Content, msg.ToolID, msg.IsError, msg.Expanded)
		if cached, ok := messageRenderCache.get(cacheKey); ok {
			return cached
		}
	}
	const iconCols = 2 // supports multi-cell Braille loaders without shifting tool names
	icon := s.Tool.IconPending.Render("●")
	switch msg.ToolStatus {
	case "success":
		icon = s.Tool.IconSuccess.Render("●")
	case "error":
		icon = s.Tool.IconError.Render("●")
	case "cancelled":
		icon = s.Tool.IconCancelled.Render("○")
	}
	if msg.ToolStatus == "pending" && spinnerView != "" {
		icon = ansi.Truncate(strings.TrimRight(spinnerView, " "), iconCols, "")
		if icon == "" {
			icon = "·"
		}
	}
	// The icon occupies a 2-cell slot (with its own trailing space for single-cell icons),
	// so the tool name starts at column 4 — the same column as the body text after "│ ".
	icon = padRightANSI(icon, iconCols)
	name := s.Tool.NameNormal.Render(msg.ToolName)
	args := ""
	if idx := strings.Index(msg.ToolSummary, "("); idx >= 0 {
		args = msg.ToolSummary[idx:]
	}
	// Tolerate multi-line summaries from historic sessions / the remote side so card layout is not broken.
	args = singleLine(args)
	remaining := width - 2 - iconCols - lipgloss.Width(name)
	if remaining < 8 {
		remaining = 8
	}
	if lipgloss.Width(args) > remaining {
		args = truncateDisplay(args, remaining)
	}
	header := "  " + icon + name + styleToolArgs(args, s)

	if strings.TrimSpace(msg.Content) == "" {
		if cacheKey != "" {
			messageRenderCache.put(cacheKey, header)
		}
		return header
	}
	lines := strings.Split(strings.TrimSpace(toolfmt.FormatText(msg.Content)), "\n")
	maxLines := 8
	if msg.Expanded {
		maxLines = 120
	}
	avail := width - 6
	if avail < 12 {
		avail = 12
	}
	contentStyle := s.Tool.ContentLine
	pipeStyle := s.Subtle
	if msg.IsError {
		pipeStyle = s.Tool.IconError
	}
	hlLines, hlStyled, highlighted := highlightToolContent(msg, lines, s)
	var pieces []string
	var pieceStyled []bool
	for i, ln := range lines {
		src := ln
		styled := false
		if highlighted && i < len(hlLines) {
			src = hlLines[i]
			styled = hlStyled[i]
		}
		// Prefer word boundaries (keeping indentation), falling back to a hard break only for tokens wider than avail.
		for _, p := range strings.Split(ansi.Wrap(src, avail, ""), "\n") {
			pieces = append(pieces, p)
			pieceStyled = append(pieceStyled, styled)
		}
	}
	shown := len(pieces)
	if shown > maxLines {
		shown = maxLines
	}
	var rendered []string
	for i := 0; i < shown; i++ {
		if pieceStyled[i] {
			rendered = append(rendered, "  "+pipeStyle.Render("│ ")+pieces[i])
		} else {
			rendered = append(rendered, "  "+pipeStyle.Render("│ ")+contentStyle.Render(pieces[i]))
		}
	}
	if len(pieces) > maxLines {
		hint := fmt.Sprintf("… +%d lines · ctrl+o expand", len(pieces)-maxLines)
		if msg.Expanded {
			hint = fmt.Sprintf("… %d more lines (expanded limit)", len(pieces)-maxLines)
		}
		rendered = append(rendered, "  "+s.Subtle.Render("└ ")+s.Tool.ContentTruncation.Render(hint))
	}
	result := header + "\n" + strings.Join(rendered, "\n")
	if cacheKey != "" {
		messageRenderCache.put(cacheKey, result)
	}
	return result
}

var toolPathArgRe = regexp.MustCompile(`\b(file_path|path|url|cwd|workdir)=([^,\n)]*)`)

// styleToolArgs renders tool header arguments: paths/URLs are highlighted in blue, the rest stays plain gray.
func styleToolArgs(args string, s *styles.Styles) string {
	if args == "" {
		return ""
	}
	matches := toolPathArgRe.FindAllStringSubmatchIndex(args, -1)
	if len(matches) == 0 {
		return s.Tool.ParamMain.Render(args)
	}
	linkStyle := lipgloss.NewStyle().Foreground(s.Link)
	var b strings.Builder
	last := 0
	for _, m := range matches {
		if m[0] > last {
			b.WriteString(s.Tool.ParamMain.Render(args[last:m[0]]))
		}
		keyEnd := m[4] // value group starts after "key="
		b.WriteString(s.Tool.ParamMain.Render(args[m[0]:keyEnd]))
		b.WriteString(linkStyle.Render(args[m[4]:m[5]]))
		last = m[1]
	}
	if last < len(args) {
		b.WriteString(s.Tool.ParamMain.Render(args[last:]))
	}
	return b.String()
}

// renderSystemNotice renders a system notice; skill/role switches use a compact badge.
func renderSystemNotice(content string, bodyWidth int, s *styles.Styles) string {
	if strings.HasPrefix(content, "Skill loaded: /") || strings.HasPrefix(content, "loaded skill /") {
		name := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(content, "Skill loaded: /"), "loaded skill /"))
		label := lipgloss.NewStyle().Foreground(s.Accent).Bold(true).Render("[skill]")
		return lipgloss.NewStyle().PaddingLeft(2).Width(bodyWidth).Render(label + " " + lipgloss.NewStyle().Foreground(s.Foreground).Render(name))
	}
	if strings.HasPrefix(content, "Role switched: @") || strings.HasPrefix(content, "switched to role @") {
		rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(content, "Role switched: @"), "switched to role @"))
		label := lipgloss.NewStyle().Foreground(s.Primary).Bold(true).Render("[role]")
		return lipgloss.NewStyle().PaddingLeft(2).Width(bodyWidth).Render(label + " " + lipgloss.NewStyle().Foreground(s.Foreground).Render(rest))
	}
	return lipgloss.NewStyle().PaddingLeft(2).Width(bodyWidth).Render(s.Subtle.Render("· ") + s.Muted.Render(content))
}

const majortomVersion = "dev"

// renderLogo renders a minimal three-line rocket ASCII art (Major Tom / Space Oddity):
// the whole logo uses a continuous warm vertical gradient -- light gold at the top, amber orange in the middle,
// flame at the bottom (bright yellow center, orange-red sides), with no cool theme colors mixed in.
func renderLogo(_ *styles.Styles) []string {
	rows := []string{
		"  ▗█▖  ",
		" ▐███▌ ",
		"▄▀░█░▀▄",
	}
	rowStops := [][2][3]int{
		{{0xFF, 0xE2, 0xA1}, {0xFF, 0xC4, 0x6B}}, // top: light gold → gold
		{{0xFF, 0xC4, 0x6B}, {0xFF, 0x9A, 0x45}}, // middle: gold → amber orange
	}
	flameOuter := [3]int{0xFF, 0x3B, 0x1F}
	flameCore := [3]int{0xFF, 0xE0, 0x66}
	out := make([]string, len(rows))
	for r, row := range rows {
		runes := []rune(row)
		center := float64(len(runes)-1) / 2
		var b strings.Builder
		for i, ch := range runes {
			if ch == ' ' {
				b.WriteRune(' ')
				continue
			}
			var hex string
			if r == len(rows)-1 {
				flameT := 1.0
				if center > 0 {
					dist := float64(i) - center
					if dist < 0 {
						dist = -dist
					}
					flameT = 1 - dist/center
				}
				hex = mixHex(flameOuter, flameCore, flameT)
			} else {
				t := 0.0
				if len(runes) > 1 {
					t = float64(i) / float64(len(runes)-1)
				}
				stop := rowStops[0]
				if r < len(rowStops) {
					stop = rowStops[r]
				}
				hex = mixHex(stop[0], stop[1], t)
			}
			b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(hex)).Bold(true).Render(string(ch)))
		}
		out[r] = b.String()
	}
	return out
}

func parseHexColor(c lipgloss.Color) ([3]int, bool) {
	var rgb [3]int
	s := strings.TrimPrefix(strings.TrimSpace(string(c)), "#")
	if len(s) != 6 {
		return rgb, false
	}
	for i := 0; i < 3; i++ {
		v, err := strconv.ParseInt(s[i*2:i*2+2], 16, 32)
		if err != nil {
			return rgb, false
		}
		rgb[i] = int(v)
	}
	return rgb, true
}

func mixHex(a, b [3]int, t float64) string {
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	var r [3]int
	for i := 0; i < 3; i++ {
		r[i] = int(float64(a[i]) + (float64(b[i])-float64(a[i]))*t + 0.5)
	}
	return fmt.Sprintf("#%02x%02x%02x", r[0], r[1], r[2])
}

// renderWelcomeBanner renders the three-line brand header:
// a block mark on the left, then the version, model/mode, and current working directory on the right.
func renderWelcomeBanner(subtitle, location string, width int, s *styles.Styles) string {
	const gap = "  "
	pad := "  "
	logo := renderLogo(s)
	logoW := lipgloss.Width(logo[0])
	textWidth := width - lipgloss.Width(pad) - logoW - lipgloss.Width(gap) - 2
	if textWidth < 12 {
		textWidth = 12
	}
	brand := lipgloss.NewStyle().Foreground(s.Primary).Bold(true).Render("majortom " + majortomVersion)
	subLine := ""
	if strings.TrimSpace(subtitle) != "" {
		subLine = s.Muted.Render(truncateDisplay(strings.TrimSpace(subtitle), textWidth))
	}
	locLine := ""
	if strings.TrimSpace(location) != "" {
		locLine = s.Muted.Render(truncateDisplay(strings.TrimSpace(location), textWidth))
	}
	info := []string{brand, subLine, locLine}
	lines := make([]string, len(logo))
	infoStart := (len(logo) - len(info)) / 2
	if infoStart < 0 {
		infoStart = 0
	}
	for i, row := range logo {
		line := pad + row
		if idx := i - infoStart; idx >= 0 && idx < len(info) {
			line += gap + info[idx]
		}
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}

// renderApproval renders a borderless approval panel (numbered options + thin rule).
func renderApproval(req pendingApproval, width int, s styles.Styles) string {
	contentWidth := width - 4
	if contentWidth > 84 {
		contentWidth = 84
	}
	if contentWidth < 20 {
		contentWidth = 20
	}
	pad := "  "
	title := req.req.Title
	if title == "" {
		title = "Action"
	}
	warnStyle := lipgloss.NewStyle().Foreground(s.Warning).Bold(true)
	titleStyle := s.Dialog.Title
	if req.req.DefaultDeny {
		warnStyle = lipgloss.NewStyle().Foreground(s.Error).Bold(true)
		titleStyle = lipgloss.NewStyle().Foreground(s.Error).Bold(true)
	}
	warn := warnStyle.Render("⚠")
	header := pad + warn + " " + titleStyle.Render(truncateDisplay("Approval required · "+title, contentWidth-6))
	if req.req.Device != "" {
		withDev := pad + warn + " " + titleStyle.Render("Approval required · "+title) + s.Muted.Render("  ·  "+req.req.Device)
		if lipgloss.Width(withDev) <= contentWidth {
			header = withDev
		}
	}
	rule := pad + s.Subtle.Render(strings.Repeat("─", contentWidth))
	lines := []string{header, rule}
	detailWidth := contentWidth - 2
	if detailWidth < 12 {
		detailWidth = 12
	}
	contentLines, policyLines := splitApprovalDetail(req.req.Detail)
	if len(contentLines) > 0 {
		var renderedContent []string
		for _, ln := range contentLines {
			renderedContent = append(renderedContent, renderApprovalContentLine(ln, detailWidth, s)...)
		}
		maxContent := 10
		if req.showDetail {
			maxContent = 80
		}
		if len(renderedContent) > maxContent {
			hidden := len(renderedContent) - maxContent
			renderedContent = renderedContent[:maxContent]
			if !req.showDetail {
				hint := fmt.Sprintf("… %d more lines · d for details", hidden)
				renderedContent = append(renderedContent, pad+s.Tool.ContentTruncation.Render(truncateDisplay(hint, detailWidth)))
			} else {
				hint := fmt.Sprintf("… %d more lines (limit)", hidden)
				renderedContent = append(renderedContent, pad+s.Tool.ContentTruncation.Render(truncateDisplay(hint, detailWidth)))
			}
		}
		lines = append(lines, renderedContent...)
		lines = append(lines, rule)
	}
	if len(policyLines) > 0 {
		if req.showDetail {
			for _, ln := range policyLines {
				trimmed := strings.TrimSpace(ln)
				for _, w := range strings.Split(wrapTerminalLines(trimmed, detailWidth), "\n") {
					lines = append(lines, pad+s.Muted.Render(truncateDisplay(w, detailWidth)))
				}
			}
		} else if summary := approvalPolicySummary(policyLines); summary != "" {
			wrapped := strings.Split(wrapTerminalLines(summary, detailWidth), "\n")
			if len(wrapped) > 2 {
				wrapped = wrapped[:2]
				wrapped[1] = truncateDisplay(wrapped[1]+" …", detailWidth)
			}
			for _, w := range wrapped {
				lines = append(lines, pad+s.Muted.Render(truncateDisplay(w, detailWidth)))
			}
		}
		lines = append(lines, rule)
	}
	opts := approvalOptions(req.req)
	selected := req.selected
	if selected < 0 || selected >= len(opts) {
		selected = 0
	}
	for i, opt := range opts {
		label := truncateDisplay(opt.Label, contentWidth-4)
		if i == selected {
			marker := lipgloss.NewStyle().Foreground(s.Primary).Bold(true).Render("› ")
			lines = append(lines, pad+marker+s.Dialog.SelectedItem.Render(label))
		} else {
			lines = append(lines, pad+"  "+s.Dialog.NormalItem.Render(label))
		}
	}
	hint := "↑/↓ select · enter confirm · 1-4 pick · y/n allow/deny · d details · esc deny"
	if req.showDetail {
		hint = "↑/↓ select · enter confirm · 1-4 pick · y/n allow/deny · d hide details · esc deny"
	}
	lines = append(lines, pad+s.Subtle.Render(truncateDisplay(hint, contentWidth)))
	return strings.Join(lines, "\n")
}

// splitApprovalDetail splits the approval detail into main content and the policy verdict explanation.
// The policy verdict usually starts at the "policy decision:" line and runs to the end.
func splitApprovalDetail(detail string) (content, policy []string) {
	detail = strings.TrimSpace(detail)
	if detail == "" {
		return nil, nil
	}
	raw := strings.Split(detail, "\n")
	for i, ln := range raw {
		if strings.HasPrefix(strings.TrimSpace(ln), "policy decision:") {
			content = append(content, raw[:i]...)
			policy = append(policy, raw[i:]...)
			break
		}
	}
	if policy == nil {
		content = raw
	}
	trimmedContent := content[:0]
	for _, ln := range content {
		if strings.TrimSpace(ln) == "" {
			continue
		}
		trimmedContent = append(trimmedContent, ln)
	}
	return trimmedContent, policy
}

// approvalPolicySummary compresses the policy verdict block into a one-line summary.
func approvalPolicySummary(policyLines []string) string {
	decision := ""
	var reasons []string
	rules := 0
	for _, ln := range policyLines {
		t := strings.TrimSpace(ln)
		switch {
		case strings.HasPrefix(t, "policy decision:"):
			decision = strings.TrimSpace(strings.TrimPrefix(t, "policy decision:"))
		case strings.HasPrefix(t, "· rule"), strings.HasPrefix(t, "rule "):
			rules++
		case strings.HasPrefix(t, "· reason:"):
			reasons = append(reasons, strings.TrimSpace(strings.TrimPrefix(t, "· reason:")))
		case strings.HasPrefix(t, "reason:"):
			reasons = append(reasons, strings.TrimSpace(strings.TrimPrefix(t, "reason:")))
		}
	}
	var parts []string
	if decision != "" {
		parts = append(parts, "policy: "+decision)
	}
	if rules > 0 {
		parts = append(parts, fmt.Sprintf("%d rules matched", rules))
	}
	if len(reasons) > 0 {
		parts = append(parts, "reason: "+strings.Join(reasons, "; "))
	}
	if len(parts) == 0 {
		return ""
	}
	return "⚖ " + strings.Join(parts, " · ")
}

// renderApprovalContentLine renders a main content line of the approval detail (command / path / diff preview, etc.).
func renderApprovalContentLine(ln string, detailWidth int, s styles.Styles) []string {
	pad := "  "
	trimmed := strings.TrimSpace(ln)
	wrapped := strings.Split(wrapTerminalLines(ln, detailWidth), "\n")
	isWarning := strings.HasPrefix(trimmed, "warning:")
	isKey := strings.HasPrefix(trimmed, "command:") || strings.HasPrefix(trimmed, "path:") ||
		strings.HasPrefix(trimmed, "working directory:") || strings.HasPrefix(trimmed, "size:") ||
		strings.HasPrefix(trimmed, "old content preview:") || strings.HasPrefix(trimmed, "new content preview:") || strings.HasPrefix(trimmed, "content preview:")
	label := ""
	rest := ""
	if isKey {
		if idx := strings.Index(ln, ":"); idx >= 0 {
			label = ln[:idx]
			rest = ln[idx+1:]
		}
	}
	if isKey && strings.TrimSpace(rest) != "" && len(wrapped) == 1 {
		lblStyle := lipgloss.NewStyle().Foreground(s.Warning).Bold(true)
		valStyle := lipgloss.NewStyle().Foreground(s.Foreground)
		if label == "path" || label == "working directory" {
			valStyle = lipgloss.NewStyle().Foreground(s.Link)
		}
		return []string{pad + lblStyle.Render(label+":") + valStyle.Render(truncateDisplay(rest, detailWidth-lipgloss.Width(label)-1))}
	}
	isAdd := strings.HasPrefix(trimmed, "+") && !strings.HasPrefix(trimmed, "+++")
	isDel := strings.HasPrefix(trimmed, "-") && !strings.HasPrefix(trimmed, "---")
	isHunk := strings.HasPrefix(trimmed, "@@")
	isFileHdr := strings.HasPrefix(trimmed, "+++") || strings.HasPrefix(trimmed, "---") || strings.HasPrefix(trimmed, "diff --git")
	var out []string
	for _, w := range wrapped {
		switch {
		case isWarning:
			out = append(out, pad+lipgloss.NewStyle().Foreground(s.Error).Bold(true).Render(truncateDisplay(w, detailWidth)))
		case isAdd:
			out = append(out, pad+lipgloss.NewStyle().Foreground(s.Success).Render(truncateDisplay(w, detailWidth)))
		case isDel:
			out = append(out, pad+lipgloss.NewStyle().Foreground(s.Error).Render(truncateDisplay(w, detailWidth)))
		case isHunk:
			out = append(out, pad+lipgloss.NewStyle().Foreground(s.Info).Render(truncateDisplay(w, detailWidth)))
		case isFileHdr:
			out = append(out, pad+lipgloss.NewStyle().Foreground(s.Warning).Bold(true).Render(truncateDisplay(w, detailWidth)))
		case isKey:
			out = append(out, pad+lipgloss.NewStyle().Foreground(s.Foreground).Render(truncateDisplay(w, detailWidth)))
		default:
			out = append(out, pad+lipgloss.NewStyle().Foreground(s.Foreground).Render(truncateDisplay(w, detailWidth)))
		}
	}
	return out
}

// truncateDisplay truncates by terminal display width (CJK wide characters count as 2 columns), with an ellipsis.
func truncateDisplay(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= max {
		return s
	}
	r := []rune(s)
	for len(r) > 0 {
		r = r[:len(r)-1]
		if lipgloss.Width(string(r)) <= max-1 {
			break
		}
	}
	return string(r) + "…"
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max == 1 {
		return "…"
	}
	return string(r[:max-1]) + "…"
}

// renderSessionPicker renders a borderless session picker (with fuzzy search filtering).
func renderSessionPicker(p sessionPicker, width int, s styles.Styles) string {
	contentWidth := width - 4
	if contentWidth > 88 {
		contentWidth = 88
	}
	if contentWidth < 20 {
		contentWidth = 20
	}
	pad := "  "
	rule := pad + s.Subtle.Render(strings.Repeat("─", contentWidth))
	all := p.sessions
	visible := p.visible()
	title := "Resume session"
	header := pad + s.Dialog.Title.Render(title) + "  " + s.Subtle.Render(truncateDisplay("↑/↓ select · enter resume · esc cancel", contentWidth-lipgloss.Width(title)-4))
	queryLine := pad + s.Subtle.Render("filter: ") + lipgloss.NewStyle().Foreground(s.Foreground).Render(truncateDisplay(p.query, contentWidth-8))
	if p.query == "" {
		queryLine = pad + s.Subtle.Render(truncateDisplay("filter: type to search sessions…", contentWidth))
	}
	lines := []string{header, queryLine, rule}
	if len(visible) == 0 {
		lines = append(lines, pad+s.Muted.Render("(no matching sessions — backspace to edit filter)"))
	}
	const limit = 8
	start := 0
	if p.selected >= limit {
		start = p.selected - limit + 1
	}
	if start+limit > len(visible) {
		start = len(visible) - limit
	}
	if start < 0 {
		start = 0
	}
	end := start + limit
	if end > len(visible) {
		end = len(visible)
	}
	for i := start; i < end; i++ {
		sm := visible[i]
		ts := "-"
		if !sm.Updated.IsZero() {
			if width < 60 {
				ts = sm.Updated.Local().Format("01-02 15:04")
			} else {
				ts = sm.Updated.Local().Format("2006-01-02 15:04:05")
			}
		}
		line := fmt.Sprintf("%d. %s  %d turns  %s", i+1, ts, sm.Turns, sm.Preview)
		if sm.ID == p.currentID {
			line += " [current]"
		}
		line = truncateDisplay(line, contentWidth-4)
		if i == p.selected {
			marker := lipgloss.NewStyle().Foreground(s.Primary).Bold(true).Render("› ")
			lines = append(lines, pad+marker+s.Dialog.SelectedItem.Render(line))
		} else {
			lines = append(lines, pad+"  "+s.Dialog.NormalItem.Render(line))
		}
	}
	if len(visible) > limit {
		lines = append(lines, pad+s.Subtle.Render(fmt.Sprintf("… %d/%d sessions", len(visible), len(all))))
	} else if len(visible) < len(all) {
		lines = append(lines, pad+s.Subtle.Render(fmt.Sprintf("… %d/%d sessions matched", len(visible), len(all))))
	}
	lines = append(lines, rule)
	return strings.Join(lines, "\n")
}

// renderShortcutOverlay renders the ? shortcut overlay (borderless + thin rule).
func renderShortcutOverlay(width int, s styles.Styles) string {
	contentWidth := width - 4
	if contentWidth > 76 {
		contentWidth = 76
	}
	if contentWidth < 20 {
		contentWidth = 20
	}
	pad := "  "
	rule := pad + s.Subtle.Render(strings.Repeat("─", contentWidth))
	icon := lipgloss.NewStyle().Foreground(s.Primary).Bold(true).Render("?")
	lines := []string{
		pad + icon + " " + s.Dialog.Title.Render("Keybindings") + "  " + s.Subtle.Render("? / esc close"),
		rule,
	}
	items := [][2]string{
		{"enter", "send message"},
		{"alt+enter / ctrl+j", "newline in input"},
		{"shift+tab", "cycle approval mode (manual / auto)"},
		{"ctrl+c", "interrupt task; double-press when idle to quit"},
		{"ctrl+v", "paste image from clipboard (or drag image file into terminal)"},
		{"ctrl+o", "expand / collapse tool output"},
		{"pgup / pgdown", "scroll history (native terminal scrollback also works)"},
		{"/", "built-in commands & installed skills"},
		{"@", "switch role"},
		{"esc", "close overlay / cancel current action"},
	}
	keyW := 0
	for _, it := range items {
		if w := lipgloss.Width(it[0]); w > keyW {
			keyW = w
		}
	}
	if keyW > contentWidth/2 {
		keyW = contentWidth / 2
	}
	for _, it := range items {
		k := truncateDisplay(it[0], keyW)
		k = padRightANSI(lipgloss.NewStyle().Foreground(s.Primary).Render(k), keyW)
		remain := contentWidth - keyW - 2
		desc := s.Muted.Render(truncateDisplay(it[1], remain))
		lines = append(lines, pad+k+"  "+desc)
	}
	lines = append(lines, rule)
	return strings.Join(lines, "\n")
}

// renderModelPicker renders a searchable model picker.
func renderModelPicker(p modelPicker, width int, s styles.Styles) string {
	contentWidth := width - 4
	if contentWidth > 88 {
		contentWidth = 88
	}
	if contentWidth < 20 {
		contentWidth = 20
	}
	pad := "  "
	rule := pad + s.Subtle.Render(strings.Repeat("─", contentWidth))
	visible := p.visible()
	title := "Select model"
	header := pad + s.Dialog.Title.Render(title) + "  " + s.Subtle.Render(truncateDisplay("↑/↓ select · enter switch · esc cancel", contentWidth-lipgloss.Width(title)-4))
	queryLine := pad + s.Subtle.Render("filter: ") + lipgloss.NewStyle().Foreground(s.Foreground).Render(truncateDisplay(p.query, contentWidth-8))
	if p.query == "" {
		queryLine = pad + s.Subtle.Render(truncateDisplay("filter: type model name or provider…", contentWidth))
	}
	lines := []string{header, queryLine, rule}
	if len(visible) == 0 {
		lines = append(lines, pad+s.Muted.Render("(no matching models)"))
	}
	const limit = 8
	start := 0
	if p.selected >= limit {
		start = p.selected - limit + 1
	}
	if start+limit > len(visible) {
		start = len(visible) - limit
	}
	if start < 0 {
		start = 0
	}
	end := start + limit
	if end > len(visible) {
		end = len(visible)
	}
	for i := start; i < end; i++ {
		m := visible[i]
		name := m.Provider + " / " + m.ID
		if strings.EqualFold(m.Provider, p.currentProvider) && strings.EqualFold(m.ID, p.currentModel) {
			name += " [current]"
		}
		meta := fmt.Sprintf("ctx %s", compactTokens(m.ContextWindow))
		if m.Reasoning {
			meta += " · reason"
		}
		if m.InputPrice > 0 || m.OutputPrice > 0 {
			meta += fmt.Sprintf(" · $%.2g/$%.2g", m.InputPrice, m.OutputPrice)
		}
		metaW := lipgloss.Width(meta)
		remain := contentWidth - 4 - metaW - 2
		if remain < 8 {
			remain = contentWidth - 4
			meta = ""
			metaW = 0
		}
		row := truncateDisplay(name, remain)
		if meta != "" {
			row = padRightANSI(row, remain) + "  " + meta
		}
		if i == p.selected {
			marker := lipgloss.NewStyle().Foreground(s.Primary).Bold(true).Render("› ")
			lines = append(lines, pad+marker+s.Dialog.SelectedItem.Render(row))
		} else {
			lines = append(lines, pad+"  "+s.Dialog.NormalItem.Render(row))
		}
	}
	if len(visible) > limit {
		lines = append(lines, pad+s.Subtle.Render(fmt.Sprintf("… %d models · keep typing to filter", len(visible))))
	}
	lines = append(lines, rule)
	return strings.Join(lines, "\n")
}

func wrapTextWidth(s string, width int) []string {
	if width < 1 {
		width = 1
	}
	wrapped := ansi.Wordwrap(s, width, " ,.;-+|/")
	var out []string
	for _, ln := range strings.Split(wrapped, "\n") {
		out = append(out, strings.Split(ansi.Hardwrap(ln, width, true), "\n")...)
	}
	return out
}

// renderPlanCard renders the plan/goal card text (from update_plan or /plan).
func renderPlanCard(text string, width int, s styles.Styles) string {
	contentWidth := width - 4
	if contentWidth > 88 {
		contentWidth = 88
	}
	if contentWidth < 20 {
		contentWidth = 20
	}
	pad := "  "
	rule := pad + s.Subtle.Render(strings.Repeat("─", contentWidth))
	lines := []string{rule}
	for i, raw := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		wrapped := wrapTextWidth(raw, contentWidth-2)
		for _, w := range wrapped {
			style := s.Muted
			if i == 0 {
				style = lipgloss.NewStyle().Foreground(s.Warning).Bold(true)
			}
			lines = append(lines, pad+style.Render(truncateDisplay(w, contentWidth-2)))
		}
	}
	lines = append(lines, rule)
	return strings.Join(lines, "\n")
}

// renderPlanPanel renders a plan panel awaiting confirmation or blocked.
func renderPlanPanel(goal agent.GoalState, width int, s styles.Styles) string {
	return renderPlanCard(goal.FormatMarkdown(), width, s)
}

// renderAgentsPanel renders the subagent task panel (task list + progress/result + cancel hint).
func renderAgentsPanel(tasks []agent.SubagentInfo, selected int, expanded bool, width int, s styles.Styles) string {
	contentWidth := width - 4
	if contentWidth > 92 {
		contentWidth = 92
	}
	if contentWidth < 20 {
		contentWidth = 20
	}
	pad := "  "
	rule := pad + s.Subtle.Render(strings.Repeat("─", contentWidth))
	running := 0
	for _, t := range tasks {
		if t.Status == "running" {
			running++
		}
	}
	icon := lipgloss.NewStyle().Foreground(s.Primary).Bold(true).Render("●")
	header := pad + icon + " " + s.Dialog.Title.Render("Subagent tasks") + s.Subtle.Render(fmt.Sprintf("  %d running / %d total", running, len(tasks)))
	lines := []string{header, pad + s.Subtle.Render(truncateDisplay("↑/↓ select · enter expand/collapse · c cancel · r refresh · esc close", contentWidth)), rule}
	if len(tasks) == 0 {
		lines = append(lines, pad+s.Muted.Render("(no subagent tasks)"))
		lines = append(lines, rule)
		return strings.Join(lines, "\n")
	}
	if selected < 0 {
		selected = 0
	}
	if selected >= len(tasks) {
		selected = len(tasks) - 1
	}
	const limit = 8
	start := 0
	if selected >= limit {
		start = selected - limit + 1
	}
	if start+limit > len(tasks) {
		start = len(tasks) - limit
	}
	if start < 0 {
		start = 0
	}
	end := start + limit
	if end > len(tasks) {
		end = len(tasks)
	}
	statusStyle := func(st string) lipgloss.Style {
		switch st {
		case "running":
			return lipgloss.NewStyle().Foreground(s.Primary).Bold(true)
		case "completed":
			return lipgloss.NewStyle().Foreground(s.Success)
		case "error", "timeout":
			return lipgloss.NewStyle().Foreground(s.Error)
		default:
			return s.Muted
		}
	}
	statusMark := func(st string) string {
		switch st {
		case "running":
			return "↻"
		case "completed":
			return "✓"
		case "error", "timeout":
			return "✗"
		case "cancelled", "interrupted":
			return "×"
		default:
			return "○"
		}
	}
	for i := start; i < end; i++ {
		t := tasks[i]
		dur := t.DurationMS
		if t.Status == "running" && t.StartedAtMS > 0 {
			dur = time.Since(time.UnixMilli(t.StartedAtMS)).Milliseconds()
		}
		name := t.TaskName
		if name == "" {
			name = truncateRunes(t.Task, 30)
		}
		meta := fmt.Sprintf("%s · %s", t.TaskID, t.Agent)
		if dur > 0 {
			meta += fmt.Sprintf(" · %s", (time.Duration(dur) * time.Millisecond).Round(100*time.Millisecond))
		}
		row := fmt.Sprintf("%s %s  %s  %s", statusMark(t.Status), meta, name, "")
		row = truncateDisplay(row, contentWidth-4)
		if i == selected {
			marker := lipgloss.NewStyle().Foreground(s.Primary).Bold(true).Render("› ")
			lines = append(lines, pad+marker+statusStyle(t.Status).Render(truncateDisplay(row, contentWidth-4)))
		} else {
			lines = append(lines, pad+"  "+s.Muted.Render(truncateDisplay(row, contentWidth-4)))
		}
		if i == selected {
			if t.Status == "running" && t.Progress != "" {
				lines = append(lines, pad+"    "+s.Subtle.Render("↳ "+truncateDisplay(t.Progress, contentWidth-8)))
			}
			if t.WorktreePath != "" || t.WorktreeBranch != "" {
				wt := fmt.Sprintf("worktree: %s @ %s", t.WorktreeBranch, t.WorktreePath)
				lines = append(lines, pad+"    "+s.Subtle.Render(truncateDisplay(wt, contentWidth-6)))
				if len(t.ChangedFiles) > 0 {
					ch := "changed: " + strings.Join(t.ChangedFiles, ", ")
					lines = append(lines, pad+"    "+s.Muted.Render(truncateDisplay(ch, contentWidth-6)))
				}
			}
			if expanded {
				detail := t.Output
				if strings.TrimSpace(t.Error) != "" {
					detail = t.Error
				}
				if strings.TrimSpace(detail) == "" {
					detail = "(no output yet)"
				}
				maxLines := 12
				count := 0
				for _, raw := range strings.Split(strings.TrimSpace(detail), "\n") {
					for _, w := range wrapTextWidth(raw, contentWidth-8) {
						if count >= maxLines {
							break
						}
						lines = append(lines, pad+"    "+s.Muted.Render(truncateDisplay(w, contentWidth-6)))
						count++
					}
					if count >= maxLines {
						break
					}
				}
			}
		}
	}
	if len(tasks) > limit {
		lines = append(lines, pad+s.Subtle.Render(fmt.Sprintf("… %d tasks", len(tasks))))
	}
	lines = append(lines, rule)
	return strings.Join(lines, "\n")
}

// renderShellResult renders ! shell command output (no tool header, directly as a │ output pipe).
func renderShellResult(content string, isError bool, width int, s *styles.Styles) string {
	bodyWidth := width - 4
	if bodyWidth < 20 {
		bodyWidth = 20
	}
	text := strings.TrimSpace(content)
	if text == "" {
		text = "(no output)"
	}
	avail := width - 6
	if avail < 12 {
		avail = 12
	}
	pipeStyle := s.Subtle
	contentStyle := s.Tool.ContentLine
	if isError {
		pipeStyle = lipgloss.NewStyle().Foreground(s.Error)
		contentStyle = lipgloss.NewStyle().Foreground(s.Error)
	}
	const maxLines = 30
	var lines []string
	for _, raw := range strings.Split(text, "\n") {
		for _, piece := range strings.Split(ansi.Wrap(raw, avail, ""), "\n") {
			lines = append(lines, piece)
		}
	}
	shown := len(lines)
	if shown > maxLines {
		shown = maxLines
	}
	var b strings.Builder
	for i := 0; i < shown; i++ {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString("  " + pipeStyle.Render("│ ") + contentStyle.Render(lines[i]))
	}
	if len(lines) > maxLines {
		b.WriteString("\n  " + s.Subtle.Render("└ ") + s.Tool.ContentTruncation.Render(fmt.Sprintf("… +%d lines", len(lines)-maxLines)))
	}
	return b.String()
}
