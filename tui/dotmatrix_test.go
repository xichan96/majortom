package tui

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/muesli/termenv"

	"github.com/xichan96/majortom/internal/pkg/charmbracelet/lipgloss"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/x/ansi"
	"github.com/xichan96/majortom/tui/styles"
)

func forceTrueColor(t *testing.T) {
	t.Helper()
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })
}

func TestDotMatrixDeterministicAndAnimated(t *testing.T) {
	forceTrueColor(t)
	st := stylesFromDefault()

	a := renderDotMatrixStyled(dotMatrixThinking, 0.7, st, true, 0)
	b := renderDotMatrixStyled(dotMatrixThinking, 0.7, st, true, 0)
	if a != b {
		t.Fatal("dot-matrix output must be deterministic for a given phase")
	}
	c := renderDotMatrixStyled(dotMatrixThinking, 1.6, st, true, 0)
	if a == c {
		t.Fatal("dot-matrix output must change over phase")
	}
	if s0, s1, sMid := smoothstep01(0, 1, 0), smoothstep01(0, 1, 1), smoothstep01(0, 1, 0.5); s0 != 0 || s1 != 1 || sMid != 0.5 {
		t.Fatalf("smoothstep01 endpoints/mid = %v/%v/%v", s0, sMid, s1)
	}
	if smoothstep01(0, 1, 0.25) >= smoothstep01(0, 1, 0.75) {
		t.Fatal("smoothstep01 must be monotonic")
	}

	for _, tc := range []struct {
		mode dotMatrixMode
		want int
	}{
		{dotMatrixThinking, 3},
		{dotMatrixPending, 2},
		{dotMatrixApproval, 3},
	} {
		frame := renderDotMatrixStyled(tc.mode, 0.7, st, true, 0)
		plain := ansi.Strip(frame)
		if got := lipgloss.Width(plain); got != tc.want {
			t.Errorf("mode %d width = %d, want %d (%q)", tc.mode, got, tc.want, plain)
		}
		if len([]rune(plain)) != tc.want {
			t.Errorf("mode %d rune count = %d, want %d", tc.mode, len([]rune(plain)), tc.want)
		}
		for _, r := range plain {
			if r < 0x2800 || r > 0x28ff {
				t.Errorf("mode %d output has non-Braille rune %U", tc.mode, r)
			}
		}
		if !strings.Contains(frame, "\x1b[") {
			t.Errorf("color frame for mode %d should contain ANSI foreground styling", tc.mode)
		}
	}
}

func TestDotMatrixThinkingSerpentineKeyframes(t *testing.T) {
	forceTrueColor(t)
	oldTheme := styles.ThemeName()
	if err := styles.SetTheme("tokyo"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = styles.SetTheme(oldTheme) })
	st := styles.DefaultStyles()

	if got := dotMatrixPeriodFor(dotMatrixThinking); got != 2000*time.Millisecond {
		t.Fatalf("thinking period = %v, want 2s", got)
	}
	// All 24 dots stay present; serpentine row order maps idx 0..23.
	g := thinkingGrid(0)
	if len(g.cell) != 24 {
		t.Fatalf("grid cells = %d, want 24", len(g.cell))
	}
	for i, c := range g.cell {
		if !c.present || c.level < 0.10 {
			t.Fatalf("cell %d not present/base: %+v", i, c)
		}
	}
	// row0 left->right idx0 => head at 0 => level = 0.10 + 0.86.
	if got := g.at(0, 0).level; math.Abs(got-0.96) > 1e-9 {
		t.Fatalf("idx0 level = %v, want 0.96", got)
	}
	// row1 right->left: (5,1) is idx6, so at phase=pi/2 head=6.
	if got := thinkingGrid(math.Pi/2).at(5, 1).level; math.Abs(got-0.96) > 1e-9 {
		t.Fatalf("head cell level = %v, want 0.96", got)
	}

	keyframes := []struct {
		phase  float64
		glyphs string
		raw    string
	}{
		{0, "●··", "\x1b[38;2;85;174;185m⣿\x1b[0m\x1b[38;2;75;88;108m⣿\x1b[0m\x1b[38;2;69;75;84m⣿\x1b[0m"},
		{math.Pi / 4, "•●·", "\x1b[38;2;80;103;131m⣿\x1b[0m\x1b[38;2;85;174;185m⣿\x1b[0m\x1b[38;2;69;75;84m⣿\x1b[0m"},
		{math.Pi / 2, "··●", "\x1b[38;2;69;75;84m⣿\x1b[0m\x1b[38;2;75;88;108m⣿\x1b[0m\x1b[38;2;85;174;185m⣿\x1b[0m"},
		{3 * math.Pi / 4, "·●•", "\x1b[38;2;69;75;84m⣿\x1b[0m\x1b[38;2;85;174;185m⣿\x1b[0m\x1b[38;2;80;103;131m⣿\x1b[0m"},
	}
	for _, k := range keyframes {
		frame := renderDotMatrixStyled(dotMatrixThinking, k.phase, st, true, 0)
		if frame != k.raw {
			t.Errorf("phase %.4f color frame mismatch\n got: %q\nwant: %q", k.phase, frame, k.raw)
		}
		if plain := ansi.Strip(frame); plain != "⣿⣿⣿" {
			t.Errorf("phase %.4f plain = %q, want all 24 dots ⣿⣿⣿", k.phase, plain)
		}
		if glyphs := renderDotMatrixStyled(dotMatrixThinking, k.phase, st, false, 0); glyphs != k.glyphs {
			t.Errorf("phase %.4f glyphs = %q, want %q", k.phase, glyphs, k.glyphs)
		}
	}
}

