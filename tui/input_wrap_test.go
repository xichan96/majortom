package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/x/ansi"
)

// numberedWords returns n distinct 3-char words ("w00 w01 ...") so a wrapped
// input can be asserted row by row.
func numberedWords(n int) (text, first, last string) {
	words := make([]string, n)
	for i := range words {
		words[i] = fmt.Sprintf("w%02d", i)
	}
	return strings.Join(words, " "), words[0], words[n-1]
}

// A long single line must soft-wrap and grow the input box, keeping the leading
// text visible instead of scrolling it out behind the cursor's row.
func TestInputLongLineSoftWraps(t *testing.T) {
	longText := strings.Repeat("abcdefghij ", 10) // 110 cols → 5 wrapped rows
	cappedText, cappedFirst, cappedLast := numberedWords(40)

	tests := []struct {
		name          string
		width         int
		text          string
		wantRows      int
		wantFirstRow  string
		wantVisible   string
		wantNotSeenIn string
	}{
		{
			name:         "single long line wraps to 5 rows",
			width:        30,
			text:         longText,
			wantRows:     5,
			wantFirstRow: "abcdefghij",
			wantVisible:  "abcdefghij",
		},
		{
			name:         "short line stays single row",
			width:        30,
			text:         "hello",
			wantRows:     1,
			wantFirstRow: "hello",
			wantVisible:  "hello",
		},
		{
			name:          "height caps at 5 rows and follows the cursor",
			width:         30,
			text:          cappedText,
			wantRows:      5,
			wantFirstRow:  "w",
			wantVisible:   cappedLast,
			wantNotSeenIn: cappedFirst,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := NewInput(DefaultSuggestions())
			in.SetWidth(tc.width)
			for _, r := range tc.text {
				in, _ = in.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
				_ = in.View()
			}
			got := strings.Split(strings.TrimRight(ansi.Strip(in.View()), "\n"), "\n")
			if len(got) != tc.wantRows || in.TextInput.Height() != tc.wantRows {
				t.Fatalf("height=%d view rows=%d, want %d\n%s",
					in.TextInput.Height(), len(got), tc.wantRows, strings.Join(got, "\n"))
			}
			if !strings.Contains(got[0], tc.wantFirstRow) {
				t.Fatalf("first row %q does not contain %q — leading text scrolled out", got[0], tc.wantFirstRow)
			}
			joined := strings.Join(got, "\n")
			if !strings.Contains(joined, tc.wantVisible) {
				t.Fatalf("view does not contain %q\n%s", tc.wantVisible, joined)
			}
			if tc.wantNotSeenIn != "" && strings.Contains(joined, tc.wantNotSeenIn) {
				t.Fatalf("view still shows %q although the box is capped at %d rows\n%s",
					tc.wantNotSeenIn, tc.wantRows, joined)
			}
		})
	}
}

// After the input shrinks (delete / clear), the box must fall back to one row
// and reset the viewport offset so nothing stays clipped.
func TestInputHeightShrinksBack(t *testing.T) {
	in := NewInput(DefaultSuggestions())
	in.SetWidth(30)
	for _, r := range strings.Repeat("abcdefghij ", 10) {
		in, _ = in.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if in.TextInput.Height() != 5 {
		t.Fatalf("height = %d after long input, want 5", in.TextInput.Height())
	}
	in.SetValue("")
	if h := in.TextInput.Height(); h != 1 {
		t.Fatalf("height = %d after clear, want 1", h)
	}
	if rows := strings.Count(ansi.Strip(in.View()), "\n") + 1; rows != 1 {
		t.Fatalf("view rows = %d after clear, want 1", rows)
	}
}

// Widening the terminal must recompute the wrapped row count: a line that needed
// 5 rows at a narrow width fits in fewer once the width grows.
func TestInputWidthChangeRecomputesHeight(t *testing.T) {
	in := NewInput(DefaultSuggestions())
	in.SetWidth(30)
	in.SetValue(strings.Repeat("abcdefghij ", 10))
	before := in.TextInput.Height()
	in.SetWidth(120)
	in.syncHeight()
	after := in.TextInput.Height()
	if before != 5 || after >= before {
		t.Fatalf("height before=%d after widening=%d, want 5 then fewer", before, after)
	}
}
