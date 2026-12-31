package tui

import (
	"fmt"
	"strings"

	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/lipgloss"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/tui/styles"
)

// Full-text session search panel (docs/designs/harness-borrowing.md §3.2 P2).
//
// /search opens a panel that queries the persisted sessions through the same index the web
// console uses (agent.SearchSessions). Typing edits the query, enter runs it (or resumes the
// highlighted hit), ↑/↓ pick a hit and esc closes the panel. The panel is a thin shell around
// the store query — the index itself lives in adapters/store.

// sessionSearchState is the interactive /search panel state.
type sessionSearchState struct {
	query    string
	selected int
	// hits are the current results, in rank order.
	hits []agent.SearchHit
	// total is the number of matches before the result limit.
	total int
	// complete is false when the index had not finished catching up with the session files.
	complete bool
	// searched reports whether a query has been run yet, so an empty panel shows a hint
	// instead of "no matches".
	searched bool
	// err is the last query error, shown in place of the results.
	err string
}

// selectedHit returns the highlighted hit.
func (s *sessionSearchState) selectedHit() (agent.SearchHit, bool) {
	if s == nil || s.selected < 0 || s.selected >= len(s.hits) {
		return agent.SearchHit{}, false
	}
	return s.hits[s.selected], true
}

// runSearch executes the panel's query against the local store and stores the results.
func (m *model) runSearch() {
	if m.search == nil {
		return
	}
	m.search.searched = true
	m.search.selected = 0
	m.search.err = ""
	m.search.hits = nil
	m.search.total = 0
	m.search.complete = true
	if m.rt == nil || m.rt.Store == nil {
		m.search.err = "session store not initialized"
		m.refreshBottom()
		return
	}
	res := agent.SearchSessions(m.rt.Store, m.search.query, nil, 20)
	m.search.hits = res.Hits
	m.search.total = res.Total
	m.search.complete = res.Complete
	m.refreshBottom()
}

// handleSearchKey updates the panel for one key press. It returns whether the key was consumed
// and the command to run (resuming a session).
func (m *model) handleSearchKey(msg tea.KeyMsg) (bool, tea.Cmd) {
	if m.search == nil {
		return false, nil
	}
	switch msg.Type {
	case tea.KeyUp:
		if m.search.selected > 0 {
			m.search.selected--
		}
		m.refreshBottom()
		return true, nil
	case tea.KeyDown:
		if m.search.selected < len(m.search.hits)-1 {
			m.search.selected++
		}
		m.refreshBottom()
		return true, nil
	case tea.KeyBackspace:
		if m.search.query != "" {
			r := []rune(m.search.query)
			m.search.query = string(r[:len(r)-1])
		}
		m.refreshBottom()
		return true, nil
	case tea.KeyRunes:
		m.search.query += string(msg.Runes)
		m.refreshBottom()
		return true, nil
	}
	switch msg.String() {
	case "ctrl+u":
		m.search.query = ""
		m.refreshBottom()
		return true, nil
	case "enter":
		if hit, ok := m.search.selectedHit(); ok && m.search.searched {
			m.search = nil
			m.refreshBottom()
			return true, m.resumeSessionCmd(hit.SessionID)
		}
		m.runSearch()
		return true, nil
	case "esc", "escape", "ctrl+c":
		m.search = nil
		m.messages = append(m.messages, chatMessage{Role: "system", Content: "Search cancelled."})
		m.refreshBottom()
		return true, nil
	}
	return true, nil
}

// renderSessionSearch renders the /search panel.
func renderSessionSearch(s sessionSearchState, width int, st styles.Styles) string {
	contentWidth := width - 4
	if contentWidth > 88 {
		contentWidth = 88
	}
	if contentWidth < 20 {
		contentWidth = 20
	}
	pad := "  "
	rule := pad + st.Subtle.Render(strings.Repeat("─", contentWidth))
	title := "Search sessions"
	hint := "enter search / resume · ↑/↓ select · esc cancel"
	header := pad + st.Dialog.Title.Render(title) + "  " + st.Subtle.Render(truncateDisplay(hint, contentWidth-lipgloss.Width(title)-4))
	queryLine := pad + st.Subtle.Render("query: ") + lipgloss.NewStyle().Foreground(st.Foreground).Render(truncateDisplay(s.query, contentWidth-10))
	if s.query == "" {
		queryLine = pad + st.Subtle.Render(truncateDisplay("query: type to search session bodies…", contentWidth))
	}
	lines := []string{header, queryLine, rule}
	switch {
	case s.err != "":
		lines = append(lines, pad+st.Muted.Render(truncateDisplay("search failed: "+s.err, contentWidth)))
	case !s.searched:
		lines = append(lines, pad+st.Muted.Render("(press enter to search)"))
	case len(s.hits) == 0:
		lines = append(lines, pad+st.Muted.Render("(no matching sessions)"))
	default:
		const limit = 8
		start := 0
		if s.selected >= limit {
			start = s.selected - limit + 1
		}
		if start+limit > len(s.hits) {
			start = len(s.hits) - limit
		}
		if start < 0 {
			start = 0
		}
		end := start + limit
		if end > len(s.hits) {
			end = len(s.hits)
		}
		for i := start; i < end; i++ {
			hit := s.hits[i]
			label := hit.Title
			if strings.TrimSpace(label) == "" {
				label = hit.SessionID
			}
			line := truncateDisplay(fmt.Sprintf("%d. %s  [%s]", i+1, label, hit.Field), contentWidth-4)
			if i == s.selected {
				marker := lipgloss.NewStyle().Foreground(st.Primary).Bold(true).Render("› ")
				lines = append(lines, pad+marker+st.Dialog.SelectedItem.Render(line))
			} else {
				lines = append(lines, pad+"  "+st.Dialog.NormalItem.Render(line))
			}
			if snippet := strings.TrimSpace(hit.Snippet); snippet != "" {
				lines = append(lines, pad+"    "+st.Subtle.Render(truncateDisplay(snippet, contentWidth-6)))
			}
		}
		if len(s.hits) > limit {
			lines = append(lines, pad+st.Subtle.Render(fmt.Sprintf("… %d/%d matches", len(s.hits), s.total)))
		}
		if !s.complete {
			lines = append(lines, pad+st.Subtle.Render("(index still catching up — results may be partial)"))
		}
	}
	lines = append(lines, rule)
	return strings.Join(lines, "\n")
}
