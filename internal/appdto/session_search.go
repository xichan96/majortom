package appdto

// Session full-text search (docs/designs/harness-borrowing.md §3.2 P1).
//
// The index is a derived artefact kept beside the session files: it can be deleted at any
// time and rebuilt. A query is a whitespace-separated term list; every term must match
// (AND) in at least one of the searched fields.

// Search field names. They match the harness' six semantic fields; tool-result and
// thinking are off by default (thinking is not persisted, tool results are noisy).
const (
	SearchFieldTitle      = "title"
	SearchFieldPrompt     = "prompt"
	SearchFieldResponse   = "response"
	SearchFieldToolCall   = "tool-call"
	SearchFieldThinking   = "thinking"
	SearchFieldToolResult = "tool-result"
)

// DefaultSearchFields is the field set used when a query does not name any.
var DefaultSearchFields = []string{
	SearchFieldTitle,
	SearchFieldPrompt,
	SearchFieldResponse,
	SearchFieldToolCall,
}

// AllSearchFields lists every field a caller may ask for, in display order.
var AllSearchFields = []string{
	SearchFieldTitle,
	SearchFieldPrompt,
	SearchFieldResponse,
	SearchFieldToolCall,
	SearchFieldThinking,
	SearchFieldToolResult,
}

// SearchHighlight is a half-open [Start, End) range of UTF-16 code units inside a snippet.
// UTF-16 offsets match JavaScript's String.prototype.slice, so the web console can slice the
// snippet directly; the TUI converts them to runes before rendering.
type SearchHighlight struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// SearchHit is one matching session. Snippet is the best-scoring window of the best field,
// Highlight lists the matched terms inside it.
type SearchHit struct {
	SessionID string            `json:"session_id"`
	Title     string            `json:"title,omitempty"`
	Preview   string            `json:"preview,omitempty"`
	Updated   string            `json:"updated,omitempty"`
	Field     string            `json:"field"`
	Snippet   string            `json:"snippet"`
	Highlight []SearchHighlight `json:"highlight,omitempty"`
	Score     float64           `json:"score"`
}

// SearchResult is the response of a session search. Complete is false when the query
// returned before the index finished catching up with the session files.
type SearchResult struct {
	Query    string      `json:"query"`
	Fields   []string    `json:"fields"`
	Hits     []SearchHit `json:"hits"`
	Total    int         `json:"total"`
	Complete bool        `json:"complete"`
}
