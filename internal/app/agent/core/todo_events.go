package core

import (
	"encoding/json"
	"strings"

	"github.com/xichan96/majortom/internal/appdto"
)

// todoStateFromResult parses the task snapshot a todo tool call returns. The
// cortex tool accepts either a map or a JSON string (hosts may serialize the
// result), so both shapes are handled; a result without a "tasks" field (an
// error wrapper, or an older tool build) yields ok=false and no event.
func todoStateFromResult(out any) (appdto.TodoState, bool) {
	var raw []byte
	switch v := out.(type) {
	case string:
		raw = []byte(strings.TrimSpace(v))
	case []byte:
		raw = v
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return appdto.TodoState{}, false
		}
		raw = b
	}
	if len(raw) == 0 {
		return appdto.TodoState{}, false
	}
	var payload struct {
		Tasks *[]appdto.TodoTask `json:"tasks"`
		Count int                `json:"count"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil || payload.Tasks == nil {
		return appdto.TodoState{}, false
	}
	state := appdto.TodoState{Tasks: *payload.Tasks, Count: len(*payload.Tasks)}
	if state.Tasks == nil {
		state.Tasks = []appdto.TodoTask{}
	}
	return state, true
}

// emitTodoEvent publishes the session's task list after a todo tool call so
// the TUI and web console can render the checklist. It is a no-op for any
// other tool and for results that do not carry a snapshot.
func (rt *Runtime) emitTodoEvent(name string, out any, err error) {
	if rt == nil || rt.Agent == nil || name != "todo" || err != nil || toolResultIsError(out) {
		return
	}
	state, ok := todoStateFromResult(out)
	if !ok {
		return
	}
	rt.Agent.emit(Event{Type: "todo", Content: todoStateMarkdown(state), Todo: &state})
}

// todoStateMarkdown renders the checklist for hosts that only show text (the
// plain-text output and the TUI transcript).
func todoStateMarkdown(state appdto.TodoState) string {
	if len(state.Tasks) == 0 {
		return "Todo list is empty."
	}
	var b strings.Builder
	b.WriteString("Todo list:\n")
	for _, t := range state.Tasks {
		b.WriteString("- [")
		b.WriteString(todoStateMark(t.State))
		b.WriteString("] ")
		b.WriteString(t.Content)
		if t.State == "in_progress" && t.ActiveForm != "" && t.ActiveForm != t.Content {
			b.WriteString(" (")
			b.WriteString(t.ActiveForm)
			b.WriteString(")")
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func todoStateMark(state string) string {
	switch state {
	case "completed":
		return "x"
	case "in_progress":
		return "~"
	case "cancelled":
		return "-"
	default:
		return " "
	}
}
