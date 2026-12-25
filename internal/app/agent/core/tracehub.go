package core

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xichan96/majortom/internal/app/agent/telemetry"
)

// TraceHub fans live trace spans out to the WebSocket connections that
// subscribed to one session (docs/internals/inspector.md §4.3). It is the only
// consumer of turn identity: core generates turn_id, the hub broadcasts it.
//
// Delivery is non-blocking: each subscriber owns one ordered outbox, and a full
// outbox drops the message (or, for a turn summary, evicts the oldest queued
// ordinary message) instead of blocking the agent. Sequence numbers are
// assigned before enqueueing, so a drop is visible as a gap and never as
// out-of-order delivery.
type TraceHub struct {
	mu     sync.RWMutex
	subs   map[string]map[*TraceSubscriber]struct{}
	active map[string]activeTurn
}

// activeTurn is the hub's view of the turn currently running in a session.
type activeTurn struct {
	turnID    string
	ordinal   int64
	startedAt int64
	openSpans []telemetry.Event
}

// NewTraceHub builds an empty hub.
func NewTraceHub() *TraceHub {
	return &TraceHub{
		subs:   map[string]map[*TraceSubscriber]struct{}{},
		active: map[string]activeTurn{},
	}
}

// Subscribe registers one connection for a session and returns its subscriber
// with a fresh epoch. The subscription survives across turns; it is removed
// only by Unsubscribe or when the connection goes away.
func (h *TraceHub) Subscribe(sessionID string) *TraceSubscriber {
	sub := &TraceSubscriber{
		hub:       h,
		sessionID: sessionID,
		epoch:     newEpoch(),
		outbox:    make(chan traceMessage, traceOutboxSize),
		done:      make(chan struct{}),
	}
	sub.active.Store(true)
	h.mu.Lock()
	if h.subs[sessionID] == nil {
		h.subs[sessionID] = map[*TraceSubscriber]struct{}{}
	}
	h.subs[sessionID][sub] = struct{}{}
	h.mu.Unlock()
	return sub
}

// Unsubscribe removes one subscriber. It is safe to call twice and safe to
// call while a dispatch is in flight (the outbox channel is never closed).
func (h *TraceHub) Unsubscribe(sub *TraceSubscriber) {
	if h == nil || sub == nil {
		return
	}
	sub.close()
	h.mu.Lock()
	if set := h.subs[sub.sessionID]; set != nil {
		delete(set, sub)
		if len(set) == 0 {
			delete(h.subs, sub.sessionID)
		}
	}
	h.mu.Unlock()
}

// TurnStarted records the active turn of a session and broadcasts turn_started
// to every subscriber. It runs even when telemetry is off, so the Inspector can
// still show which turn is running.
func (h *TraceHub) TurnStarted(sessionID, turnID string, ordinal int64, startedAtUS int64) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.active[sessionID] = activeTurn{turnID: turnID, ordinal: ordinal, startedAt: startedAtUS}
	h.mu.Unlock()
	h.broadcast(sessionID, func(sub *TraceSubscriber) traceMessage {
		return traceMessage{
			Type:        "turn_started",
			Epoch:       sub.epoch,
			SessionID:   sessionID,
			TurnID:      turnID,
			Turn:        ordinal,
			StartedAtUS: startedAtUS,
		}
	})
}

// TurnFinished clears the active turn of a session and its open-span snapshot.
func (h *TraceHub) TurnFinished(sessionID, turnID string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	if cur, ok := h.active[sessionID]; ok && (turnID == "" || cur.turnID == turnID) {
		delete(h.active, sessionID)
	}
	h.mu.Unlock()
}

// Dispatch hands one span to every subscriber of the session. phase is "start"
// (a span that is still open) or "end" (a finished span). Storage spans are
// never pushed to the Inspector.
func (h *TraceHub) Dispatch(sessionID, phase string, ev telemetry.Event) {
	if h == nil || ev.Kind == telemetry.KindStorage {
		return
	}
	if phase == "start" {
		h.noteOpenSpan(sessionID, ev)
	} else {
		h.clearOpenSpan(sessionID, ev)
	}
	h.broadcast(sessionID, func(sub *TraceSubscriber) traceMessage {
		return traceMessage{
			Type:   "trace",
			Epoch:  sub.epoch,
			Phase:  phase,
			TurnID: ev.TurnID,
			Span:   &ev,
		}
	})
}

// ActiveTurnSnapshot returns the running turn and its open spans for a session
// (nil turn when idle). The snapshot is what a fresh subscription receives so a
// reconnect can restore the running LLM / tool rows.
func (h *TraceHub) ActiveTurnSnapshot(sessionID string) (*ActiveTurn, []telemetry.Event) {
	if h == nil {
		return nil, nil
	}
	h.mu.RLock()
	cur, ok := h.active[sessionID]
	h.mu.RUnlock()
	if !ok || cur.turnID == "" {
		return nil, nil
	}
	spans := make([]telemetry.Event, len(cur.openSpans))
	copy(spans, cur.openSpans)
	return &ActiveTurn{
		TurnID:      cur.turnID,
		Turn:        cur.ordinal,
		StartedAtUS: cur.startedAt,
		Status:      "running",
	}, spans
}

