package tui

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/lipgloss"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/x/ansi"
	"github.com/xichan96/majortom/tui/styles"
)

// Startup intro animation, mirroring variant A (Teletype) of
// docs/prototypes/welcome-intro.html: "GROUND CONTROL TO MAJOR TOM" types out,
// an underline sweeps beneath it, then the regular welcome banner fades in
// line by line. Any key skips straight to the banner.
const (
	welcomeIntroTickInterval = 30 * time.Millisecond
	welcomeIntroTypeStartMs  = 420.0
	welcomeIntroPerCharMs    = 46.0
	welcomeIntroHoldMs       = 520.0
	welcomeIntroFadeMs       = 420.0
	welcomeIntroStaggerMs    = 90.0
	welcomeIntroUnderlineMs  = 280.0
	welcomeIntroBlinkMs      = 430.0
	welcomeIntroTotalMs      = 3260.0
)

const welcomeIntroPhrase = "GROUND CONTROL TO MAJOR TOM"

var (
	welcomeIntroGold  = [3]int{0xFF, 0xE2, 0xA1}
	welcomeIntroGold2 = [3]int{0xFF, 0xC4, 0x6B}
	welcomeIntroAmber = [3]int{0xFF, 0x9A, 0x45}
)

type welcomeIntroState struct {
	played  bool
	active  bool
	started time.Time
}

type introTickMsg struct{}

func introTick() tea.Cmd {
	return tea.Tick(welcomeIntroTickInterval, func(time.Time) tea.Msg { return introTickMsg{} })
}

func introWithClear() tea.Cmd {
	return tea.Sequence(func() tea.Msg { return tea.ClearScreen() }, introTick())
}

func welcomeIntroFinished(started time.Time) bool {
	return time.Since(started) >= time.Duration(welcomeIntroTotalMs)*time.Millisecond
}

func introBackgroundColor(s *styles.Styles) [3]int {
	if bg, ok := parseHexColor(s.Background); ok {
		return bg
	}
	return [3]int{30, 30, 30}
}

// renderWelcomeIntro renders one frame of the Teletype intro at elapsed time
// since it started. At the end of the animation it returns the regular
// welcome banner so the transition has no visual jump.
func renderWelcomeIntro(elapsed time.Duration, subtitle, location string, width int, s *styles.Styles) string {
	t := float64(elapsed.Milliseconds())
	if t >= welcomeIntroTotalMs {
		return renderWelcomeBanner(subtitle, location, width, s)
	}

	phrase := []rune(welcomeIntroPhrase)
	lenPhrase := float64(len(phrase))
	typeEnd := welcomeIntroTypeStartMs + lenPhrase*welcomeIntroPerCharMs
	holdEnd := typeEnd + welcomeIntroHoldMs
	fadeEnd := holdEnd + welcomeIntroFadeMs
	bannerStart := fadeEnd

	n := int(math.Floor((t - welcomeIntroTypeStartMs) / welcomeIntroPerCharMs))
	if n < 0 {
		n = 0
	}
	if n > len(phrase) {
		n = len(phrase)
	}
	fadeOp := 1 - smoothstep01(holdEnd, fadeEnd, t)
	blinkOn := int(math.Floor(t/welcomeIntroBlinkMs))%2 == 0
	bg := introBackgroundColor(s)

	lines := make([]string, 3)
	if fadeOp > 0.01 {
		var b strings.Builder
		b.WriteString("  ")
		if t < welcomeIntroTypeStartMs {
			if blinkOn {
				col := mixRGB(bg, welcomeIntroGold2, fadeOp)
				b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(rgbHex(col))).Render("▌"))
			} else {
				b.WriteByte(' ')
			}
		} else {
			for i := 0; i < n; i++ {
				base := mixRGB(welcomeIntroGold, welcomeIntroAmber, float64(i)/(lenPhrase-1))
				col := mixRGB(bg, base, fadeOp)
				b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(rgbHex(col))).Bold(true).Render(string(phrase[i])))
			}
			if blinkOn {
				col := mixRGB(bg, welcomeIntroGold2, fadeOp)
				b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(rgbHex(col))).Render("▌"))
			}
		}
		lines[0] = clipIntroLine(b.String(), width)
	}

	if t >= typeEnd && fadeOp > 0.01 {
		prog := clamp01((t - typeEnd) / welcomeIntroUnderlineMs)
		if w := int(math.Floor(prog * lenPhrase)); w > 0 {
			col := mixRGB(bg, welcomeIntroGold2, fadeOp*0.55)
			line := "  " + lipgloss.NewStyle().Foreground(lipgloss.Color(rgbHex(col))).Render(strings.Repeat("─", w))
			lines[1] = clipIntroLine(line, width)
		}
	}

	for i := 0; i < 3; i++ {
		op := smoothstep01(0, 1, (t-(bannerStart+float64(i)*welcomeIntroStaggerMs))/welcomeIntroFadeMs)
		if op > 0.005 {
			lines[i] = introBannerLine(i, subtitle, location, width, s, op)
		}
	}

	return strings.Join(lines, "\n")
}

var introLogoRows = []string{
	"  ▗█▖  ",
	" ▐███▌ ",
	"▄▀░█░▀▄",
}

