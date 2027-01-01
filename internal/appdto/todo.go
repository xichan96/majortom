package appdto

// TodoTask is one entry of a session's task list, mirroring the payload the
// cortex todo tool returns.
type TodoTask struct {
	ID         string `json:"id"`
	Content    string `json:"content"`
	ActiveForm string `json:"active_form,omitempty"`
	State      string `json:"state"` // pending / in_progress / completed / cancelled
	CreatedAt  string `json:"created_at,omitempty"`
	UpdatedAt  string `json:"updated_at,omitempty"`
}

// TodoState is the full task list snapshot of a session, emitted as a "todo"
// event so the TUI and web console can render the current checklist.
type TodoState struct {
	Tasks []TodoTask `json:"tasks"`
	Count int        `json:"count"`
}
