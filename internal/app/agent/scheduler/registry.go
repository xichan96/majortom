package scheduler

import (
	"context"
	"sync"

	"github.com/xichan96/majortom/internal/app/agent"
)

// runEnv carries the host resources an executor needs (the host runtime and the task store).
type runEnv struct {
	rt    *agent.Runtime
	store *Store
}

// taskFunc executes one task and returns the run record (without the envelope fields the
// runner fills in: ID / TaskID / StartedAt / Trigger).
type taskFunc func(ctx context.Context, task *Task, env *runEnv) (Run, error)

var (
	registryMu sync.RWMutex
	registry   = map[string]taskFunc{}
)

// register binds a task type to its executor. Types are registered by the package itself
// (script, agent.task) so a Task can be validated before any runner exists.
func register(typeID string, fn taskFunc) {
	registryMu.Lock()
	registry[typeID] = fn
	registryMu.Unlock()
}

// lookup returns the executor of a task type.
func lookup(typeID string) (taskFunc, bool) {
	registryMu.RLock()
	fn, ok := registry[typeID]
	registryMu.RUnlock()
	return fn, ok
}

// IsRegistered reports whether a task type has an executor.
func IsRegistered(typeID string) bool {
	_, ok := lookup(typeID)
	return ok
}
