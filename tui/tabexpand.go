package tui

import (
	"strings"

	"github.com/xichan96/majortom/internal/pkg/charmbracelet/x/ansi"
)

// tabStop is the number of cells between tab stops used when expanding tabs in
// rendered output. Terminals expand tabs to their own tab stops (usually every
// 8 cells), while ansi.StringWidth/ansi.Wrap count a tab as a single cell, so
// tabs must be expanded before measuring or wrapping to keep layout aligned.
const tabStop = 4

// expandTabsANSI replaces tab characters with spaces up to the next tab stop,
// tracking the display column across ANSI escape sequences and wide characters.
func expandTabsANSI(s string, tabWidth int) string {
	if tabWidth <= 0 || !strings.Contains(s, "\t") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	p := ansi.NewParser()
	var state byte
	col := 0
	for i := 0; i < len(s); {
		seq, width, n, newState := ansi.GraphemeWidth.DecodeSequenceInString(s[i:], state, p)
		state = newState
		if n == 0 {
			b.WriteByte(s[i])
			i++
			continue
		}
		switch seq {
		case "\t":
			spaces := tabWidth - col%tabWidth
			b.WriteString(strings.Repeat(" ", spaces))
			col += spaces
		case "\n":
			b.WriteByte('\n')
			col = 0
		default:
			b.WriteString(seq)
			col += width
		}
		i += n
	}
	return b.String()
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
		// Expand tabs first: a raw tab would be expanded by the terminal to its own
		// tab stops, silently exceeding the width measured here.
		ln = expandTabsANSI(ln, tabStop)
		if ansi.StringWidth(ln) > width {
			ln = ansi.Hardwrap(ln, width, true)
		}
		lines[i] = ln
	}
	return strings.Join(lines, "\n")
}
