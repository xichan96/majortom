package scheduler

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/xichan96/majortom/internal/app/agent"
)

// Runner dispatches a task to the executor registered for its type.
type Runner struct {
	rt    *agent.Runtime
	store *Store
}

// NewRunner builds a runner backed by the host runtime and the task store.
func NewRunner(rt *agent.Runtime, st *Store) *Runner {
	if st != nil {
		setScriptWorkDir(st.ScriptsDir())
	}
	return &Runner{rt: rt, store: st}
}

// Run executes one task under its own timeout and returns the finished run record.
// The returned Run always has ID / TaskID / StartedAt / FinishedAt / DurationMS / Trigger set.
func (r *Runner) Run(ctx context.Context, task *Task, trigger string) Run {
	started := time.Now()
	run := Run{
		ID:        newID(),
		TaskID:    task.ID,
		Status:    StatusRunning,
		StartedAt: started,
		Trigger:   trigger,
	}
	if trigger == "" {
		run.Trigger = TriggerCron
	}
	fn, ok := lookup(task.Type)
	if !ok {
		run.Status = StatusFailed
		run.Error = "unknown task type " + task.Type
		run.FinishedAt = time.Now()
		run.DurationMS = run.FinishedAt.Sub(started).Milliseconds()
		return run
	}
	timeout := task.TimeoutSecs
	if timeout <= 0 {
		timeout = DefaultTimeoutSecs
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()

	res, err := fn(runCtx, task, &runEnv{rt: r.rt, store: r.store})
	run.Output = truncateHeadTail(res.Output, MaxOutputBytes)
	run.ExitCode = res.ExitCode
	run.FinishedAt = time.Now()
	run.DurationMS = run.FinishedAt.Sub(started).Milliseconds()
	switch {
	case err == nil:
		run.Status = StatusOK
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(runCtx.Err(), context.DeadlineExceeded):
		run.Status = StatusTimeout
		run.Error = "timeout after " + timeoutSecondsString(timeout)
	default:
		run.Status = StatusFailed
		run.Error = err.Error()
	}
	return run
}

func timeoutSecondsString(secs int) string {
	return time.Duration(time.Duration(secs) * time.Second).String()
}

// ---- engine ----

// Engine owns the cron scheduler, the running-task mutex and the task store.
type Engine struct {
	store  *Store
	runner *Runner

	mu      sync.Mutex
	cron    *cronScheduler
	tasks   map[string]*Task
	running map[string]bool
	started bool
}

// NewEngine builds an engine over the given store and runner.
func NewEngine(st *Store, runner *Runner) *Engine {
	return &Engine{
		store:   st,
		runner:  runner,
		tasks:   map[string]*Task{},
		running: map[string]bool{},
	}
}

// Store exposes the underlying store (used by the HTTP handlers).
func (e *Engine) Store() *Store { return e.store }

// Start loads tasks.json, recovers interrupted runs and registers every enabled task.
func (e *Engine) Start() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.started {
		return nil
	}
	if _, err := e.store.RecoverInterrupted(); err != nil {
		return err
	}
	tasks, err := e.store.LoadTasks()
	if err != nil {
		return err
	}
	e.tasks = make(map[string]*Task, len(tasks))
	for i := range tasks {
		t := tasks[i]
		e.tasks[t.ID] = &t
	}
	e.cron = newCronScheduler()
	for _, t := range e.tasks {
		if err := e.registerLocked(t); err != nil {
			return err
		}
	}
	e.cron.start()
	e.started = true
	return nil
}

// Stop shuts the cron scheduler down.
func (e *Engine) Stop() {
	e.mu.Lock()
	c := e.cron
	e.started = false
	e.mu.Unlock()
	if c != nil {
		c.stop()
	}
}

// Reload re-registers every task from the current task set.
func (e *Engine) Reload() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.reloadLocked()
}

func (e *Engine) reloadLocked() error {
	if e.cron == nil {
		e.cron = newCronScheduler()
	}
	e.cron.clear()
	for _, t := range e.tasks {
		if err := e.registerLocked(t); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) registerLocked(t *Task) error {
	if t == nil || !t.Enabled {
		return nil
	}
	task := t
	return e.cron.add(task.ID, task.Schedule, func() { e.fire(task) })
}

// List returns all tasks.
func (e *Engine) List() []Task {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]Task, 0, len(e.tasks))
	for _, t := range e.tasks {
		out = append(out, *t)
	}
	sortTasks(out)
	return out
}

