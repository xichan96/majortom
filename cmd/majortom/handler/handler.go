// Package handler implements the Gin handlers of the majortom web service.
package handler

import (
	"context"
	"net/http"
	"sync"

	"github.com/gorilla/websocket"

	"github.com/xichan96/majortom/internal/app/agent"
)

// Handler holds the single-process runtime and WebSocket turn state.
type Handler struct {
	rt    *agent.Runtime
	runMu sync.Mutex
	up    websocket.Upgrader

	runCancelMu sync.Mutex
	runCancel   context.CancelFunc
}

// New constructs the handler.
func New(rt *agent.Runtime) *Handler {
	return &Handler{
		rt: rt,
		up: websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }},
	}
}

func (h *Handler) setRunCancel(cancel context.CancelFunc) {
	h.runCancelMu.Lock()
	h.runCancel = cancel
	h.runCancelMu.Unlock()
}

func (h *Handler) clearRunCancel() {
	h.runCancelMu.Lock()
	h.runCancel = nil
	h.runCancelMu.Unlock()
}

func (h *Handler) interruptRun() {
	h.runCancelMu.Lock()
	cancel := h.runCancel
	h.runCancelMu.Unlock()
	if cancel != nil {
		cancel()
	}
}
