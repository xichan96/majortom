package tui

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"

	"github.com/xichan96/majortom/internal/app/agent"
)

// Remote TUI side of the /search panel: the panel state and renderer are shared with the local
// TUI (search_panel.go); only the query transport differs — the remote client asks the server's
// session index over HTTP (docs/designs/harness-borrowing.md §3.2 P2).

// fetchSessionsCmd loads the session list for the /resume picker.
func (m *remoteModel) fetchSessionsCmd(query string) tea.Cmd {
	return func() tea.Msg {
		resp, err := http.Get(m.baseURL + "/api/sessions")
		if err != nil {
			return remoteSessionsMsg{err: err, query: query}
		}
		defer resp.Body.Close()
		var out struct {
			Sessions []agent.SessionMeta `json:"sessions"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			return remoteSessionsMsg{err: err, query: query}
		}
		return remoteSessionsMsg{sessions: out.Sessions, query: query}
	}
}

// remoteSearchMsg carries the result of a full-text search requested by the /search panel.
type remoteSearchMsg struct {
	result agent.SearchResult
	err    error
}

// openSearchCmd opens the /search panel and, when the command carried a query, runs it.
func (m *remoteModel) openSearchCmd(query string) tea.Cmd {
	m.search = &sessionSearchState{query: query}
	if strings.TrimSpace(query) == "" {
		return nil
	}
	return m.searchSessionsCmd(query)
}

// searchSessionsCmd runs a full-text query against the server's session index.
func (m *remoteModel) searchSessionsCmd(query string) tea.Cmd {
	return func() tea.Msg {
		resp, err := http.Get(m.baseURL + "/api/sessions/search?q=" + url.QueryEscape(query))
		if err != nil {
			return remoteSearchMsg{err: err}
		}
		defer resp.Body.Close()
		var out agent.SearchResult
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			return remoteSearchMsg{err: err}
		}
		return remoteSearchMsg{result: out}
	}
}

// applyRemoteSearch stores a search result in the panel.
func (m *remoteModel) applyRemoteSearch(msg remoteSearchMsg) {
	if m.search == nil {
		return
	}
	m.search.searched = true
	m.search.selected = 0
	if msg.err != nil {
		m.search.err = msg.err.Error()
		m.search.hits = nil
		m.search.total = 0
		return
	}
	m.search.err = ""
	m.search.hits = msg.result.Hits
	m.search.total = msg.result.Total
	m.search.complete = msg.result.Complete
}

// handleRemoteSearchKey updates the panel for one key press. It returns whether the key was
// consumed and the command to run (a query or a session switch).
func (m *remoteModel) handleRemoteSearchKey(msg tea.KeyMsg) (bool, tea.Cmd) {
	if m.search == nil {
		return false, nil
	}
	switch msg.Type {
	case tea.KeyUp:
		if m.search.selected > 0 {
			m.search.selected--
		}
		return true, nil
	case tea.KeyDown:
		if m.search.selected < len(m.search.hits)-1 {
			m.search.selected++
		}
		return true, nil
	case tea.KeyBackspace:
		if m.search.query != "" {
			r := []rune(m.search.query)
			m.search.query = string(r[:len(r)-1])
			m.search.selected = 0
		}
		return true, nil
	case tea.KeyRunes:
		m.search.query += string(msg.Runes)
		m.search.selected = 0
		return true, nil
	}
	switch msg.String() {
	case "ctrl+u":
		m.search.query = ""
		m.search.selected = 0
		return true, nil
	case "enter":
		if hit, ok := m.search.selectedHit(); ok && m.search.searched {
			m.search = nil
			return true, m.switchSessionCmd(hit.SessionID)
		}
		q := strings.TrimSpace(m.search.query)
		if q == "" {
			return true, nil
		}
		return true, m.searchSessionsCmd(q)
	case "esc", "escape", "ctrl+c":
		m.search = nil
		return true, m.emit(chatMessage{Role: "system", Content: "Search cancelled."})
	}
	return true, nil
}
