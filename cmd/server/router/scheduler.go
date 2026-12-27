package router

import (
	"sync"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/app/agent/scheduler"
)

var (
	schedulerMu     sync.Mutex
	schedulerByData = map[string]*scheduler.Engine{}
)

// newSchedulerEngine builds (or returns the already-built) scheduled-task engine for the
// runtime's data dir, and starts it. One engine per data dir keeps a second router.New call
// (tests, restarts in-process) from double-registering the same cron entries.
func newSchedulerEngine(rt *agent.Runtime) *scheduler.Engine {
	if rt == nil {
		return nil
	}
	key := rt.Config.DataDir
	if key == "" {
		key = rt.WorkspaceDir()
	}
	schedulerMu.Lock()
	defer schedulerMu.Unlock()
	if eng := schedulerByData[key]; eng != nil {
		return eng
	}
	st, err := scheduler.NewStore(key)
	if err != nil {
		return nil
	}
	eng := scheduler.NewEngine(st, scheduler.NewRunner(rt, st))
	if err := eng.Start(); err != nil {
		return nil
	}
	// Expose the engine to the agent as the schedule_task tool (core.ScheduleManager).
	rt.Toolbox.Scheduler = eng
	schedulerByData[key] = eng
	return eng
}
