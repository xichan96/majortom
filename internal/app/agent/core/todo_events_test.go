package core

import (
	"errors"
	"strings"
	"testing"

	"github.com/xichan96/majortom/internal/app/agent/adapters/store"
	"github.com/xichan96/majortom/internal/appdto"
)

func TestTodoStateFromResult(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		out  any
		want int
		ok   bool
	}{
		{
			name: "map with tasks",
			out: map[string]any{
				"tasks": []any{
					map[string]any{"id": "t-1", "content": "Run tests", "state": "pending"},
					map[string]any{"id": "t-2", "content": "Write docs", "state": "in_progress", "active_form": "Writing docs"},
				},
				"count": 2,
			},
			want: 2,
			ok:   true,
		},
		{
			name: "json string",
			out:  `{"tasks":[{"id":"t-1","content":"A","state":"completed"}],"count":1}`,
			want: 1,
			ok:   true,
		},
		{
			name: "empty list",
			out:  map[string]any{"tasks": []any{}, "count": 0},
			want: 0,
			ok:   true,
		},
		{name: "no tasks field", out: map[string]any{"error": "boom"}, ok: false},
		{name: "nil", out: nil, ok: false},
		{name: "plain string", out: "not json", ok: false},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			state, ok := todoStateFromResult(tt.out)
			if ok != tt.ok {
				t.Fatalf("ok = %v, want %v", ok, tt.ok)
			}
			if !ok {
				return
			}
			if len(state.Tasks) != tt.want {
				t.Fatalf("tasks = %d, want %d", len(state.Tasks), tt.want)
			}
			if state.Count != tt.want {
				t.Fatalf("count = %d, want %d", state.Count, tt.want)
			}
		})
	}
}

func TestEmitTodoEventOnlyForTodoTool(t *testing.T) {
	t.Parallel()

	var events []Event
	rt := &Runtime{Agent: &Agent{OnEvent: func(ev Event) { events = append(events, ev) }}}
	payload := map[string]any{
		"tasks": []any{map[string]any{"id": "t-1", "content": "Run tests", "state": "pending"}},
		"count": 1,
	}

	rt.emitTodoEvent("Read", payload, nil)
	if len(events) != 0 {
		t.Fatalf("non-todo tool emitted %d events", len(events))
	}

	rt.emitTodoEvent("todo", payload, nil)
	if len(events) != 1 {
		t.Fatalf("todo tool emitted %d events, want 1", len(events))
	}
	ev := events[0]
	if ev.Type != "todo" {
		t.Fatalf("event type = %q, want todo", ev.Type)
	}
	if ev.Todo == nil || len(ev.Todo.Tasks) != 1 || ev.Todo.Tasks[0].Content != "Run tests" {
		t.Fatalf("event todo = %+v", ev.Todo)
	}
	if !strings.Contains(ev.Content, "Run tests") {
		t.Fatalf("event content = %q, want the checklist text", ev.Content)
	}

	// A failed call or an error payload must not emit a checklist.
	rt.emitTodoEvent("todo", payload, errors.New("boom"))
	rt.emitTodoEvent("todo", map[string]any{"error": "boom"}, nil)
	if len(events) != 1 {
		t.Fatalf("error paths emitted events: %+v", events)
	}
}

