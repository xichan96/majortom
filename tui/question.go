package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/lipgloss"
	"github.com/xichan96/majortom/tui/styles"
)

type questionReq struct {
	req  agent.QuestionRequest
	resp chan map[string]string
}

type tuiQuestioner struct {
	ch chan questionReq
}

func (q *tuiQuestioner) Ask(ctx context.Context, req agent.QuestionRequest) (map[string]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r := questionReq{req: req, resp: make(chan map[string]string, 1)}
	select {
	case q.ch <- r:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case ans := <-r.resp:
		return ans, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type questionAskMsg struct {
	r questionReq
}

type pendingQuestionState struct {
	req      agent.QuestionRequest
	idx      int
	selected int
	checked  map[int]bool
	answers  map[string]string
	resp     chan map[string]string
}

func waitQuestionCmd(ch chan questionReq) tea.Cmd {
	return func() tea.Msg {
		r := <-ch
		return questionAskMsg{r: r}
	}
}

func renderQuestionPanel(p pendingQuestionState, width int, s styles.Styles) string {
	if p.idx >= len(p.req.Questions) {
		return ""
	}
	q := p.req.Questions[p.idx]
	contentWidth := width - 4
	if contentWidth > 84 {
		contentWidth = 84
	}
	if contentWidth < 20 {
		contentWidth = 20
	}
	pad := "  "
	accent := lipgloss.NewStyle().Foreground(s.Primary).Bold(true)
	rule := pad + s.Subtle.Render(strings.Repeat("─", contentWidth))
	title := "Question"
	if q.Header != "" {
		title = q.Header
	}
	icon := accent.Render("?")
	lines := []string{
		pad + icon + " " + s.Dialog.Title.Render(fmt.Sprintf("%s (%d/%d)", truncateDisplay(title, contentWidth-16), p.idx+1, len(p.req.Questions))),
		rule,
	}
	for _, ln := range wrapQuestionText(q.Question, contentWidth-4) {
		lines = append(lines, pad+"  "+lipgloss.NewStyle().Foreground(s.Foreground).Render(ln))
	}
	if len(q.Options) > 0 {
		lines = append(lines, "")
	}
	optWidth := contentWidth - 6
	if optWidth < 10 {
		optWidth = 10
	}
	labelWidth := optWidth - 3
	if q.MultiSelect {
		labelWidth -= 2
	}
	if labelWidth < 4 {
		labelWidth = 4
	}
	sel := clampQuestionSelected(p.selected, len(q.Options))
	multiBox := ""
	if q.MultiSelect {
		multiBox = "  "
	}
	for i, opt := range q.Options {
		marker := "  "
		labelStyle := s.Dialog.Title
		if i == sel {
			marker = accent.Render("› ")
			labelStyle = s.Dialog.SelectedItem
		}
		prefix := fmt.Sprintf("%d) ", i+1)
		if q.MultiSelect {
			box := "○ "
			if p.checked[i] {
				box = "◉ "
			}
			prefix = box + prefix
		}
		labelLines := wrapQuestionText(opt.Label, labelWidth)
		if len(labelLines) == 0 {
			labelLines = []string{""}
		}
		lines = append(lines, pad+marker+accent.Render(prefix)+labelStyle.Render(labelLines[0]))
		contPad := pad + strings.Repeat(" ", 2+len(multiBox)+3)
		for _, extra := range labelLines[1:] {
			lines = append(lines, contPad+labelStyle.Render(extra))
		}
		if desc := strings.TrimSpace(opt.Description); desc != "" {
			for _, dl := range wrapQuestionText(desc, optWidth-3) {
				lines = append(lines, contPad+s.Muted.Render(dl))
			}
		}
	}
	if q.IsSecret {
		lines = append(lines, pad+s.Subtle.Render("  (secret: input is shown on screen)"))
	}
	hint := "  Type answer below · option number works · esc cancels"
	if len(q.Options) > 0 {
		if q.MultiSelect {
			hint = "  ↑/↓ select · space toggle · enter confirm · type or option number · esc cancels"
		} else {
			hint = "  ↑/↓ select · enter confirm · type or option number · esc cancels"
		}
	}
	lines = append(lines, pad+s.Subtle.Render(truncateDisplay(hint, contentWidth)))
	return strings.Join(lines, "\n")
}

// wrapQuestionText 按词换行（中文等无空格段落按字符折行），避免英文单词被截断。
func wrapQuestionText(text string, width int) []string {
	if width < 1 {
		width = 1
	}
	var lines []string
	for _, para := range strings.Split(text, "\n") {
		words := strings.Fields(para)
		if len(words) == 0 {
			lines = append(lines, "")
			continue
		}
		cur := ""
		curW := 0
		flush := func() {
			if cur != "" {
				lines = append(lines, cur)
				cur, curW = "", 0
			}
		}
		for _, word := range words {
			ww := lipgloss.Width(word)
			if curW > 0 && curW+1+ww > width {
				flush()
			}
			if ww > width {
				for _, r := range word {
					rw := lipgloss.Width(string(r))
					if curW+rw > width && curW > 0 {
						flush()
					}
					cur += string(r)
					curW += rw
				}
				continue
			}
			if curW > 0 {
				cur += " "
				curW++
			}
			cur += word
			curW += ww
		}
		flush()
	}
	return lines
}

func clampQuestionSelected(selected, n int) int {
	if n <= 0 {
		return 0
	}
	if selected < 0 || selected >= n {
		return 0
	}
	return selected
}

// selectedQuestionAnswer 返回当前高亮/勾选的选项答案（用于上下键选择后回车确认）。
func selectedQuestionAnswer(q agent.QuestionItem, selected int, checked map[int]bool) string {
	if len(q.Options) == 0 {
		return ""
	}
	sel := clampQuestionSelected(selected, len(q.Options))
	if q.MultiSelect {
		var labels []string
		for i, opt := range q.Options {
			if checked[i] {
				labels = append(labels, opt.Label)
			}
		}
		if len(labels) == 0 {
			labels = append(labels, q.Options[sel].Label)
		}
		return strings.Join(labels, ", ")
	}
	return q.Options[sel].Label
}

func resolveQuestionAnswer(q agent.QuestionItem, input string) string {
	input = strings.TrimSpace(input)
	if len(q.Options) == 0 {
		return input
	}
	if !q.MultiSelect {
		if idx := parseOptionIndex(input, len(q.Options)); idx >= 0 {
			return q.Options[idx].Label
		}
		for _, o := range q.Options {
			if strings.EqualFold(strings.TrimSpace(input), o.Label) {
				return o.Label
			}
		}
		return input
	}
	parts := strings.FieldsFunc(input, func(r rune) bool { return r == ',' || r == '，' || r == ';' })
	var labels []string
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if idx := parseOptionIndex(part, len(q.Options)); idx >= 0 {
			labels = append(labels, q.Options[idx].Label)
			continue
		}
		labels = append(labels, part)
	}
	return strings.Join(labels, ", ")
}

func parseOptionIndex(s string, n int) int {
	nr := 0
	for _, r := range strings.TrimSpace(s) {
		if r < '1' || r > '9' {
			return -1
		}
		nr = nr*10 + int(r-'0')
		if nr > n {
			return -1
		}
	}
	if nr >= 1 && nr <= n {
		return nr - 1
	}
	return -1
}
