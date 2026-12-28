package core

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// fakeScheduler records the task definitions the schedule_task tool forwards.
type fakeScheduler struct {
	created []map[string]interface{}
	tasks   []any
	err     error
}

func (f *fakeScheduler) CreateTask(task any) (any, error) {
	if f.err != nil {
		return nil, f.err
	}
	if m, ok := task.(map[string]interface{}); ok {
		f.created = append(f.created, m)
	}
	return map[string]interface{}{"id": "abc123", "name": "nightly"}, nil
}

func (f *fakeScheduler) ListTasks() []any { return f.tasks }

// Stop satisfies ScheduleManager; the fake has no cron entries to shut down.
func (f *fakeScheduler) Stop() {}

func newScheduleToolRuntime(t *testing.T, sched ScheduleManager) *Runtime {
	t.Helper()
	rt := &Runtime{Toolbox: &Toolbox{Scheduler: sched}}
	return rt
}

func TestScheduleTaskToolIsOfferedOnlyWithScheduler(t *testing.T) {
	rt := newScheduleToolRuntime(t, nil)
	for _, tool := range rt.sessionTools("s1") {
		if tool.Name() == "schedule_task" {
			t.Fatalf("schedule_task must not be offered without a scheduler")
		}
	}

	rt = newScheduleToolRuntime(t, &fakeScheduler{})
	var found bool
	for _, tool := range rt.sessionTools("s1") {
		if tool.Name() == "schedule_task" {
			found = true
		}
	}
	if !found {
		t.Fatalf("schedule_task missing from session tools when a scheduler is wired")
	}
}

func TestScheduleTaskToolCreatesTask(t *testing.T) {
	sched := &fakeScheduler{}
	tool := &scheduleTaskTool{rt: newScheduleToolRuntime(t, sched)}
	out, err := tool.Execute(context.Background(), map[string]interface{}{
		"name":            "nightly",
		"type":            "script",
		"schedule":        "0 3 * * *",
		"timeout_seconds": float64(120),
		"config":          map[string]interface{}{"script": "echo hi", "shell": "bash"},
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if s := out.(string); !strings.Contains(s, "abc123") {
		t.Fatalf("unexpected result: %s", s)
	}
	if len(sched.created) != 1 {
		t.Fatalf("expected 1 created task, got %d", len(sched.created))
	}
	got := sched.created[0]
	if got["name"] != "nightly" || got["type"] != "script" || got["schedule"] != "0 3 * * *" {
		t.Fatalf("unexpected task: %#v", got)
	}
	if got["enabled"] != true {
		t.Fatalf("enabled should default to true: %#v", got["enabled"])
	}
	if got["timeout_seconds"] != 120 {
		t.Fatalf("timeout_seconds not forwarded: %#v", got["timeout_seconds"])
	}
	cfg, _ := got["config"].(map[string]interface{})
	if cfg["script"] != "echo hi" {
		t.Fatalf("config not forwarded: %#v", got["config"])
	}
}

func TestScheduleTaskToolAcceptsTopLevelPermissionProfile(t *testing.T) {
	sched := &fakeScheduler{}
	tool := &scheduleTaskTool{rt: newScheduleToolRuntime(t, sched)}
	if _, err := tool.Execute(context.Background(), map[string]interface{}{
		"name":               "agent nightly",
		"type":               "agent.task",
		"schedule":           "0 3 * * *",
		"enabled":            false,
		"permission_profile": "readonly",
		"config":             map[string]interface{}{"instruction": "say hello"},
	}); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	got := sched.created[0]
	if got["enabled"] != false {
		t.Fatalf("enabled=false not honored: %#v", got["enabled"])
	}
	cfg := got["config"].(map[string]interface{})
	if cfg["permission_profile"] != "readonly" {
		t.Fatalf("permission_profile not merged into config: %#v", cfg)
	}
}

func TestScheduleTaskToolListsTasks(t *testing.T) {
	sched := &fakeScheduler{tasks: []any{map[string]interface{}{"id": "t1", "name": "backup"}}}
	tool := &scheduleTaskTool{rt: newScheduleToolRuntime(t, sched)}
	out, err := tool.Execute(context.Background(), map[string]interface{}{"action": "list"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	var payload struct {
		Tasks []map[string]interface{} `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(out.(string)), &payload); err != nil {
		t.Fatalf("result is not JSON: %v", err)
	}
	if len(payload.Tasks) != 1 || payload.Tasks[0]["name"] != "backup" {
		t.Fatalf("unexpected tasks payload: %s", out)
	}
}

func TestScheduleTaskToolErrors(t *testing.T) {
	rt := newScheduleToolRuntime(t, nil)
	tool := &scheduleTaskTool{rt: rt}
	if _, err := tool.Execute(context.Background(), map[string]interface{}{}); err == nil {
		t.Fatalf("expected an error without a scheduler")
	}

	sched := &fakeScheduler{}
	tool = &scheduleTaskTool{rt: newScheduleToolRuntime(t, sched)}
	if _, err := tool.Execute(context.Background(), map[string]interface{}{"action": "bogus"}); err == nil {
		t.Fatalf("expected an error for an unknown action")
	}
}
