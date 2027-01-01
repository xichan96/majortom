package core

import (
	"encoding/json"
	"strings"

	"github.com/xichan96/majortom/internal/app/agent/adapters/store"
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
// the TUI and web console can render the checklist, and persists the snapshot
// on the session file so it survives a runtime rebuild / reconnect
// (docs/designs/harness-borrowing.md §3.9). It is a no-op for any other tool
// and for results that do not carry a snapshot.
func (rt *Runtime) emitTodoEvent(name string, out any, err error) {
	if rt == nil || rt.Agent == nil || name != "todo" || err != nil || toolResultIsError(out) {
		return
	}
	state, ok := todoStateFromResult(out)
	if !ok {
		return
	}
	rt.persistTodoState(state)
	rt.Agent.emit(Event{Type: "todo", Content: todoStateMarkdown(state), Todo: &state})
}

// todoCacheEntry memoises the checklist read from the session file. The ready
// snapshot is rebuilt after every turn, so without it each turn would read the
// session file again.
type todoCacheEntry struct {
	sessionID string
	state     *appdto.TodoState
	loaded    bool
}

// persistTodoState writes the checklist onto the session file. A failure is
// swallowed: the checklist is a UI convenience and must never fail a tool call.
func (rt *Runtime) persistTodoState(state appdto.TodoState) {
	if rt.Store == nil {
		return
	}
	id := rt.ActiveSessionID()
	if id == "" {
		return
	}
	_ = store.SaveSessionTodos(rt.Store.Dir, id, state.Tasks)
	rt.cacheTodoState(id, state)
}

// cacheTodoState records what the session file now holds, so the next ready
// snapshot does not have to read it back.
func (rt *Runtime) cacheTodoState(id string, state appdto.TodoState) {
	var cached *appdto.TodoState
	if len(state.Tasks) > 0 {
		tasks := append([]appdto.TodoTask(nil), state.Tasks...)
		cached = &appdto.TodoState{Tasks: tasks, Count: len(tasks)}
	}
	rt.mu.Lock()
	rt.todoCache = todoCacheEntry{sessionID: id, state: cached, loaded: true}
	rt.mu.Unlock()
}

// StoredTodoState returns the task list restored from the session file, or nil
// when the session never used the todo tool. Hosts send it in the ready
// snapshot so a reopened session shows its checklist immediately. The result is
// cached per session and refreshed whenever the checklist is persisted.
func (rt *Runtime) StoredTodoState() *appdto.TodoState {
	if rt == nil || rt.Store == nil {
		return nil
	}
	id := rt.ActiveSessionID()
	if id == "" {
		return nil
	}
	rt.mu.Lock()
	cached := rt.todoCache
	rt.mu.Unlock()
	if cached.loaded && cached.sessionID == id {
		return cached.state
	}
	data, err := store.LoadSession(rt.Store.Dir, id)
	if err != nil {
		return nil
	}
	var state *appdto.TodoState
	if len(data.Todos) > 0 {
		tasks := append([]appdto.TodoTask(nil), data.Todos...)
		state = &appdto.TodoState{Tasks: tasks, Count: len(tasks)}
	}
	rt.mu.Lock()
	rt.todoCache = todoCacheEntry{sessionID: id, state: state, loaded: true}
	rt.mu.Unlock()
	return state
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
