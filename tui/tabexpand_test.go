package tui

import (
	"strings"
	"testing"

	"github.com/xichan96/majortom/internal/pkg/charmbracelet/x/ansi"
)

func TestExpandTabsANSITracksANSIAndWideChars(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"plain", "ab\tcd", "ab  cd"},
		{"tab at stop", "abcd\tef", "abcd    ef"},
		{"ansi prefix not counted", "\x1b[31mab\x1b[0m\tcd", "\x1b[31mab\x1b[0m  cd"},
		{"wide char counts two cells", "中\tcd", "中  cd"},
		{"newline resets column", "abc\tdef\n\tgh", "abc def\n    gh"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := expandTabsANSI(tc.in, tabStop)
			if got != tc.want {
				t.Fatalf("expandTabsANSI(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if strings.Contains(got, "\t") {
				t.Fatalf("result still contains a tab: %q", got)
			}
		})
	}
}

func TestExpandTabsANSINoopsWithoutTabs(t *testing.T) {
	const s = "\x1b[1mbold\x1b[0m 中文"
	if got := expandTabsANSI(s, tabStop); got != s {
		t.Fatalf("string without tabs changed: got %q, want %q", got, s)
	}
	if got := expandTabsANSI("a\tb", 0); got != "a\tb" {
		t.Fatalf("non-positive tab width should leave input untouched, got %q", got)
	}
}

func TestExpandTabsANSIPreservesDisplayWidth(t *testing.T) {
	in := "\x1b[32mfunc\x1b[0m\tmain() {"
	got := expandTabsANSI(in, tabStop)
	if strings.Contains(ansi.Strip(got), "\t") {
		t.Fatalf("visible tabs remained: %q", ansi.Strip(got))
	}
	if w := ansi.StringWidth(got); w != 4+tabStop+len("main() {") {
		t.Fatalf("width = %d, want %d (%q)", w, 4+tabStop+len("main() {"), ansi.Strip(got))
	}
}
