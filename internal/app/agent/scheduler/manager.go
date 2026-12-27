package scheduler

import (
	"encoding/json"
	"fmt"
)

// CreateTask adapts Engine.Create to the core.ScheduleManager interface. The runtime holds
// the engine behind that interface because this package imports core (a core.Runtime field
// cannot name *Engine without an import cycle); task is a Task value or a JSON-compatible map.
func (e *Engine) CreateTask(task any) (any, error) {
	var t Task
	switch v := task.(type) {
	case Task:
		t = v
	case *Task:
		if v != nil {
			t = *v
		}
	default:
		raw, err := json.Marshal(task)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &t); err != nil {
			return nil, fmt.Errorf("invalid task definition: %w", err)
		}
	}
	return e.Create(t)
}

// ListTasks adapts Engine.List to the core.ScheduleManager interface.
func (e *Engine) ListTasks() []any {
	tasks := e.List()
	out := make([]any, 0, len(tasks))
	for i := range tasks {
		out = append(out, tasks[i])
	}
	return out
}

// compile-time check that the engine satisfies the runtime's narrow scheduler interface.
var _ interface {
	CreateTask(any) (any, error)
	ListTasks() []any
} = (*Engine)(nil)
