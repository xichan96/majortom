package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/lipgloss"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/x/ansi"
)

func TestRenderWelcomeIntroTeletypeFrames(t *testing.T) {
	st := stylesFromDefault()
	subtitle := "anthropic/ali-dsflash · manual"
	location := "~/project/majortom (main)"
	frame := func(ms int) string {
		return renderWelcomeIntro(time.Duration(ms)*time.Millisecond, subtitle, location, 100, &st)
	}

	// Before typing starts only the blinking cursor is shown.
	start := ansi.Strip(frame(0))
	if !strings.Contains(start, "▌") || strings.Contains(start, "GROUND") {
		t.Fatalf("frame at 0ms should show only the cursor, got:\n%s", start)
	}

	// Typing reveals the phrase progressively (46ms per char).
	mid := ansi.Strip(frame(int(welcomeIntroTypeStartMs + 10*welcomeIntroPerCharMs)))
	if !strings.Contains(mid, "GROUND CON") || strings.Contains(mid, "GROUND CONT") {
		t.Fatalf("frame at ~880ms should show 10 chars, got:\n%s", mid)
	}

	// After typing ends the underline sweeps under the full phrase.
	typeEnd := welcomeIntroTypeStartMs + float64(len([]rune(welcomeIntroPhrase)))*welcomeIntroPerCharMs
	typed := ansi.Strip(frame(int(typeEnd + welcomeIntroUnderlineMs)))
	if !strings.Contains(typed, welcomeIntroPhrase) {
		t.Fatalf("frame after typing missing phrase:\n%s", typed)
	}
	if got := strings.Count(typed, "─"); got != len([]rune(welcomeIntroPhrase)) {
		t.Fatalf("underline width = %d, want %d:\n%s", got, len([]rune(welcomeIntroPhrase)), typed)
	}

	// The banner fades in line by line and replaces the phrase.
	holdEnd := typeEnd + welcomeIntroHoldMs
	fadeEnd := holdEnd + welcomeIntroFadeMs
	bannerMid := ansi.Strip(frame(int(fadeEnd + 100)))
	if !strings.Contains(bannerMid, "majortom dev") {
		t.Fatalf("banner first line should have faded in:\n%s", bannerMid)
	}
	if strings.Contains(bannerMid, welcomeIntroPhrase) {
		t.Fatalf("phrase should be gone once banner fades in:\n%s", bannerMid)
	}
	if strings.Contains(bannerMid, "~/project/majortom") {
		t.Fatalf("banner third line should not have started yet:\n%s", bannerMid)
	}

	// Once the animation completes it equals the regular welcome banner.
	final := frame(int(welcomeIntroTotalMs) + 100)
	want := renderWelcomeBanner(subtitle, location, 100, &st)
	if final != want {
		t.Fatalf("final intro frame differs from welcome banner\n got: %q\nwant: %q", final, want)
	}
}

func TestRenderWelcomeIntroFitsWidth(t *testing.T) {
	st := stylesFromDefault()
	for _, width := range []int{30, 45, 100} {
		for _, ms := range []int{0, 880, 2034, 2794, 3500} {
			out := renderWelcomeIntro(time.Duration(ms)*time.Millisecond, "anthropic/ali-dsflash · manual", "~/project/majortom (main)", width, &st)
			for _, ln := range strings.Split(out, "\n") {
				if w := lipgloss.Width(ln); w > width {
					t.Fatalf("width %d frame %dms line exceeds width (%d): %q", width, ms, w, ln)
				}
			}
		}
	}
}

func TestLocalWelcomeIntroFlow(t *testing.T) {
	rt := newSteerTestRuntime(t, "http://127.0.0.1:1")
	m := newModel(context.Background(), rt, make(chan approvalReq), false)

	m.Init()
	if !m.intro.active || !m.intro.played {
		t.Fatal("Init should start the welcome intro")
	}
	if !strings.Contains(ansi.Strip(m.View()), "▌") {
		t.Fatalf("intro view should render animation:\n%s", m.View())
	}

	// While the intro is active, the welcome banner must not be flushed to scrollback.
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if m.printed != 0 {
		t.Fatalf("welcome printed during intro: printed = %d", m.printed)
	}

	// Completing the intro flushes the welcome banner and restores the input view.
	m.intro.started = time.Now().Add(-4 * time.Second)
	if _, cmd := m.Update(introTickMsg{}); cmd == nil {
		t.Fatal("expected welcome print command when intro finishes")
	}
	if m.intro.active || m.printed != 1 {
		t.Fatalf("after intro: active=%v printed=%d", m.intro.active, m.printed)
	}
	inputView := ansi.Strip(m.View())
	if !strings.Contains(inputView, "›") {
		t.Fatalf("expected input view after intro:\n%s", inputView)
	}
}

func TestLocalWelcomeIntroSkippedByKey(t *testing.T) {
	rt := newSteerTestRuntime(t, "http://127.0.0.1:1")
	m := newModel(context.Background(), rt, make(chan approvalReq), false)
	m.Init()
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if m.intro.active {
		t.Fatal("key should skip the intro")
	}
	if m.printed != 1 {
		t.Fatalf("welcome banner not printed after skip: printed = %d", m.printed)
	}
	if got := m.input.Value(); got != "" {
		t.Fatalf("skipping key should be consumed, input = %q", got)
	}
}

func TestRemoteWelcomeIntroFlow(t *testing.T) {
	m := newRemoteModel("http://127.0.0.1:1", "s1")
	m.width, m.height = 100, 30
	m.sized, m.ready = true, true
	m.provider, m.model, m.mode = "anthropic", "ali-dsflash", "manual"
	m.cwd, m.branch = "/Users/tester/project/majortom", "main"

	if cmd := m.welcomeCmd(); cmd == nil {
		t.Fatal("expected intro tick command")
	}
	if !m.intro.active || !m.intro.played || m.welcomed {
		t.Fatalf("unexpected intro state: %+v welcomed=%v", m.intro, m.welcomed)
	}
	if m.needsClear {
		t.Fatal("initial clear should be consumed when the intro starts")
	}
	if !strings.Contains(ansi.Strip(m.View()), "▌") {
		t.Fatalf("intro view should render animation:\n%s", m.View())
	}

	m.intro.started = time.Now().Add(-4 * time.Second)
	if _, cmd := m.Update(introTickMsg{}); cmd == nil {
		t.Fatal("expected welcome print command when intro finishes")
	}
	if m.intro.active || !m.welcomed {
		t.Fatalf("after intro: active=%v welcomed=%v", m.intro.active, m.welcomed)
	}
}

func TestRemoteWelcomeIntroSkipAndClear(t *testing.T) {
	m := newRemoteModel("http://127.0.0.1:1", "s1")
	m.width, m.height = 100, 30
	m.sized, m.ready = true, true
	m.welcomeCmd()
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}}); cmd == nil {
		t.Fatal("skipping intro should print the welcome")
	}
	if m.intro.active || !m.welcomed {
		t.Fatalf("after key skip: active=%v welcomed=%v", m.intro.active, m.welcomed)
	}

	// /clear must not replay the startup animation.
	m.Update(remoteMsg{"type": "event", "kind": "cleared"})
	m.Update(remoteMsg{"type": "ready", "session_id": "s1", "provider": "anthropic", "model": "ali-dsflash", "role": "ops", "approval_mode": "manual"})
	if m.intro.active {
		t.Fatal("cleared session should not replay intro")
	}
	if !m.welcomed {
		t.Fatal("welcome should be printed after clear+ready")
	}
}
