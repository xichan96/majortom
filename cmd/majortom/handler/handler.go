// Package handler implements the Gin handlers of the majortom web service.
package handler

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/xichan96/majortom/internal/app/agent"
)

// Handler holds the host runtime (shared services: store, policy, audit, hooks, MCP) and one
// sessionSlot per session that currently has a live WebSocket connection or a running turn.
// Each slot owns a dedicated agent.Runtime, so different sessions run turns in parallel; turns
// inside one session are still serialized.
type Handler struct {
	rt *agent.Runtime
	up websocket.Upgrader

	mu       sync.Mutex
	sessions map[string]*sessionSlot
}

// sessionIdleTTL is how long a session runtime is kept after its last connection closed, so a
// reconnect (frontend retry, TUI refresh) keeps per-session state such as plan mode, the active
// role or a switched model.
const sessionIdleTTL = 10 * time.Minute

// sessionSlot binds one session id to its dedicated runtime.
type sessionSlot struct {
	id   string
	rt   *agent.Runtime
	mu   sync.Mutex // serializes turns of this session (one turn at a time)
	refs int        // guarded by Handler.mu: open connections + running turns
	// idle is armed (guarded by Handler.mu) once refs drops to zero; it closes the runtime when
	// nobody reconnects in time.
	idle *time.Timer

	cancelMu sync.Mutex
	cancel   context.CancelFunc
}

func (s *sessionSlot) setCancel(cancel context.CancelFunc) {
	s.cancelMu.Lock()
	s.cancel = cancel
	s.cancelMu.Unlock()
}

func (s *sessionSlot) clearCancel() {
	s.cancelMu.Lock()
	s.cancel = nil
	s.cancelMu.Unlock()
}

// interrupt cancels the turn currently running in this session (no-op when the session is idle).
func (s *sessionSlot) interrupt() {
	if s == nil {
		return
	}
	s.cancelMu.Lock()
	cancel := s.cancel
	s.cancelMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// New constructs the handler.
func New(rt *agent.Runtime) *Handler {
	return &Handler{
		rt:       rt,
		up:       websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }},
		sessions: map[string]*sessionSlot{},
	}
}

// hold returns the slot bound to sessionID, creating its runtime on first use, and increments the
// slot's reference count. The returned func must be called when the caller is done. The runtime
// is built without holding the handler lock, so a slow factory build for one session does not
// block other sessions.
func (h *Handler) hold(sessionID string) (*sessionSlot, func(), error) {
	h.mu.Lock()
	if slot := h.sessions[sessionID]; slot != nil {
		h.acquireLocked(slot)
		h.mu.Unlock()
		return slot, h.releaseFunc(slot), nil
	}
	h.mu.Unlock()

	rt, err := agent.NewSessionRuntime(h.rt, sessionID)
	if err != nil {
		return nil, nil, err
	}

	h.mu.Lock()
	if slot := h.sessions[sessionID]; slot != nil {
		// Another connection created the slot meanwhile; keep the first runtime.
		h.acquireLocked(slot)
		h.mu.Unlock()
		rt.Close()
		return slot, h.releaseFunc(slot), nil
	}
	slot := &sessionSlot{id: sessionID, rt: rt}
	h.sessions[sessionID] = slot
	h.acquireLocked(slot)
	h.mu.Unlock()
	return slot, h.releaseFunc(slot), nil
}

// acquireLocked bumps the reference count and disarms the idle close timer (caller holds h.mu).
func (h *Handler) acquireLocked(slot *sessionSlot) {
	slot.refs++
	if slot.idle != nil {
		slot.idle.Stop()
		slot.idle = nil
	}
}

// retain increments the reference count of an existing slot. A running turn holds its own
// reference so the runtime stays alive even if every WebSocket closes mid-turn.
func (h *Handler) retain(slot *sessionSlot) func() {
	h.mu.Lock()
	h.acquireLocked(slot)
	h.mu.Unlock()
	return h.releaseFunc(slot)
}

// goSession runs fn in the background while holding a reference on the session slot, so the
// session runtime survives a closing WebSocket until the work finishes.
func (h *Handler) goSession(slot *sessionSlot, fn func()) {
	release := h.retain(slot)
	go func() {
		defer release()
		fn()
	}()
}

func (h *Handler) releaseFunc(slot *sessionSlot) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			h.mu.Lock()
			slot.refs--
			if slot.refs <= 0 {
				// Keep the runtime around briefly so a reconnect keeps per-session state; close it
				// once nobody comes back.
				slot.refs = 0
				if slot.idle == nil {
					slot.idle = time.AfterFunc(sessionIdleTTL, func() { h.closeIdle(slot) })
				}
			}
			h.mu.Unlock()
		})
	}
}

// closeIdle closes the runtime of a slot that stayed unreferenced for sessionIdleTTL.
func (h *Handler) closeIdle(slot *sessionSlot) {
	h.mu.Lock()
	var closing *agent.Runtime
	if slot.refs <= 0 && h.sessions[slot.id] == slot {
		delete(h.sessions, slot.id)
		closing = slot.rt
	}
	slot.idle = nil
	h.mu.Unlock()
	if closing != nil {
		closing.Close()
	}
}
