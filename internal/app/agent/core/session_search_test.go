package core

import (
	"strings"
	"testing"

	"github.com/xichan96/majortom/internal/app/agent/adapters/store"
)

// TestSearchSessionsScopedHidesTaskSessionsAndScopesWorkspace covers the core wrapper: internal
// background-task sessions stay hidden, and the workspace scope reaches the store.
func TestSearchSessionsScopedHidesTaskSessionsAndScopesWorkspace(t *testing.T) {
	rt := newTestRuntime(t, "http://127.0.0.1:1/v1")
	root := rt.Store.Dir
	wsA := t.TempDir()
	wsB := t.TempDir()

	for _, tc := range []struct {
		id, ws string
	}{
		{"s1", wsA},
		{"s2", wsB},
		{"task-abc", wsA},
	} {
		if err := store.SaveSession(root, store.SessionData{
			ID:        tc.id,
			Workspace: tc.ws,
			Messages:  []store.Msg{{Role: "user", Content: "scoped needle here"}},
		}); err != nil {
			t.Fatalf("SaveSession(%s): %v", tc.id, err)
		}
	}

	all := SearchSessions(rt.Store, "needle", nil, 0)
	if len(all.Hits) != 2 {
		t.Fatalf("hits = %#v, want the two user sessions (task- sessions hidden)", all.Hits)
	}
	for _, h := range all.Hits {
		if strings.HasPrefix(h.SessionID, "task-") {
			t.Fatalf("hit %q should be hidden from user-facing results", h.SessionID)
		}
	}

	scoped := SearchSessionsScoped(rt.Store, "needle", SearchScope{Workspace: wsA})
	if len(scoped.Hits) != 1 || scoped.Hits[0].SessionID != "s1" {
		t.Fatalf("hits = %#v, want only s1 in workspace A", scoped.Hits)
	}
	if scoped.Total != 1 {
		t.Fatalf("total = %d, want 1", scoped.Total)
	}

	// A nil store reports an incomplete empty result instead of panicking.
	if res := SearchSessionsScoped(nil, "needle", SearchScope{}); res.Complete || len(res.Hits) != 0 {
		t.Fatalf("nil store result = %#v, want an incomplete empty result", res)
	}
}
