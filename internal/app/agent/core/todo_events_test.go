package core

import (
	"errors"
	"strings"
	"testing"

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