// ActiveTurnID returns the turn id currently running in a session, or "".
func (h *TraceHub) ActiveTurnID(sessionID string) string {
	if h == nil {
		return ""
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.active[sessionID].turnID
}

func (h *TraceHub) noteOpenSpan(sessionID string, ev telemetry.Event) {
	h.mu.Lock()
	cur, ok := h.active[sessionID]
	if !ok {
		h.mu.Unlock()
		return
	}
	cur.openSpans = upsertOpenSpan(cur.openSpans, ev)
	h.active[sessionID] = cur
	h.mu.Unlock()
}

func (h *TraceHub) clearOpenSpan(sessionID string, ev telemetry.Event) {
	h.mu.Lock()
	cur, ok := h.active[sessionID]
	if !ok {
		h.mu.Unlock()
		return
	}
	cur.openSpans = removeOpenSpan(cur.openSpans, ev)
	h.active[sessionID] = cur
	h.mu.Unlock()
}

func openSpanKeyOf(ev telemetry.Event) string {
	if ev.Kind == telemetry.KindLLM {
		return telemetry.KindLLM
	}
	return ev.Kind + ":" + ev.CallID + ":" + ev.Name
}

func upsertOpenSpan(spans []telemetry.Event, ev telemetry.Event) []telemetry.Event {
	key := openSpanKeyOf(ev)
	for i := range spans {
		if openSpanKeyOf(spans[i]) == key {
			spans[i] = ev
			return spans
		}
	}
	return append(spans, ev)
}

func removeOpenSpan(spans []telemetry.Event, ev telemetry.Event) []telemetry.Event {
	key := openSpanKeyOf(ev)
	for i := range spans {
		if openSpanKeyOf(spans[i]) == key {
			return append(spans[:i], spans[i+1:]...)
		}
	}
	return spans
}

// broadcast enqueues one message per subscriber of the session.
func (h *TraceHub) broadcast(sessionID string, build func(*TraceSubscriber) traceMessage) {
	h.mu.RLock()
	set := h.subs[sessionID]
	if len(set) == 0 {
		h.mu.RUnlock()
		return
	}
	subs := make([]*TraceSubscriber, 0, len(set))
	for sub := range set {
		subs = append(subs, sub)
	}
	h.mu.RUnlock()
	for _, sub := range subs {
		sub.enqueue(build(sub))
	}
}

// newEpoch returns a random 16-hex epoch. A reconnect or re-subscribe gets a
// new epoch, which tells the frontend to reset its seq tracking.
func newEpoch() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return hex.EncodeToString([]byte(time.Now().Format("150405.00")))
	}
	return hex.EncodeToString(b[:])
}

// traceOutboxSize bounds the per-subscriber queue. A slow connection drops
// messages instead of blocking the agent.
const traceOutboxSize = 256

// ActiveTurn is the running-turn metadata sent with trace_subscribed.
type ActiveTurn struct {
	TurnID      string `json:"turn_id"`
	Turn        int64  `json:"turn"`
	StartedAtUS int64  `json:"started_at_us"`
	Status      string `json:"status"`
}

// traceMessage is one message on the trace channel (turn_started / trace).
type traceMessage struct {
	Type        string           `json:"type"`
	Epoch       string           `json:"epoch"`
	Seq         int64            `json:"seq"`
	Phase       string           `json:"phase,omitempty"`
	SessionID   string           `json:"session_id,omitempty"`
	TurnID      string           `json:"turn_id,omitempty"`
	Turn        int64            `json:"turn,omitempty"`
	StartedAtUS int64            `json:"started_at_us,omitempty"`
	Span        *telemetry.Event `json:"span,omitempty"`
}

// TraceSubscriber is one connection's ordered trace outbox.
type TraceSubscriber struct {
	hub       *TraceHub
	sessionID string
	epoch     string
	seq       int64
	// mu guards seq and the outbox mutation (eviction) so enqueue is atomic.
	mu     sync.Mutex
	outbox chan traceMessage
	done   chan struct{}
	once   sync.Once
	active atomic.Bool
}

// Epoch returns the subscription epoch.
func (s *TraceSubscriber) Epoch() string {
	if s == nil {
		return ""
	}
	return s.epoch
}

// SessionID returns the subscribed session.
func (s *TraceSubscriber) SessionID() string {
	if s == nil {
		return ""
	}
	return s.sessionID
}

// Outbox returns the ordered message channel for the connection writer.
func (s *TraceSubscriber) Outbox() <-chan traceMessage {
	if s == nil {
		return nil
	}
	return s.outbox
}

// Done is closed when the subscription is torn down.
func (s *TraceSubscriber) Done() <-chan struct{} {
	if s == nil {
		return nil
	}
	return s.done
}

// Active reports whether the subscription still delivers messages.
func (s *TraceSubscriber) Active() bool {
	if s == nil {
		return false
	}
	return s.active.Load()
}

func (s *TraceSubscriber) close() {
	s.once.Do(func() {
		s.active.Store(false)
		close(s.done)
	})
}

// enqueue assigns the next seq and appends the message to the outbox. When the
// outbox is full:
//   - an ordinary message is dropped (its seq becomes a gap);
//   - a turn summary evicts the oldest queued ordinary message to make room, so
//     the summary still lands at the tail with its own seq and no reordering.
func (s *TraceSubscriber) enqueue(msg traceMessage) {
	if s == nil || !s.active.Load() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.active.Load() {
		return
	}
	s.seq++
	msg.Seq = s.seq
	msg.Epoch = s.epoch
	select {
	case s.outbox <- msg:
		return
	default:
	}
	if !isTurnSummary(msg) {
		return
	}
	// Make room by dropping the oldest queued ordinary message. The queue is
	// FIFO and never closed, so draining one entry is safe under s.mu.
	select {
	case dropped := <-s.outbox:
		if isTurnSummary(dropped) {
			// The oldest entry is itself a summary: put it back and give up
			// rather than evicting a summary for a summary.
			select {
			case s.outbox <- dropped:
			default:
			}
			return
		}
	default:
		return
	}
	select {
	case s.outbox <- msg:
	default:
	}
}

func isTurnSummary(msg traceMessage) bool {
	return msg.Type == "trace" && msg.Span != nil && msg.Span.Kind == telemetry.KindTurn
}
