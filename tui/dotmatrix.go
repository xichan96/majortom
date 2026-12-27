package tui

import (
	"fmt"
	"math"
	"os"
	"strings"
	"time"

	"github.com/muesli/termenv"

	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/lipgloss"
	"github.com/xichan96/majortom/tui/styles"
)

// Dot-matrix loader state machine. All frames are derived from a continuous
// phase (radians), not by stepping through a pre-baked frame slice, so motion
// stays smooth at any tick rate.
type dotMatrixMode int

const (
	dotMatrixThinking dotMatrixMode = iota
	dotMatrixPending
	dotMatrixApproval
)

const (
	dotMatrixTickInterval   = 70 * time.Millisecond // ~14fps bubbletea tick
	dotMatrixThinkingPeriod = 2000 * time.Millisecond
	dotMatrixPendingPeriod  = 1000 * time.Millisecond
	dotMatrixApprovalPeriod = 3200 * time.Millisecond

	dotMatrixTrailSpan = 5.0 // path-chase soft tail length in grid steps
	dotMatrixBaseAlpha = 0.08
	dotMatrixMidAlpha  = 0.34
	dotMatrixPeakAlpha = 0.94
)

// dotMatrixPatterns are 5x5 logical masks for the dot-matrix spinner
// patterns. The compact Braille renderer samples these masks onto a 6x4 or
// 4x4 dot grid (one Braille char = 2x4 dots), so a single spinner line stays
// 2–3 characters wide.
var dotMatrixPatterns = map[string][5]string{
	"diamond": {
		"..#..",
		".#.#.",
		"#...#",
		".#.#.",
		"..#..",
	},
	"rings": {
		"#####",
		"#...#",
		"#.#.#",
		"#...#",
		"#####",
	},
	"cross": {
		"..#..",
		"..#..",
		"#####",
		"..#..",
		"..#..",
	},
	"rose": {
		"..#..",
		".#.#.",
		"#...#",
		".#.#.",
		"..#..",
	},
	"outline": {
		"#####",
		"#...#",
		"#...#",
		"#...#",
		"#####",
	},
	"full": {
		"#####",
		"#####",
		"#####",
		"#####",
		"#####",
	},
}

func dotMatrixPeriodFor(mode dotMatrixMode) time.Duration {
	switch mode {
	case dotMatrixPending:
		return dotMatrixPendingPeriod
	case dotMatrixApproval:
		return dotMatrixApprovalPeriod
	default:
		return dotMatrixThinkingPeriod
	}
}

// dotMatrixPhaseAt maps elapsed time to a continuous phase in radians.
func dotMatrixPhaseAt(elapsed, period time.Duration) float64 {
	if period <= 0 {
		period = dotMatrixThinkingPeriod
	}
	if elapsed < 0 {
		elapsed = 0
	}
	return float64(elapsed) / float64(period) * 2 * math.Pi
}

type dotMatrixTickMsg struct{}

// dotMatrixTick schedules the next loader frame (~14fps).
func dotMatrixTick() tea.Cmd {
	return tea.Tick(dotMatrixTickInterval, func(time.Time) tea.Msg { return dotMatrixTickMsg{} })
}

func smoothstep01(edge0, edge1, x float64) float64 {
	if edge0 == edge1 {
		if x >= edge1 {
			return 1
		}
		return 0
	}
	t := (x - edge0) / (edge1 - edge0)
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	return t * t * (3 - 2*t)
}

func clamp01(x float64) float64 {
	if x < 0 {
		return 0
	}
	if x > 1 {
		return 1
	}
	return x
}

func fract(x float64) float64 {
	return x - math.Floor(x)
}

type dotCell struct {
	present bool
	level   float64
}

type dotGrid struct {
	w, h int
	cell []dotCell // row-major, w*h
}

func newDotGrid(w, h int) *dotGrid {
	return &dotGrid{w: w, h: h, cell: make([]dotCell, w*h)}
}

func (g *dotGrid) at(x, y int) dotCell {
	if x < 0 || y < 0 || x >= g.w || y >= g.h {
		return dotCell{}
	}
	return g.cell[y*g.w+x]
}

func (g *dotGrid) set(x, y int, present bool, level float64) {
	if x < 0 || y < 0 || x >= g.w || y >= g.h {
		return
	}
	g.cell[y*g.w+x] = dotCell{present: present, level: clamp01(level)}
}

