package core

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/xichan96/cortex/agent/pipeline"

	"github.com/xichan96/majortom/internal/app/agent/telemetry"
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
			if hint, hit := dedup.before(name, c.Args); hit {
				if turn := rt.currentTurn(); turn != nil {
					start := time.Now()
					turn.ToolExecStart()
					turn.ToolExecEnd(c.ID, name, time.Since(start), 0, false, time.Now())
				}
				return hint, nil
			}
		}
		turn := rt.currentTurn()
		if turn == nil {
			out, err := c.Tool.Execute(ctx, c.Args)
			if dedup != nil {
				out = dedup.after(name, c.Args, out, err)
			}
			return out, err
		}
		start := time.Now()
		preStart := c.StartedAt
		if preStart.IsZero() {
			preStart = start
		}
		pre := start.Sub(preStart)
		turn.ToolExecStart()
		out, err := c.Tool.Execute(ctx, c.Args)
		turn.ToolExecEnd(c.ID, name, time.Since(start), pre, err != nil, time.Now())
		if dedup != nil {
			out = dedup.after(name, c.Args, out, err)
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
