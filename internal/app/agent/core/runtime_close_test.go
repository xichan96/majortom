package core

import (
	"io"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/xichan96/majortom/internal/config"
)

type countingScheduleManager struct {
	stopped int32
}

func (m *countingScheduleManager) CreateTask(any) (any, error) { return nil, nil }
func (m *countingScheduleManager) ListTasks() []any            { return nil }
func (m *countingScheduleManager) Stop()                       { atomic.AddInt32(&m.stopped, 1) }

// TestClosingSessionRuntimeDoesNotStopSharedScheduler reproduces the bug where
// a per-session runtime copied parent.Toolbox.Scheduler and Close() stopped the
// host-owned scheduler engine. Only the owning host runtime may stop it.
func TestClosingSessionRuntimeDoesNotStopSharedScheduler(t *testing.T) {
	dir := t.TempDir()
	sched := &countingScheduleManager{}
	cfg := config.Config{
		Provider: "openai", BaseURL: "http://127.0.0.1:1/v1", Model: "m", APIKey: "x",
		ApprovalMode: "manual", MaxSteps: 5, MemoryWindow: 50, DataDir: dir, CompressThreshold: 100000,
	}
	parent, err := NewRuntime(Options{
		Config: cfg, ConfigPath: filepath.Join(dir, "config.toml"), Workspace: dir, Out: io.Discard,
		SchedulerHook: func(*Runtime) ScheduleManager { return sched },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(parent.Close)

	sid, err := NewEmptySession(parent.Store)
	if err != nil {
		t.Fatal(err)
	}
	child, err := NewSessionRuntime(parent, sid)
	if err != nil {
		t.Fatal(err)
	}
	child.Close()
	if got := atomic.LoadInt32(&sched.stopped); got != 0 {
		t.Fatalf("closing session runtime stopped shared scheduler %d times", got)
	}
	parent.Close()
	if got := atomic.LoadInt32(&sched.stopped); got != 1 {
		t.Fatalf("closing host runtime stopped scheduler %d times, want 1", got)
	}
}
