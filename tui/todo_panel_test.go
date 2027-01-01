package tui

import (
	"strings"
	"testing"

	"github.com/xichan96/majortom/internal/app/agent"
)

func TestTodoHasOpenTasks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		state agent.TodoState
		want  bool
	}{
		{name: "empty", state: agent.TodoState{}, want: false},
		{
			name: "all done",
			state: agent.TodoState{Tasks: []agent.TodoTask{
				{ID: "t-1", Content: "A", State: "completed"},
				{ID: "t-2", Content: "B", State: "cancelled"},
			}},
			want: false,
		},
		{
			name: "pending left",
			state: agent.TodoState{Tasks: []agent.TodoTask{
				{ID: "t-1", Content: "A", State: "completed"},
				{ID: "t-2", Content: "B", State: "pending"},
			}},
			want: true,
		},
		{
			name: "in progress",
			state: agent.TodoState{Tasks: []agent.TodoTask{
				{ID: "t-1", Content: "A", State: "in_progress"},
			}},
			want: true,
		},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := todoHasOpenTasks(tt.state); got != tt.want {
				t.Fatalf("todoHasOpenTasks = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRenderTodoPanel(t *testing.T) {
	t.Parallel()

	state := agent.TodoState{Tasks: []agent.TodoTask{
		{ID: "t-1", Content: "Run tests", State: "completed"},
		{ID: "t-2", Content: "Write docs", ActiveForm: "Writing docs", State: "in_progress"},
		{ID: "t-3", Content: "Ship it", State: "pending"},
	}}
	out := renderTodoPanel(state, 80, renderStyles)
	for _, want := range []string{"Todo", "1/3", "Run tests", "Writing docs", "Ship it"} {
		if !strings.Contains(out, want) {
			t.Fatalf("panel missing %q:\n%s", want, out)
		}
	}
	if got := renderTodoPanel(agent.TodoState{}, 80, renderStyles); got != "" {
		t.Fatalf("empty state rendered %q, want empty", got)
	}
}
