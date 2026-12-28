package scheduler_test

import (
	"io"
	"path/filepath"
	"testing"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/app/agent/scheduler"
	"github.com/xichan96/majortom/internal/di"
)

// TestAttachWiresScheduleToolForAnyHost is the regression test for the host-wiring move
// (docs/adr/0005-scheduler-host-wiring.md): a runtime built through di (the path both the web
// service and the local TUI / plain REPL take) must expose the schedule_task tool, not only
// the web router. Before the move the engine was built in cmd/server/router, so local hosts
// had rt.Scheduler() == nil and the tool was never injected.
func TestAttachWiresScheduleToolForAnyHost(t *testing.T) {
	dir := t.TempDir()
	cfg := agent.Config{
		Provider: "openai", BaseURL: "http://127.0.0.1:1/v1", Model: "m", APIKey: "x",
		ApprovalMode: "manual", MaxSteps: 5, MemoryWindow: 50, CompressThreshold: 100000, DataDir: dir,
	}
	rt, err := di.BuildRuntime(di.Params{Config: cfg, ConfigPath: filepath.Join(dir, "ops.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)

	if rt.Scheduler() == nil {
		t.Fatal("runtime built through di has no scheduler; the schedule_task tool would be missing")
	}
	if _, ok := rt.Scheduler().(*scheduler.Engine); !ok {
		t.Fatalf("scheduler is %T, want *scheduler.Engine", rt.Scheduler())
	}

	// A second runtime over the same data dir must reuse the engine, not double-register cron.
	rt2, err := di.BuildRuntime(di.Params{Config: cfg, ConfigPath: filepath.Join(dir, "ops.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt2.Close)
	if rt2.Scheduler() != rt.Scheduler() {
		t.Fatal("second runtime over the same data dir got a different engine")
	}
}