// TestTodoStateIsPersistedOnTheSession proves the checklist written by the todo tool
// survives a runtime rebuild: it lands on the session file and StoredTodoState reads it
// back for the ready snapshot (docs/designs/harness-borrowing.md §3.9).
func TestTodoStateIsPersistedOnTheSession(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	st, err := store.NewStore(root)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	id, err := NewEmptySession(st)
	if err != nil {
		t.Fatalf("NewEmptySession: %v", err)
	}
	rt := &Runtime{Store: st, Agent: &Agent{}}
	rt.setActiveSessionID(id)

	if got := rt.StoredTodoState(); got != nil {
		t.Fatalf("fresh session returned a todo list: %+v", got)
	}

	payload := map[string]any{
		"tasks": []any{
			map[string]any{"id": "t-1", "content": "Run tests", "state": "in_progress"},
			map[string]any{"id": "t-2", "content": "Ship it", "state": "pending"},
		},
		"count": 2,
	}
	rt.emitTodoEvent("todo", payload, nil)

	data, err := store.LoadSession(st.Dir, id)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if len(data.Todos) != 2 || data.Todos[0].Content != "Run tests" || data.Todos[1].State != "pending" {
		t.Fatalf("persisted todos = %+v", data.Todos)
	}

	// A fresh runtime for the same session restores the checklist.
	reloaded := &Runtime{Store: st, Agent: &Agent{}}
	reloaded.setActiveSessionID(id)
	got := reloaded.StoredTodoState()
	if got == nil || got.Count != 2 || len(got.Tasks) != 2 || got.Tasks[0].Content != "Run tests" {
		t.Fatalf("StoredTodoState = %+v, want the persisted checklist", got)
	}

	// An empty snapshot clears the stored list instead of leaving a stale one.
	rt.emitTodoEvent("todo", map[string]any{"tasks": []any{}, "count": 0}, nil)
	if got := rt.StoredTodoState(); got != nil {
		t.Fatalf("cleared todo list still returned: %+v", got)
	}
}

// TestStoredTodoStateIsCachedPerSession proves the ready snapshot does not re-read the
// session file on every turn: the checklist is cached for the session it was read for,
// refreshed when the todo tool persists a new one, and dropped when the runtime switches
// to another session (docs/designs/harness-borrowing.md §3.9).
func TestStoredTodoStateIsCachedPerSession(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	st, err := store.NewStore(root)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	id, err := NewEmptySession(st)
	if err != nil {
		t.Fatalf("NewEmptySession: %v", err)
	}
	rt := &Runtime{Store: st, Agent: &Agent{}}
	rt.setActiveSessionID(id)

	// First read loads from the session file and is remembered.
	if got := rt.StoredTodoState(); got != nil {
		t.Fatalf("fresh session returned a todo list: %+v", got)
	}
	rt.mu.Lock()
	loaded := rt.todoCache.loaded
	rt.mu.Unlock()
	if !loaded {
		t.Fatal("StoredTodoState did not cache the first read")
	}

	// A second read is served from the cache even after the file changes behind its back.
	if err := store.SaveSessionTodos(st.Dir, id, []appdto.TodoTask{
		{ID: "t-1", Content: "Run tests", State: "pending"},
	}); err != nil {
		t.Fatalf("SaveSessionTodos: %v", err)
	}
	if got := rt.StoredTodoState(); got != nil {
		t.Fatalf("cached read returned %+v, want the cached empty list", got)
	}

	// Persisting through the todo tool refreshes the cache.
	rt.emitTodoEvent("todo", map[string]any{
		"tasks": []any{map[string]any{"id": "t-1", "content": "Run tests", "state": "pending"}},
		"count": 1,
	}, nil)
	got := rt.StoredTodoState()
	if got == nil || got.Count != 1 || got.Tasks[0].Content != "Run tests" {
		t.Fatalf("StoredTodoState after persist = %+v, want the new checklist", got)
	}

	// Switching to another session drops the cache instead of showing the previous list.
	other, err := NewEmptySession(st)
	if err != nil {
		t.Fatalf("NewEmptySession: %v", err)
	}
	rt.setActiveSessionID(other)
	if got := rt.StoredTodoState(); got != nil {
		t.Fatalf("other session returned %+v, want no checklist", got)
	}
}

func TestTodoStateMarkdown(t *testing.T) {
	t.Parallel()

	state := appdto.TodoState{Tasks: []appdto.TodoTask{
		{ID: "t-1", Content: "Done", State: "completed"},
		{ID: "t-2", Content: "Doing", ActiveForm: "Doing it", State: "in_progress"},
		{ID: "t-3", Content: "Next", State: "pending"},
	}}
	got := todoStateMarkdown(state)
	for _, want := range []string{"- [x] Done", "- [~] Doing (Doing it)", "- [ ] Next"} {
		if !strings.Contains(got, want) {
			t.Fatalf("markdown = %q, missing %q", got, want)
		}
	}
	if empty := todoStateMarkdown(appdto.TodoState{}); empty != "Todo list is empty." {
		t.Fatalf("empty markdown = %q", empty)
	}
}
