package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"
)

// turnGate serializes turns of one session. core is the single owner of turn
// identity (docs/internals/inspector.md §3.1): a second entry point that tries
// to start a turn waits for the gate instead of overwriting the running turn.
type turnGate struct {
	mu sync.Mutex
}

var sessionTurnGates = struct {
	mu    sync.Mutex
	gates map[string]*turnGate
}{gates: map[string]*turnGate{}}

// gateFor returns the turn gate of one session, creating it on first use.
func gateFor(sessionID string) *turnGate {
	sessionTurnGates.mu.Lock()
	defer sessionTurnGates.mu.Unlock()
	g := sessionTurnGates.gates[sessionID]
	if g == nil {
		g = &turnGate{}
		sessionTurnGates.gates[sessionID] = g
	}
	return g
}

// newTurnID returns the 32-hex turn identity (16 random bytes).
func newTurnID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand failure is not recoverable; fall back to the clock so the
		// identity stays unique enough to group spans.
		return hex.EncodeToString([]byte(time.Now().Format("20060102150405.00000000")))
	}
	return hex.EncodeToString(b[:])
}

// turnMeta is the per-turn metadata core keeps for the active turn, decoupled
// from the telemetry switch: turn_id / started_at / ordinal exist even when
// telemetry is off.
type turnMeta struct {
	turnID    string
	startedAt time.Time
	ordinal   int64
}

// CurrentTurnID returns the turn id of the turn currently running in this
// runtime, or "" when idle. Hosts send it with tool_call / tool_result /
// approval_request / question_request / done even when telemetry is off.
func (rt *Runtime) CurrentTurnID() string {
	if rt == nil {
		return ""
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.currentTurnID
}

// CurrentTurnOrdinal returns the 1-based ordinal of the running turn.
func (rt *Runtime) CurrentTurnOrdinal() int64 {
	if rt == nil {
		return 0
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.turnOrdinal
}

// LastTurnID returns the identity of the most recently started turn. It stays
// readable after the turn ended, so a host can stamp done.turn_id once the
// turn lifecycle has already cleared the active turn.
func (rt *Runtime) LastTurnID() string {
	if rt == nil {
		return ""
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.lastTurnID
}

// beginTurn registers the active turn metadata and returns it.
func (rt *Runtime) beginTurn(turnID string, startedAt time.Time) turnMeta {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.turnOrdinal++
	rt.currentTurnID = turnID
	rt.currentTurnStartedAt = startedAt
	rt.lastTurnID = turnID
	rt.liveTurnText = ""
	return turnMeta{turnID: turnID, startedAt: startedAt, ordinal: rt.turnOrdinal}
}

// endTurn clears the active turn metadata when it still belongs to turnID.
func (rt *Runtime) endTurn(turnID string) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.currentTurnID == turnID {
		rt.currentTurnID = ""
		rt.currentTurnStartedAt = time.Time{}
	}
}

// LiveTurn describes the turn a session is running right now, so a host that
// attaches mid-turn (a refreshed browser tab, a reconnected WebSocket) can
// rebuild the streaming state instead of showing an empty transcript.
type LiveTurn struct {
	TurnID    string
	Turn      int64
	StartedAt time.Time
}

// LiveTurn returns the turn currently running in this runtime, or nil when idle.
func (rt *Runtime) LiveTurn() *LiveTurn {
	if rt == nil {
		return nil
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.currentTurnID == "" {
		return nil
	}
	return &LiveTurn{TurnID: rt.currentTurnID, Turn: rt.turnOrdinal, StartedAt: rt.currentTurnStartedAt}
}

// LiveTurnText returns the assistant text the running turn has produced so far,
// so a client that attaches mid-turn can render what it missed before the next
// delta arrives. Empty when no turn is running.
func (rt *Runtime) LiveTurnText() string {
	if rt == nil {
		return ""
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.liveTurnText
}

// appendLiveTurnText accumulates the assistant text of the running turn. It is
// reset by beginTurn, so the buffer only ever holds the current turn.
func (rt *Runtime) appendLiveTurnText(chunk string) {
	if rt == nil || chunk == "" {
		return
	}
	rt.mu.Lock()
	rt.liveTurnText += chunk
	rt.mu.Unlock()
}

// TurnOutcome classifies how a turn ended. Guards set it directly; cortex
// stop causes are mapped onto the same enum so hosts and evals do not depend
// on error message wording.
type TurnOutcome string

const (
	TurnOutcomeCompleted     TurnOutcome = "completed"
	TurnOutcomeLoopGuard     TurnOutcome = "loop_guard_stop"
	TurnOutcomeProgressJudge TurnOutcome = "progress_judge_stop"
	TurnOutcomeClassifier    TurnOutcome = "classifier_stop"
	TurnOutcomeMaxSteps      TurnOutcome = "max_steps_stop"
	TurnOutcomeContextWindow TurnOutcome = "context_stop"
	TurnOutcomeCancelled     TurnOutcome = "cancelled"
	TurnOutcomeError         TurnOutcome = "error"
)

// TurnResult is the structured result of the last turn of an Agent.
type TurnResult struct {
	Outcome TurnOutcome
	Reason  string
}

// classifyTurnOutcome maps a finished turn's error, guard state and cortex
// stop cause onto the structured outcome enum.
func classifyTurnOutcome(err error, ctx context.Context, dedup *toolDedupState, stopCause string) TurnOutcome {
	if err == nil {
		return TurnOutcomeCompleted
	}
	if dedup != nil {
		if o := dedup.turnStopOutcome(); o != "" {
			return o
		}
	}
	if ctx != nil && ctx.Err() != nil {
		return TurnOutcomeCancelled
	}
	switch stopCause {
	case "max_iterations":
		return TurnOutcomeMaxSteps
	case "context_window":
		return TurnOutcomeContextWindow
	case "doom_loop":
		return TurnOutcomeLoopGuard
	}
	return TurnOutcomeError
}