// patternPresent samples a 5x5 mask onto a w x h dot grid.
func patternPresent(pattern string, x, y, w, h int) bool {
	mask, ok := dotMatrixPatterns[pattern]
	if !ok || w <= 1 || h <= 1 {
		return false
	}
	mx := int(math.Round(float64(x) * 4 / float64(w-1)))
	my := int(math.Round(float64(y) * 4 / float64(h-1)))
	if mx < 0 {
		mx = 0
	}
	if mx > 4 {
		mx = 4
	}
	if my < 0 {
		my = 0
	}
	if my > 4 {
		my = 4
	}
	return mask[my][mx] == '#'
}

// thinkingGrid: serpentine path chase with a soft tail across all 24 dots of a
// 6x4 grid. Rows alternate traversal direction:
// row0 left->right 0..5, row1 right->left 6..11, row2 left->right 12..17,
// row3 right->left 18..23.
func thinkingGrid(phase float64) *dotGrid {
	const w, h = 6, 4
	g := newDotGrid(w, h)
	const pathLen = 24.0
	head := fract(phase/(2*math.Pi)) * pathLen
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var idx float64
			if y%2 == 0 {
				idx = float64(y*w + x)
			} else {
				idx = float64(y*w + (w - 1 - x))
			}
			d := math.Mod(head-idx, pathLen)
			if d < 0 {
				d += pathLen
			}
			tail := 1 - smoothstep01(0, 4.25, d)
			level := 0.10 + 0.86*tail
			g.set(x, y, true, level)
		}
	}
	return g
}

var dotMatrixPendingPath = [][2]int{
	{1, 0}, {2, 0}, {3, 1}, {3, 2},
	{2, 3}, {1, 3}, {0, 2}, {0, 1},
}

// pendingGrid: a soft-tailed snake chasing around a 4x4 perimeter path.
func pendingGrid(phase float64) *dotGrid {
	const w, h = 4, 4
	g := newDotGrid(w, h)
	pathLen := float64(len(dotMatrixPendingPath))
	head := fract(phase/(2*math.Pi)) * pathLen
	head2 := math.Mod(head+pathLen/2, pathLen)

	index := map[[2]int]float64{}
	for i, p := range dotMatrixPendingPath {
		index[p] = float64(i)
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			idx, ok := index[[2]int{x, y}]
			if !ok {
				continue
			}
			dist := func(hd float64) float64 {
				d := math.Mod(hd-idx+pathLen, pathLen)
				if d < 0 {
					d += pathLen
				}
				return 1 - smoothstep01(0, dotMatrixTrailSpan, d)
			}
			trail := math.Max(dist(head), 0.55*dist(head2))
			// Dim baseline keeps the path shape readable; the moving tail
			// reaches full peak opacity.
			level := 0.12 + 0.82*clamp01(trail)
			g.set(x, y, true, level)
		}
	}
	return g
}

// approvalGrid: slow concentric diamond pulse on a 6x4 grid.
func approvalGrid(phase float64) *dotGrid {
	const w, h = 6, 4
	g := newDotGrid(w, h)
	pulsePhase := phase * 0.55 // waiting is slower and calmer than thinking
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if !patternPresent("diamond", x, y, w, h) {
				continue
			}
			dx := (float64(x) - float64(w-1)/2) / (float64(w) / 2)
			dy := (float64(y) - float64(h-1)/2) / (float64(h) / 2)
			r := math.Sqrt(dx*dx + dy*dy)
			pulse := 0.5 + 0.5*math.Cos(pulsePhase-r*1.8)
			level := 0.14 + 0.68*smoothstep01(0.20, 1.0, pulse)
			g.set(x, y, true, level)
		}
	}
	return g
}

func dotMatrixGridFor(mode dotMatrixMode, phase float64) *dotGrid {
	switch mode {
	case dotMatrixPending:
		return pendingGrid(phase)
	case dotMatrixApproval:
		return approvalGrid(phase)
	default:
		return thinkingGrid(phase)
	}
}

// dotMatrixPalette maps the theme's background/subtle -> primary/accent into
// the three opacity tiers used by the alpha-free terminal fallback.
type dotMatrixPalette struct {
	base, mid, peak [3]int
}

func dotMatrixPaletteFor(s styles.Styles) dotMatrixPalette {
	bg, ok := parseHexColor(s.Background)
	if !ok {
		bg = [3]int{30, 30, 30}
	}
	subtle, ok := parseHexColor(s.SubtleColor)
	if !ok {
		subtle = [3]int{92, 92, 92}
	}
	primary, ok := parseHexColor(s.Primary)
	if !ok {
		primary = [3]int{110, 168, 254}
	}
	accent, ok := parseHexColor(s.Accent)
	if !ok {
		accent = primary
	}
	low := mixRGB(bg, subtle, 0.55)
	return dotMatrixPalette{
		base: mixRGB(low, primary, dotMatrixBaseAlpha),
		mid:  mixRGB(low, primary, dotMatrixMidAlpha),
		peak: mixRGB(low, accent, dotMatrixPeakAlpha),
	}
}

