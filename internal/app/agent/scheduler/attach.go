package scheduler

import (
	"sync"

	"github.com/xichan96/majortom/internal/app/agent"
)

var (
	engineMu     sync.Mutex
	engineByData = map[string]*Engine{}
)

// Attach builds (or returns the already-built) scheduled-task engine for the runtime's
// data dir and starts it, then exposes it to the runtime as the schedule_task tool.
//
// It is the runtime host's SchedulerHook, so every host (the web service and the local
// TUI / plain REPL) gets the same engine instead of the web router owning it
// (docs/adr/0005-scheduler-host-wiring.md). One engine per data dir keeps a second runtime
// build (tests, restarts in-process) from double-registering the same cron entries.
func Attach(rt *agent.Runtime) agent.ScheduleManager {
	if rt == nil {
		return nil
	}
	key := rt.Config.DataDir
	if key == "" {
		key = rt.WorkspaceDir()
	}
	engineMu.Lock()
	defer engineMu.Unlock()
	if eng := engineByData[key]; eng != nil {
		return eng
	}
	st, err := NewStore(key)
	if err != nil {
		return nil
	}
	eng := NewEngine(st, NewRunner(rt, st))
	if err := eng.Start(); err != nil {
		return nil
	}
	engineByData[key] = eng
	return eng
}

// StopAll stops every engine built by Attach and forgets it. It is meant for tests, which
// build many runtimes over the same temp data dirs; production hosts rely on Runtime.Close.
func StopAll() {
	engineMu.Lock()
	engines := make([]*Engine, 0, len(engineByData))
	for _, eng := range engineByData {
		engines = append(engines, eng)
	}
	engineByData = map[string]*Engine{}
	engineMu.Unlock()
	for _, eng := range engines {
		eng.Stop()
	}
}
