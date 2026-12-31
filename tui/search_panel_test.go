package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/lipgloss"

	"github.com/xichan96/majortom/internal/app/agent"
)

// TestSearchPanelRender covers the /search panel: the hint before a query runs, the hits with
// their snippet, the partial-results notice, and the width clamp.
func TestSearchPanelRender(t *testing.T) {
	st := stylesFromDefault()

	empty := renderSessionSearch(sessionSearchState{}, 60, st)
	if !strings.Contains(empty, "search") || !strings.Contains(empty, "press enter") {
		t.Fatalf("unsearched panel missing the hint:\n%s", empty)
	}

	s := sessionSearchState{
		query:    "needle",
		searched: true,
		hits: []agent.SearchHit{
			{SessionID: "s1", Title: "Spill writer", Field: "response", Snippet: "the needle is here"},
			{SessionID: "s2", Field: "prompt", Snippet: "another needle"},
		},
		total:    2,
		complete: true,
	}
	out := renderSessionSearch(s, 60, st)
	for _, want := range []string{"needle", "Spill writer", "response", "the needle is here", "s2"} {
		if !strings.Contains(out, want) {
			t.Fatalf("panel missing %q:\n%s", want, out)
		}
	}
	for _, ln := range strings.Split(out, "\n") {
		if lipgloss.Width(ln) > 60 {
			t.Fatalf("panel line exceeds width: %q", ln)
		}
	}

	s.complete = false
	if out := renderSessionSearch(s, 60, st); !strings.Contains(out, "partial") {
		t.Fatalf("incomplete panel should say the results may be partial:\n%s", out)
	}

	s.hits = nil
	if out := renderSessionSearch(s, 60, st); !strings.Contains(out, "no matching") {
		t.Fatalf("empty result set should say so:\n%s", out)
	}
}

// TestSearchPanelKeys covers the panel's key handling: typing edits the query, enter runs the
// search, and esc closes the panel.
func TestSearchPanelKeys(t *testing.T) {
	rt := newSteerTestRuntime(t, "http://127.0.0.1:1/v1")
	m := newModel(context.Background(), rt, make(chan approvalReq), false)
	m.search = &sessionSearchState{}

	for _, r := range "needle" {
		if consumed, _ := m.handleSearchKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}); !consumed {
			t.Fatalf("key %q should be consumed by the search panel", r)
		}
	}
	if got := m.search.query; got != "needle" {
		t.Fatalf("query = %q, want needle", got)
	}

	// enter with no results yet runs the query against the store.
	if consumed, cmd := m.handleSearchKey(tea.KeyMsg{Type: tea.KeyEnter}); !consumed || cmd != nil {
		t.Fatalf("enter should run the search in place: consumed=%v cmd=%v", consumed, cmd)
	}
	if !m.search.searched {
		t.Fatal("enter should mark the panel as searched")
	}

	// backspace trims the query.
	if consumed, _ := m.handleSearchKey(tea.KeyMsg{Type: tea.KeyBackspace}); !consumed {
		t.Fatal("backspace should be consumed")
	}
	if got := m.search.query; got != "needl" {
		t.Fatalf("query = %q, want needl", got)
	}

	if consumed, _ := m.handleSearchKey(tea.KeyMsg{Type: tea.KeyEsc}); !consumed {
		t.Fatal("esc should be consumed")
	}
	if m.search != nil {
		t.Fatal("esc should close the search panel")
	}
	if last := m.messages[len(m.messages)-1]; last.Content != "Search cancelled." {
		t.Fatalf("last message = %q, want the cancel notice", last.Content)
	}
}

// TestSearchPanelResumesSelectedHit covers enter on a highlighted hit: the panel closes and a
// resume command is returned for that session.
func TestSearchPanelResumesSelectedHit(t *testing.T) {
	rt := newSteerTestRuntime(t, "http://127.0.0.1:1/v1")
	m := newModel(context.Background(), rt, make(chan approvalReq), false)
	m.search = &sessionSearchState{
		query:    "needle",
		searched: true,
		hits: []agent.SearchHit{
			{SessionID: "s1", Field: "response"},
			{SessionID: "s2", Field: "prompt"},
		},
		total: 2,
	}
	if consumed, _ := m.handleSearchKey(tea.KeyMsg{Type: tea.KeyDown}); !consumed {
		t.Fatal("down should be consumed")
	}
	if m.search.selected != 1 {
		t.Fatalf("selected = %d, want 1", m.search.selected)
	}
	consumed, cmd := m.handleSearchKey(tea.KeyMsg{Type: tea.KeyEnter})
	if !consumed || cmd == nil {
		t.Fatalf("enter on a hit should return a resume command: consumed=%v cmd=%v", consumed, cmd)
	}
	if m.search != nil {
		t.Fatal("the panel should close after picking a hit")
	}
	msg, ok := cmd().(searchResumedMsg)
	if !ok {
		t.Fatalf("command returned %T, want searchResumedMsg", cmd())
	}
	// s2 does not exist in this runtime, so the resume reports an error instead of panicking.
	if msg.err == nil {
		t.Fatal("resuming a missing session should surface an error")
	}
	m.applySearchResume(msg)
	if last := m.messages[len(m.messages)-1]; last.Role != "error" {
		t.Fatalf("last message = %+v, want an error", last)
	}
}

// TestSearchCommandOpensPanel covers /search being dispatched as a local command, with and
// without an inline query.
func TestSearchCommandOpensPanel(t *testing.T) {
	rt := newSteerTestRuntime(t, "http://127.0.0.1:1/v1")
	m := newModel(context.Background(), rt, make(chan approvalReq), false)

	if handled, _ := m.handleLocalCommand("/search"); !handled {
		t.Fatal("/search should be handled")
	}
	if m.search == nil {
		t.Fatal("/search should open the panel")
	}
	if m.search.searched {
		t.Fatal("a bare /search should not run a query yet")
	}

	m.search = nil
	if handled, _ := m.handleLocalCommand("/search needle"); !handled {
		t.Fatal("/search with a query should be handled")
	}
	if m.search == nil || m.search.query != "needle" {
		t.Fatalf("panel = %+v, want the inline query", m.search)
	}
	if !m.search.searched {
		t.Fatal("an inline query should run immediately")
	}
}
