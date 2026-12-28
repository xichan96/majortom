package core

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/xichan96/cortex/agent/pipeline"
	cortextypes "github.com/xichan96/cortex/agent/types"

	"github.com/xichan96/majortom/internal/app/agent/telemetry"
	"github.com/xichan96/majortom/internal/app/agent/tools"
)

func telemetryDisabled(cfg Config) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("MAJORTOM_TELEMETRY")))
	if v != "" {
		switch v {
		case "0", "off", "false", "no", "none":
			return true
		}
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Telemetry)) {
	case "0", "off", "false", "no", "none":
		return true
	}
	return false
}

func (rt *Runtime) currentTurn() *telemetry.Turn {
	if rt == nil || rt.telemetry == nil {
		return nil
	}
	return rt.telemetry.Current()
}

// wireTelemetrySink installs the live span sink: every span the recorder
// produces is handed to the TraceHub, which fans it out to the subscribers of
// the session. The hub is per-runtime and shared with the WebSocket handler.
func (rt *Runtime) wireTelemetrySink() {
	if rt == nil || rt.telemetry == nil || rt.traceHub == nil {
		return
	}
	hub := rt.traceHub
	rt.telemetry.SetSink(func(phase string, ev telemetry.Event) {
		hub.Dispatch(ev.Session, phase, ev)
	})
}

// TraceHub returns the live trace hub of this runtime (nil on a nil runtime).
func (rt *Runtime) TraceHub() *TraceHub {
	if rt == nil {
		return nil
	}
	return rt.traceHub
}

// ActiveTurnSnapshot returns the running turn and its open spans for a session.
func (rt *Runtime) ActiveTurnSnapshot(sessionID string) (*ActiveTurn, []telemetry.Event) {
	if rt == nil || rt.traceHub == nil {
		return nil, nil
	}
	return rt.traceHub.ActiveTurnSnapshot(sessionID)
}

func (rt *Runtime) observeStorage(op string, dur time.Duration, bytes int, isErr bool) {
	if tr := rt.currentTurn(); tr != nil {
		tr.AddStorage(op, dur, bytes, isErr)
	}
}

// toolExecutor is the pipeline executor for every session: it applies same-turn
// Read/Glob deduplication and records tool execution spans when telemetry is on.
func (rt *Runtime) toolExecutor() pipeline.Executor {
	return pipeline.ExecutorFunc(func(ctx context.Context, c *pipeline.Call) (any, error) {
		if c == nil || c.Tool == nil {
			return nil, nil
		}
		name := c.Name
		if name == "" {
			name = c.Tool.Name()
		}
		dedup := rt.activeToolDedup()
		if dedup != nil && !dedup.matchesSession(c.SessionID) {
			dedup = nil
		}
		if dedup != nil && name == "Glob" {
			dedup.globMu.Lock()
			defer dedup.globMu.Unlock()
		}
		if dedup != nil {
			if loopErr := dedup.checkLoop(name, c.Args); loopErr != nil {
				// The cortex engine treats a tool error as a tool result for
				// the model and keeps iterating, so unwinding requires
				// cancelling the active turn as well.
				rt.cancelActiveTurn()
				return nil, &cortextypes.FatalToolError{Err: loopErr, Reason: loopErr.Error()}
			}
			if hint, hit := dedup.before(name, c.Args); hit {
				if turn := rt.currentTurn(); turn != nil {
					start := time.Now()
					turn.ToolExecStart(c.ID, name)
					turn.ToolExecEnd(c.ID, name, time.Since(start), 0, false, time.Now())
				}
				dedup.recordJudgeResult(name, c.Args, hint, nil)
				rt.maybeJudgeProgress(ctx, dedup)
				return hint, nil
			}
		}
		turn := rt.currentTurn()
		execCtx := tools.WithCallID(ctx, c.ID)
		if turn == nil {
			out, err := c.Tool.Execute(execCtx, c.Args)
			if dedup != nil {
				out = dedup.after(name, c.Args, out, err)
				rt.maybeJudgeProgress(execCtx, dedup)
			}
			return out, err
		}
		start := time.Now()
		preStart := c.StartedAt
		if preStart.IsZero() {
			preStart = start
		}
		pre := start.Sub(preStart)
		turn.ToolExecStart(c.ID, name)
		out, err := c.Tool.Execute(execCtx, c.Args)
		turn.ToolExecEnd(c.ID, name, time.Since(start), pre, err != nil, time.Now())
		if dedup != nil {
			out = dedup.after(name, c.Args, out, err)
			rt.maybeJudgeProgress(ctx, dedup)
		}
		return out, err
	})
}

func (rt *Runtime) activeToolDedup() *toolDedupState {
	if rt == nil {
		return nil
	}
	return rt.toolDedup.Load()
}

// writeSessionLog records a Markdown log entry and its cost.
func (rt *Runtime) writeSessionLog(role, content string) {
	if rt == nil || rt.SessionLog == nil {
		return
	}
	start := time.Now()
	rt.SessionLog.Write(role, content)
	if tr := rt.currentTurn(); tr != nil {
		tr.AddSessionLog(time.Since(start))
	}
}

// TraceSummary returns the latest turn's profile; used by /trace.
func (rt *Runtime) TraceSummary() string {
	if rt == nil || rt.telemetry == nil {
		return "Tool-chain trace is disabled (remove telemetry=\"off\" from config.toml or unset MAJORTOM_TELEMETRY=off)."
	}
	if s := rt.telemetry.LastSummary(); s != nil {
		return telemetry.FormatSummary(s) + "\nfull record: " + rt.telemetry.Path() + " (or run majortom trace)"
	}
	return "no profile for the last turn yet (run a turn first); trace file: " + rt.telemetry.Path()
}

// TelemetryPath returns the trace JSONL path ("" when disabled).
func (rt *Runtime) TelemetryPath() string {
	if rt == nil || rt.telemetry == nil {
		return ""
	}
	return rt.telemetry.Path()
}

// CaptureEnabled reports whether this runtime currently records telemetry.
// History stays readable when capture is off (see LoadSessionTraces).
func (rt *Runtime) CaptureEnabled() bool {
	return rt != nil && rt.telemetry != nil
}

// LoadSessionTraces reads the persisted trace of one session from the data dir
// (docs/internals/inspector.md §4.1). The query path is derived from the data
// directory, not from a live runtime, so history is readable even when the
// session has no runtime or capture is currently off.
func (rt *Runtime) LoadSessionTraces(sessionID string, limit int) telemetry.SessionTrace {
	if rt == nil || rt.Store == nil {
		return telemetry.SessionTrace{SessionID: sessionID, Turns: []telemetry.TurnTrace{}}
	}
	path := telemetry.PathForDataDir(rt.Store.Dir)
	out, err := telemetry.LoadSessionTraces(path, sessionID, limit)
	if err != nil {
		return telemetry.SessionTrace{SessionID: sessionID, Turns: []telemetry.TurnTrace{}}
	}
	out.CaptureEnabled = rt.CaptureEnabled()
	return out
}
