package core

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/xichan96/cortex/agent/pipeline"
	cortextypes "github.com/xichan96/cortex/agent/types"

	"github.com/xichan96/majortom/internal/app/agent/adapters/audit"
	"github.com/xichan96/majortom/internal/app/agent/policy"
	"github.com/xichan96/majortom/internal/app/agent/telemetry"
	"github.com/xichan96/majortom/internal/app/agent/tools"
)

func sleepDurationSuffix(dur string) string {
	if strings.TrimSpace(dur) == "" {
		return ""
	}
	return " (" + dur + "s)"
}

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

// LiveEvents returns the session's live event hub: every turn event is fanned
// out to the connections attached to the session, so a connection that attaches
// while a turn is running keeps receiving that turn's stream.
func (rt *Runtime) LiveEvents() *LiveEventHub {
	if rt == nil {
		return nil
	}
	return rt.liveEvents
}

// publishLiveEvent hands one turn event to the session's live event hub.
func (rt *Runtime) publishLiveEvent(ev Event) {
	if rt == nil || rt.liveEvents == nil {
		return
	}
	rt.liveEvents.Publish(rt.ActiveSessionID(), ev)
}

// PublishTurnDone broadcasts the turn-end frame on the session's live event
// hub. The frame is an ordinary turn event, so it reaches every attached
// connection: a client that reconnected mid-turn must learn the turn ended
// just like the one that started it (the old code sent done only to that
// connection, so a refreshed tab waited forever for the stream to finish).
// turnID is passed explicitly because the active turn is already cleared by the
// time the turn has ended.
func (rt *Runtime) PublishTurnDone(turnID, status, errStr string) {
	if rt == nil || rt.liveEvents == nil {
		return
	}
	rt.liveEvents.Publish(rt.ActiveSessionID(), Event{
		Type:    "done",
		Content: errStr,
		Status:  status,
		IsError: errStr != "",
		// TurnID travels in the event because the runtime has already cleared
		// the active turn by the time the turn has ended.
		TurnID: turnID,
	})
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
		conversationGuards := !rt.Automated()
		if dedup != nil {
			handleHintCall := func(hint string) (any, error) {
				if turn := rt.currentTurn(); turn != nil {
					start := time.Now()
					turn.ToolExecStart(c.ID, name)
					turn.ToolExecEnd(c.ID, name, time.Since(start), 0, false, time.Now())
				}
				dedup.recordJudgeResult(name, c.Args, hint, nil)
				rt.maybeJudgeProgress(ctx, dedup)
				if conversationGuards {
					// A hint-blocked call still counts toward the repeat chain.
					rt.remindRepeat(dedup, name, c.Args, false)
					warn, hintErr := dedup.recordHintCall(name, c.Args)
					if hintErr != nil {
						rt.emitNotice("Guard stopped the turn: " + hintErr.Error())
						rt.logAudit(audit.AuditEntry{Event: "guard", Tool: name, Decision: "hint_stop", Detail: hintErr.Error(), Error: true})
						rt.cancelActiveTurn()
						return nil, &cortextypes.FatalToolError{Err: hintErr, Reason: hintErr.Error()}
					}
					if warn != "" {
						rt.steerActiveTurn("[guard] Warning: " + warn)
					}
				}
				return hint, nil
			}
			// Waiting guard: reject foreground blocking sleep in conversation
			// sessions and point the model at background jobs / bounded waits.
			// Explicit background execution (run_in_background/background) is fine.
			if conversationGuards && name == "Bash" {
				background, _ := c.Args["run_in_background"].(bool)
				if !background {
					background, _ = c.Args["background"].(bool)
				}
				if cmd, _ := c.Args["command"].(string); !background && strings.TrimSpace(cmd) != "" {
					if dur, blocked := policy.DetectBlockingSleep(cmd); blocked {
						rt.logAudit(audit.AuditEntry{Event: "guard", Tool: name, Decision: "wait_guard_block", Detail: cmd})
						hint := "Blocking foreground sleep" + sleepDurationSuffix(dur) + " is disabled. For waiting on CI/builds/jobs: run the command with run_in_background=true and use job_output, or use a bounded `until <check>; do sleep 2; done` with a timeout. Do not retry sleep with a different duration."
						return handleHintCall(hint)
					}
				}
			}
			// A second identical background Bash launch while the first is
			// still running would duplicate the work (and the notification).
			if conversationGuards && name == "Bash" && isBackgroundBashArgs(c.Args) {
				if cmd, _ := c.Args["command"].(string); strings.TrimSpace(cmd) != "" {
					if dup, exists := rt.bgShells.runningDuplicate(dedup.sessionID, cmd); exists {
						rt.logAudit(audit.AuditEntry{Event: "guard", Tool: name, Decision: "duplicate_background_block", Detail: clipUTF8(cmd, 500)})
						hint := fmt.Sprintf("A background shell (%s) is already running this exact command. Do not start another; use job_output({\"shell_id\":%q}) to check its output or job_kill to stop it first.", dup.ID, dup.ID)
						return handleHintCall(hint)
					}
				}
			}
			if hint, hit := dedup.before(name, c.Args); hit {
				return handleHintCall(hint)
			}
			if conversationGuards {
				warn, loopErr := dedup.checkLoop(name, c.Args)
				if loopErr != nil {
					// The cortex engine treats a tool error as a tool result for
					// the model and keeps iterating, so unwinding requires
					// cancelling the active turn as well.
					rt.emitNotice("Loop guard stopped the turn: " + loopErr.Error())
					rt.logAudit(audit.AuditEntry{Event: "guard", Tool: name, Decision: "loop_guard_stop", Detail: loopErr.Error(), Error: true})
					rt.cancelActiveTurn()
					return nil, &cortextypes.FatalToolError{Err: loopErr, Reason: loopErr.Error()}
				}
				if warn != "" {
					// First detection: remind the model instead of killing the
					// turn, so it can change approach after seeing the warning.
					rt.emitNotice("Loop guard: " + warn)
					rt.steerActiveTurn("[loop-guard] Warning: " + warn)
				}
			}
		}
		guardOutput := func(out any, err error) error {
			if err != nil || dedup == nil || !conversationGuards || name != "job_output" {
				return nil
			}
			warn, pollErr := dedup.observeJobOutput(c.Args, out)
			if pollErr != nil {
				rt.emitNotice("Poll guard stopped the turn: " + pollErr.Error())
				rt.logAudit(audit.AuditEntry{Event: "guard", Tool: name, Decision: "poll_guard_stop", Detail: pollErr.Error(), Error: true})
				rt.cancelActiveTurn()
				return &cortextypes.FatalToolError{Err: pollErr, Reason: pollErr.Error()}
			}
			if warn != "" {
				rt.emitNotice("Poll guard: " + warn)
				rt.steerActiveTurn("[guard] Warning: " + warn)
			}
			return nil
		}
		turn := rt.currentTurn()
		execCtx := tools.WithCallID(ctx, c.ID)
		if name == "Bash" && isBackgroundBashArgs(c.Args) {
			// The pipeline cancels the per-call execution context right after
			// Execute returns; a background shell must outlive the tool call,
			// so detach cancellation here. The session's background manager
			// still cancels it on session/factory close.
			execCtx = context.WithoutCancel(execCtx)
		}
		if name == "job_output" {
			rt.waitForJobOutput(execCtx, c.Args)
		}
		if turn == nil {
			out, err := c.Tool.Execute(execCtx, c.Args)
			if dedup != nil {
				out = dedup.after(name, c.Args, out, err)
				rt.maybeJudgeProgress(execCtx, dedup)
				if conversationGuards {
					rt.remindRepeat(dedup, name, c.Args, err == nil && !toolResultIsError(out))
				}
			}
			rt.emitTodoEvent(name, out, err)
			if gerr := guardOutput(out, err); gerr != nil {
				return nil, gerr
			}
			rt.watchBackgroundShellResult(execCtx, name, c.Args, out)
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
			if conversationGuards {
				rt.remindRepeat(dedup, name, c.Args, err == nil && !toolResultIsError(out))
			}
		}
		rt.emitTodoEvent(name, out, err)
		if gerr := guardOutput(out, err); gerr != nil {
			return nil, gerr
		}
		rt.watchBackgroundShellResult(execCtx, name, c.Args, out)
		return out, err
	})
}

// remindRepeat appends an advisory repeat reminder to the model context when
// the same tool call has been repeated past a configured threshold. It never
// blocks the call or changes its result.
func (rt *Runtime) remindRepeat(dedup *toolDedupState, name string, args map[string]any, succeeded bool) {
	reminder := dedup.observeRepeat(name, args, succeeded)
	if reminder == "" {
		return
	}
	rt.emitNotice("Repeat reminder: " + reminder)
	rt.steerActiveTurn("[repeat-reminder] " + reminder)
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
