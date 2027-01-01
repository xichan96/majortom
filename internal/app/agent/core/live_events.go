package core

import "sync"

// LiveEvent is one turn event paired with the session it belongs to, so a
// subscriber can filter by session without the emitter knowing about routing.
type LiveEvent struct {
	SessionID string
	Event     Event
}

// liveEventBuffer bounds the per-subscriber queue. A subscriber that cannot
// keep up (a stalled or dead WebSocket) drops its oldest queued events instead
// of blocking the turn, which is what the single-listener model did before:
// a slow consumer used to stall the agent.
const liveEventBuffer = 256

// LiveSubscriber is one connection's ordered event queue.
type LiveSubscriber struct {
	hub       *LiveEventHub
	sessionID string
	ch        chan LiveEvent
	done      chan struct{}
	once      sync.Once
}

// Events returns the ordered event channel of this subscription.
func (s *LiveSubscriber) Events() <-chan LiveEvent {
	if s == nil {
		return nil
	}
	return s.ch
}

// Done is closed when the subscription is torn down.
func (s *LiveSubscriber) Done() <-chan struct{} {
	if s == nil {
		return nil
	}
	return s.done
}

// Close tears the subscription down and removes it from the hub.
func (s *LiveSubscriber) Close() {
	if s == nil {
		return
	}
	s.hub.unsubscribe(s)
}

// LiveEventHub fans turn events out to the connections attached to a session.
// It is the event counterpart of TraceHub: the runtime emits once, every
// attached connection receives the same stream, and a connection that attaches
// mid-turn starts receiving the rest of it immediately. That is what lets a
// refreshed browser tab keep watching a turn it did not start.
type LiveEventHub struct {
	mu   sync.RWMutex
	subs map[string]map[*LiveSubscriber]struct{}
}

// NewLiveEventHub builds an empty hub.
func NewLiveEventHub() *LiveEventHub {
	return &LiveEventHub{subs: map[string]map[*LiveSubscriber]struct{}{}}
}

// Subscribe registers one connection for a session.
func (h *LiveEventHub) Subscribe(sessionID string) *LiveSubscriber {
	sub := &LiveSubscriber{
		hub:       h,
		sessionID: sessionID,
		ch:        make(chan LiveEvent, liveEventBuffer),
		done:      make(chan struct{}),
	}
	h.mu.Lock()
	if h.subs[sessionID] == nil {
		h.subs[sessionID] = map[*LiveSubscriber]struct{}{}
	}
	h.subs[sessionID][sub] = struct{}{}
	h.mu.Unlock()
	return sub
}

func (h *LiveEventHub) unsubscribe(sub *LiveSubscriber) {
	if h == nil || sub == nil {
		return
	}
	sub.once.Do(func() { close(sub.done) })
	h.mu.Lock()
	if set := h.subs[sub.sessionID]; set != nil {
		delete(set, sub)
		if len(set) == 0 {
			delete(h.subs, sub.sessionID)
		}
	}
	h.mu.Unlock()
}

// Publish delivers one event to every connection attached to the session. It
// never blocks: a full queue drops the oldest queued event (a live stream is
// only useful while it is current) or, when nothing can be dropped, the event.
func (h *LiveEventHub) Publish(sessionID string, ev Event) {
	if h == nil {
		return
	}
	h.mu.RLock()
	set := h.subs[sessionID]
	if len(set) == 0 {
		h.mu.RUnlock()
		return
	}
	subs := make([]*LiveSubscriber, 0, len(set))
	for sub := range set {
		subs = append(subs, sub)
	}
	h.mu.RUnlock()
	msg := LiveEvent{SessionID: sessionID, Event: ev}
	for _, sub := range subs {
		sub.enqueue(msg)
	}
}

func (s *LiveSubscriber) enqueue(msg LiveEvent) {
	select {
	case <-s.done:
		return
	default:
	}
	select {
	case s.ch <- msg:
		return
	default:
	}
	// Queue full: drop the oldest event to make room for the newest one.
	select {
	case <-s.ch:
	default:
	}
	select {
	case s.ch <- msg:
	default:
	}
}

// SubscriberCount reports how many connections are attached to a session.
func (h *LiveEventHub) SubscriberCount(sessionID string) int {
	if h == nil {
		return 0
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.subs[sessionID])
}
