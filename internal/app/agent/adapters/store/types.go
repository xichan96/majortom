package store

import (
	"encoding/json"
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
}
