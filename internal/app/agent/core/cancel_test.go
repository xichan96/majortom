package core

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestCancelTurnReturnsContextCanceled verifies that a user-interrupted turn surfaces
// context.Canceled to the host, not whatever error the aborted model stream happened to
// produce ("cancelled", a provider-level abort, or a misleading "empty reply" message).
// Hosts key "Turn interrupted." on errors.Is(err, context.Canceled).
func TestCancelTurnReturnsContextCanceled(t *testing.T) {
	// A stalled model stream: headers are flushed immediately, then the body blocks until
	// the request context is cancelled (i.e. until the turn is interrupted).
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-r.Context().Done()
	}))
	defer llm.Close()

	rt := newTestRuntime(t, llm.URL+"/v1")
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(150 * time.Millisecond)
		cancel()
	}()
	err := rt.Agent.RunTurn(ctx, "slow turn")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled turn error = %v, want context.Canceled", err)
	}
}
