package store

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/xichan96/majortom/internal/appdto"
)

// ToolCall is one tool call in the conversation history.
type ToolCall struct {
	ID        string
	Name      string
	Arguments json.RawMessage
}

// Attachment is an image attachment carried by a user message (base64).
type Attachment struct {
	MimeType string `json:"mime_type"`
	Data     string `json:"data"`
}

// Msg is the conversation message structure shared by persistence and the UI protocol (decoupled from any model protocol).
type Msg struct {
	Role        string
	Content     string
	Attachments []Attachment `json:"Attachments,omitempty"`
	ToolCalls   []ToolCall
	ToolCallID  string
	ToolName    string
	IsError     bool
	StopReason  string
	Usage       *Usage
	// TurnID is the 32-hex turn identity stamped when the message is written
	// (docs/internals/inspector.md §3.4). Empty for messages written outside a
	// turn scope and for pre-existing history.
	TurnID string `json:"turn_id,omitempty"`
}

// Usage is the token usage of one model call.
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// SessionData is the session history persisted to sessions/<id>.json.
type SessionData struct {
	ID      string `json:"id"`
	Updated string `json:"updated"`
	Summary string `json:"summary,omitempty"`
	// Title is the user-assigned session name; empty means the list shows the derived preview.
	Title string `json:"title,omitempty"`
	// Workspace is the session-level working directory chosen via /cd; empty means the host default.
	Workspace string            `json:"workspace,omitempty"`
	Messages  []Msg             `json:"messages"`
	Goal      *appdto.GoalState `json:"goal,omitempty"`
}

// SessionMeta is the summary information of a session list entry.
type SessionMeta struct {
	ID      string    `json:"id"`
	Updated time.Time `json:"updated"`
	Turns   int       `json:"turns"`
	Preview string    `json:"preview"`
	// Title is the user-assigned name set via rename; empty falls back to Preview.
	Title string `json:"title,omitempty"`
}

// DisplayTitle returns the name shown in lists: the user-assigned title when set, else the
// derived preview of the first user message.
func (s SessionMeta) DisplayTitle() string {
	if strings.TrimSpace(s.Title) != "" {
		return s.Title
	}
	return s.Preview
}
