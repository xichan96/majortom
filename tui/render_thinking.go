package tui

import (
	"strings"

	"github.com/xichan96/majortom/internal/pkg/charmbracelet/lipgloss"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/x/ansi"
	"github.com/xichan96/majortom/tui/styles"
)

// renderThinkingHint renders the collapsed one-line thinking indicator: a dim
// label plus the last non-empty line of the reasoning stream, truncated to the
// available width. The full reasoning is never shown in the transcript.
func renderThinkingHint(text string, width int, s *styles.Styles) string {
	line := ""
	for _, ln := range strings.Split(text, "\n") {
		if t := strings.TrimSpace(ln); t != "" {
			line = t
		}
	}
	label := lipgloss.NewStyle().Foreground(s.Accent).Bold(true).Render("thinking")
	body := s.Muted.Render(clipRunesTUI(line, 160))
	out := lipgloss.NewStyle().PaddingLeft(2).Render(label + " " + body)
	if avail := width - 2; avail > 0 && lipgloss.Width(out) > avail {
		out = ansi.Truncate(out, avail, "…")
	}
	return out
}

func clipRunesTUI(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// recordRemoteThinking appends a remote thinking delta. It is collapsed to a
// one-line status and never enters the assistant stream or the transcript.
func (m *remoteModel) recordRemoteThinking(delta string) {
	m.thinkingText.WriteString(delta)
}

// remoteThinkingHint renders the collapsed thinking hint for the remote TUI, or
// "" when there is no reasoning to show.
func (m *remoteModel) remoteThinkingHint() string {
	if m.thinkingText.Len() == 0 {
		return ""
	}
	st := m.stylesVal()
	return renderThinkingHint(m.thinkingText.String(), m.width, &st)
}