func TestDotMatrixNoColorFallback(t *testing.T) {
	st := stylesFromDefault()
	frame := renderDotMatrixStyled(dotMatrixThinking, 0.7, st, false, 0)
	if strings.Contains(frame, "\x1b[") {
		t.Fatalf("glyph fallback must not emit ANSI escapes: %q", frame)
	}
	if w := lipgloss.Width(frame); w != 3 {
		t.Fatalf("fallback width = %d, want 3", w)
	}
	if !strings.ContainsAny(frame, "·•●") {
		t.Fatalf("fallback should use weighted glyphs, got %q", frame)
	}

	t.Setenv("NO_COLOR", "1")
	plain := renderDotMatrix(dotMatrixPending, 0.7, st)
	if strings.Contains(plain, "\x1b[") {
		t.Fatalf("NO_COLOR output must not contain ANSI: %q", plain)
	}
	if w := lipgloss.Width(plain); w != 2 {
		t.Fatalf("NO_COLOR pending width = %d, want 2", w)
	}
}

func TestDotMatrixWidthTruncationAndInputLayout(t *testing.T) {
	forceTrueColor(t)
	st := stylesFromDefault()
	full := renderDotMatrixStyled(dotMatrixThinking, 0.4, st, true, 0)
	if lipgloss.Width(full) != 3 {
		t.Fatalf("full width = %d", lipgloss.Width(full))
	}
	one := renderDotMatrixStyled(dotMatrixThinking, 0.4, st, true, 1)
	if lipgloss.Width(ansi.Strip(one)) != 1 {
		t.Fatalf("truncated width = %d, want 1 (%q)", lipgloss.Width(ansi.Strip(one)), one)
	}
	if got := renderDotMatrixStyled(dotMatrixThinking, 0.4, st, true, -1); got != "" {
		t.Fatalf("negative width should be empty, got %q", got)
	}
	plainOne := renderDotMatrixStyled(dotMatrixPending, 0.4, st, false, 1)
	if w := lipgloss.Width(plainOne); w != 1 {
		t.Fatalf("fallback truncated width = %d, want 1 (%q)", w, plainOne)
	}

	// Status line at narrow widths must stay within the content width even
	// with a multi-cell Braille spinner.
	for _, width := range []int{18, 20, 24, 34, 45} {
		spin := renderDotMatrixStyled(dotMatrixThinking, 0.4, st, true, 0)
		out := RenderInputArea(InputAreaOptions{
			Width: width, InputView: "  › hi",
			Provider: "openai", Model: "m", ApprovalMode: "manual",
			Working: true, Spinner: spin, StatusText: "Running Bash(command=git status)", Elapsed: 3_000_000_000,
		}, st)
		for _, ln := range strings.Split(out, "\n") {
			if lipgloss.Width(ln) > width {
				t.Fatalf("width %d: input area line exceeds width (%d): %q", width, lipgloss.Width(ln), ln)
			}
		}
	}
}

func TestToolPendingIconWidthAlignment(t *testing.T) {
	forceTrueColor(t)
	st := stylesFromDefault()
	spin := renderDotMatrix(dotMatrixPending, 0.6, st)
	pending := renderToolMessage(chatMessage{Role: "tool", ToolName: "Bash", ToolSummary: "Bash(cmd)", ToolStatus: "pending"}, 80, spin, &st)
	success := renderToolMessage(chatMessage{Role: "tool", ToolName: "Bash", ToolSummary: "Bash(cmd)", ToolStatus: "success"}, 80, "", &st)
	plainPending := ansi.Strip(strings.SplitN(pending, "\n", 2)[0])
	plainSuccess := ansi.Strip(strings.SplitN(success, "\n", 2)[0])
	if lipgloss.Width(strings.SplitN(plainPending, "Bash", 2)[0]) != lipgloss.Width(strings.SplitN(plainSuccess, "Bash", 2)[0]) {
		t.Fatalf("pending icon must align with status icon: pending=%q success=%q", plainPending, plainSuccess)
	}
	if !strings.Contains(plainPending, "Bash") {
		t.Fatalf("pending tool header lost name: %q", plainPending)
	}
}

func TestDotMatrixThemePaletteAndFallbackWidth(t *testing.T) {
	light := styles.Styles{Background: lipgloss.Color("#FFFFFF"), SubtleColor: lipgloss.Color("#8A92AD"), Primary: lipgloss.Color("#2F6FD0"), Accent: lipgloss.Color("#7C3AED")}
	dark := styles.Styles{Background: lipgloss.Color("#1E1E1E"), SubtleColor: lipgloss.Color("#5C5C5C"), Primary: lipgloss.Color("#6EA8FE"), Accent: lipgloss.Color("#56B6C2")}
	pl, pd := dotMatrixPaletteFor(light), dotMatrixPaletteFor(dark)
	if pl.base == pd.base || pl.peak == pd.peak {
		t.Fatalf("palette should follow theme colors: light=%+v dark=%+v", pl, pd)
	}
	if pl.peak == pl.base {
		t.Fatal("peak tier must be brighter than base tier")
	}
	// Fallback glyph width must match Braille cell count for all modes.
	for _, mode := range []dotMatrixMode{dotMatrixThinking, dotMatrixPending, dotMatrixApproval} {
		frame := renderDotMatrixStyled(mode, 0.3, dark, false, 0)
		if strings.ContainsAny(frame, "✻✶✷✸✹✺") {
			t.Fatalf("old star glyph leaked into fallback: %q", frame)
		}
		if !strings.ContainsAny(frame, "·•●") {
			t.Fatalf("fallback frame has no weighted glyph: %q", frame)
		}
	}
}