// introBannerLine renders one line of the welcome banner with its colors
// blended toward the theme background by alpha (terminals have no opacity).
func introBannerLine(row int, subtitle, location string, width int, s *styles.Styles, alpha float64) string {
	const pad, gap = "  ", "  "
	bg := introBackgroundColor(s)
	logoW := lipgloss.Width(introLogoRows[0])
	textWidth := width - lipgloss.Width(pad) - logoW - lipgloss.Width(gap) - 2
	if textWidth < 12 {
		textWidth = 12
	}
	primary, ok := parseHexColor(s.Primary)
	if !ok {
		primary = [3]int{0x6E, 0xA8, 0xFE}
	}
	muted, ok := parseHexColor(s.MutedColor)
	if !ok {
		muted = [3]int{0x8B, 0x8B, 0x96}
	}
	brand := renderIntroText("majortom "+majortomVersion, primary, bg, true, alpha)
	subLine := ""
	if strings.TrimSpace(subtitle) != "" {
		subLine = renderIntroText(truncateDisplay(strings.TrimSpace(subtitle), textWidth), muted, bg, false, alpha)
	}
	locLine := ""
	if strings.TrimSpace(location) != "" {
		locLine = renderIntroText(truncateDisplay(strings.TrimSpace(location), textWidth), muted, bg, false, alpha)
	}
	info := []string{brand, subLine, locLine}
	line := pad + introLogoRow(row, bg, alpha) + gap + info[row]
	return clipIntroLine(line, width)
}

// introLogoRow mirrors renderLogo's warm gold→amber gradient, blended toward
// the theme background by alpha.
func introLogoRow(row int, bg [3]int, alpha float64) string {
	runes := []rune(introLogoRows[row])
	center := float64(len(runes)-1) / 2
	rowStops := [][2][3]int{
		{{0xFF, 0xE2, 0xA1}, {0xFF, 0xC4, 0x6B}},
		{{0xFF, 0xC4, 0x6B}, {0xFF, 0x9A, 0x45}},
	}
	var b strings.Builder
	for i, ch := range runes {
		if ch == ' ' {
			b.WriteRune(' ')
			continue
		}
		var base [3]int
		if row == 2 {
			t := 1.0
			if center > 0 {
				dist := math.Abs(float64(i) - center)
				t = 1 - dist/center
			}
			base = mixRGB([3]int{0xFF, 0x3B, 0x1F}, [3]int{0xFF, 0xE0, 0x66}, t)
		} else {
			t := 0.0
			if len(runes) > 1 {
				t = float64(i) / float64(len(runes)-1)
			}
			stop := rowStops[0]
			if row < len(rowStops) {
				stop = rowStops[row]
			}
			base = mixRGB(stop[0], stop[1], t)
		}
		col := mixRGB(bg, base, alpha)
		b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(rgbHex(col))).Bold(true).Render(string(ch)))
	}
	return b.String()
}

func renderIntroText(text string, base, bg [3]int, bold bool, alpha float64) string {
	col := mixRGB(bg, base, alpha)
	st := lipgloss.NewStyle().Foreground(lipgloss.Color(rgbHex(col)))
	if bold {
		st = st.Bold(true)
	}
	return st.Render(text)
}

func clipIntroLine(line string, width int) string {
	if width > 0 && lipgloss.Width(line) > width {
		return ansi.Truncate(line, width, "")
	}
	return line
}

// welcomeIntroMarker 记录启动动效是否已经播放过：只有首次打开 TUI 才播。
const welcomeIntroMarker = "welcome-intro-seen"

// welcomeIntroSeenPath 返回动效标记文件路径（位于 majortom 主目录）。
func welcomeIntroSeenPath() string {
	home := strings.TrimSpace(os.Getenv("MAJORTOM_HOME"))
	if home == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		home = filepath.Join(user, ".majortom")
	}
	return filepath.Join(home, welcomeIntroMarker)
}

// welcomeIntroSeen 报告启动动效是否已经播放过。读取失败时按“已播放”处理，
// 避免每次启动都播一遍。
func welcomeIntroSeen() bool {
	p := welcomeIntroSeenPath()
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}

// markWelcomeIntroSeen 写入标记文件，之后启动不再播放动效。
func markWelcomeIntroSeen() {
	p := welcomeIntroSeenPath()
	if p == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return
	}
	_ = os.WriteFile(p, []byte("1\n"), 0o600)
}

// startIntro begins the startup animation once per process.
func (m *remoteModel) startIntro() tea.Cmd {
	m.intro.played = true
	m.intro.active = true
	m.intro.started = time.Now()
	markWelcomeIntroSeen()
	if m.needsClear {
		m.needsClear = false
		return introWithClear()
	}
	return introTick()
}

func (m *remoteModel) introView() string {
	loc := shortenHomePath(m.cwd)
	if loc != "" && m.branch != "" {
		loc += " (" + m.branch + ")"
	}
	return renderWelcomeIntro(time.Since(m.intro.started), m.welcomeSubtitle(), loc, m.width, &renderStyles)
}

func (m *remoteModel) handleIntroTick() (tea.Model, tea.Cmd) {
	if !m.intro.active {
		return m, nil
	}
	if welcomeIntroFinished(m.intro.started) {
		m.intro.active = false
		return m, m.welcomeCmd()
	}
	return m, introTick()
}

func (m *model) welcomeIntroView() string {
	subtitle, location := "", ""
	for _, msg := range m.messages {
		if msg.Role == "welcome" {
			subtitle, location = msg.Subtitle, msg.Content
			break
		}
	}
	return renderWelcomeIntro(time.Since(m.intro.started), subtitle, location, m.width, &m.styles)
}