func mixRGB(a, b [3]int, t float64) [3]int {
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	var out [3]int
	for i := 0; i < 3; i++ {
		out[i] = int(float64(a[i]) + (float64(b[i])-float64(a[i]))*t + 0.5)
	}
	return out
}

func rgbHex(c [3]int) string {
	return fmt.Sprintf("#%02x%02x%02x", c[0], c[1], c[2])
}

func (p dotMatrixPalette) colorFor(level float64) string {
	level = clamp01(level)
	if level <= 0.5 {
		return rgbHex(mixRGB(p.base, p.mid, smoothstep01(0, 0.5, level)))
	}
	return rgbHex(mixRGB(p.mid, p.peak, smoothstep01(0.5, 1.0, level)))
}

// dotMatrixColorEnabled reports whether the terminal can render the truecolor
// alpha-blended frames. Low color depth / NO_COLOR uses glyph weights instead.
func dotMatrixColorEnabled() bool {
	if strings.TrimSpace(os.Getenv("NO_COLOR")) != "" {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("TERM")), "dumb") {
		return false
	}
	p := lipgloss.ColorProfile()
	return p != termenv.Ascii && p != termenv.ANSI
}

// renderDotMatrix renders a single loader frame for the current theme and
// terminal color capability.
func renderDotMatrix(mode dotMatrixMode, phase float64, s styles.Styles) string {
	return renderDotMatrixStyled(mode, phase, s, dotMatrixColorEnabled(), 0)
}

// renderDotMatrixStyled is the pure renderer used by tests. maxCols > 0
// truncates the output to at most that many terminal cells (0 = natural width,
// negative = empty).
func renderDotMatrixStyled(mode dotMatrixMode, phase float64, s styles.Styles, color bool, maxCols int) string {
	if maxCols < 0 {
		return ""
	}
	g := dotMatrixGridFor(mode, phase)
	cells := g.w / 2 // one Braille cell covers 2 dot columns
	if maxCols > 0 && maxCols < cells {
		cells = maxCols
	}
	if cells <= 0 {
		return ""
	}
	if !color {
		return renderDotMatrixGlyphs(g, cells)
	}
	pal := dotMatrixPaletteFor(s)
	var b strings.Builder
	for c := 0; c < cells; c++ {
		x0 := c * 2
		bits := rune(0)
		maxLevel := 0.0
		present := false
		setBit := func(x, y int, bit rune) {
			cell := g.at(x, y)
			if !cell.present {
				return
			}
			present = true
			bits |= bit
			if cell.level > maxLevel {
				maxLevel = cell.level
			}
		}
		setBit(x0, 0, 0x01)
		setBit(x0, 1, 0x02)
		setBit(x0, 2, 0x04)
		setBit(x0, 3, 0x40)
		setBit(x0+1, 0, 0x08)
		setBit(x0+1, 1, 0x10)
		setBit(x0+1, 2, 0x20)
		setBit(x0+1, 3, 0x80)
		if !present || bits == 0 {
			b.WriteRune('\u2800')
			continue
		}
		ch := string(rune(0x2800 + bits))
		b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(pal.colorFor(maxLevel))).Render(ch))
	}
	return b.String()
}

// renderDotMatrixGlyphs is the NO_COLOR / low-color-depth fallback: one glyph
// per dot cell with distinct visual weights (· / • / ●).
func renderDotMatrixGlyphs(g *dotGrid, cells int) string {
	var b strings.Builder
	for c := 0; c < cells; c++ {
		x0 := c * 2
		maxLevel := 0.0
		present := false
		for y := 0; y < g.h; y++ {
			for _, x := range []int{x0, x0 + 1} {
				cell := g.at(x, y)
				if !cell.present {
					continue
				}
				present = true
				if cell.level > maxLevel {
					maxLevel = cell.level
				}
			}
		}
		if !present {
			b.WriteByte(' ')
			continue
		}
		switch {
		case maxLevel >= 0.68:
			b.WriteRune('●')
		case maxLevel >= 0.30:
			b.WriteRune('•')
		default:
			b.WriteRune('·')
		}
	}
	return b.String()
}