// Get returns one task by id.
func (e *Engine) Get(id string) (Task, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	t, ok := e.tasks[id]
	if !ok {
		return Task{}, false
	}
	return *t, true
}

// Create validates and stores a new task, then registers it.
func (e *Engine) Create(task Task) (Task, error) {
	if err := task.Validate(IsRegistered); err != nil {
		return Task{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if task.ID == "" {
		task.ID = newID()
	}
	now := time.Now()
	task.CreatedAt = now
	task.UpdatedAt = now
	cp := task
	e.tasks[task.ID] = &cp
	if err := e.persistLocked(); err != nil {
		delete(e.tasks, task.ID)
		return Task{}, err
	}
	if err := e.reloadLocked(); err != nil {
		return Task{}, err
	}
	return task, nil
}

// Update replaces an existing task's definition.
func (e *Engine) Update(id string, task Task) (Task, error) {
	if err := task.Validate(IsRegistered); err != nil {
		return Task{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	prev, ok := e.tasks[id]
	if !ok {
		return Task{}, ErrNotFound
	}
	task.ID = id
	task.CreatedAt = prev.CreatedAt
	task.UpdatedAt = time.Now()
	cp := task
	e.tasks[id] = &cp
	if err := e.persistLocked(); err != nil {
		e.tasks[id] = prev
		return Task{}, err
	}
	if err := e.reloadLocked(); err != nil {
		return Task{}, err
	}
	return task, nil
}

// Delete removes a task and its run history.
func (e *Engine) Delete(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	prev, ok := e.tasks[id]
	if !ok {
		return ErrNotFound
	}
	delete(e.tasks, id)
	if err := e.persistLocked(); err != nil {
		e.tasks[id] = prev
		return err
	}
	if err := e.reloadLocked(); err != nil {
		return err
	}
	return e.store.DeleteRuns(id)
}

func (e *Engine) persistLocked() error {
	tasks := make([]Task, 0, len(e.tasks))
	for _, t := range e.tasks {
		tasks = append(tasks, *t)
	}
	sortTasks(tasks)
	return e.store.SaveTasks(tasks)
}

// fire runs a task on the cron path. It is guarded by the running map so an overlapping
// trigger records a "skipped" run instead of stacking executions.
func (e *Engine) fire(task *Task) {
	e.mu.Lock()
	if e.running[task.ID] {
		e.mu.Unlock()
		e.recordRun(Run{TaskID: task.ID, Status: StatusSkipped, Trigger: TriggerCron, StartedAt: time.Now()})
		return
	}
	e.running[task.ID] = true
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.running, task.ID)
		e.mu.Unlock()
	}()
	e.execute(task, TriggerCron)
}

// RunNow triggers a task manually. Manual runs are not subject to the running mutex.
func (e *Engine) RunNow(id string) (Run, error) {
	task, ok := e.Get(id)
	if !ok {
		return Run{}, ErrNotFound
	}
	return e.execute(&task, TriggerManual), nil
}

func (e *Engine) execute(task *Task, trigger string) Run {
	run := e.runner.Run(context.Background(), task, trigger)
	e.recordRun(run)
	return run
}

func (e *Engine) recordRun(run Run) {
	if run.ID == "" {
		run.ID = newID()
	}
	if run.FinishedAt.IsZero() {
		run.FinishedAt = run.StartedAt
	}
	_ = e.store.AppendRun(run)
}

// Runs returns the recorded runs of a task, oldest first.
func (e *Engine) Runs(taskID string) ([]Run, error) {
	return e.store.ListRuns(taskID)
}

// ErrNotFound is returned when a task id is unknown.
var ErrNotFound = errors.New("task not found")

func sortTasks(tasks []Task) {
	// newest first by CreatedAt, then by id for stability
	for i := 1; i < len(tasks); i++ {
		for j := i; j > 0; j-- {
			if tasks[j].CreatedAt.After(tasks[j-1].CreatedAt) ||
				(tasks[j].CreatedAt.Equal(tasks[j-1].CreatedAt) && tasks[j].ID < tasks[j-1].ID) {
				tasks[j], tasks[j-1] = tasks[j-1], tasks[j]
				continue
			}
			break
		}
	}
}
