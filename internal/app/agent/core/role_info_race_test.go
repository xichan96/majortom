package core

import (
	"sync"
	"testing"
)

// TestActiveRoleInfoConcurrentAccess guards against the data race between
// tool-call goroutines: cortex executes independent read-only tool calls in
// parallel, and every call consults the session tool policy, which reads the
// active role. ActiveRoleInfo used to (re)discover roles without holding
// rt.mu, so concurrent callers raced on rt.Roles.
func TestActiveRoleInfoConcurrentAccess(t *testing.T) {
	rt := newTestRuntime(t, "http://127.0.0.1:1/v1")

	// Force the cold-runtime path: no roles cached yet, so every concurrent
	// caller would try to run discovery.
	rt.mu.Lock()
	rt.Roles = nil
	rt.mu.Unlock()

	const (
		workers = 16
		rounds  = 25
	)

	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < rounds; j++ {
				_, _ = rt.ActiveRoleInfo()
				_ = rt.currentToolPolicy()
			}
		}()
	}
	close(start)
	wg.Wait()

	if _, ok := rt.ActiveRoleInfo(); ok {
		// A role may or may not exist depending on the host's ~/.majortom;
		// either way the call must be safe and return without hanging.
		_ = ok
	}
}
