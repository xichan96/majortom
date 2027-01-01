package core

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSessionExtraIsStableAcrossTurns guards the prompt-cache invariant: the
// session-level system prompt is the prefix providers cache on, so it must not
// change while the session object stays alive. Workspace rules are re-read from
// disk here, which is exactly the case that used to leak into the prompt.
func TestSessionExtraIsStableAcrossTurns(t *testing.T) {
	llm := newMockLLM(t, "ok")
	rt := newTestRuntime(t, llm.URL+"/v1")

	first := rt.sessionExtra()

	// Rewrite the workspace rules on disk: the cached prompt must not follow.
	rulesPath := filepath.Join(rt.workspaceDir(), ".mjt", "AGENTS.md")
	if err := os.MkdirAll(filepath.Dir(rulesPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rulesPath, []byte("# Rules\nNEVER do the thing.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := rt.sessionExtra(); got != first {
		t.Fatalf("session prompt changed mid-session:\n--- before ---\n%s\n--- after ---\n%s", first, got)
	}

	// A session rebuild is the one place the prompt is allowed to change.
	rt.closeActiveSession()
	if got := rt.sessionExtra(); got == first {
		t.Fatalf("session prompt did not pick up rules after rebuild: %q", got)
	}
}

// TestBackgroundInboxRidesOnUserMessage guards that background-task
// notifications reach the model as a user message instead of being folded into
// the system prompt, which would invalidate the cached prefix and force a
// session rebuild.
func TestBackgroundInboxRidesOnUserMessage(t *testing.T) {
	llm := &summaryMockLLM{reply: "ok"}
	srv := llm.server(t)
	rt := newBackgroundTaskTestRuntime(t, srv.URL+"/v1", nil)
	sid := rt.ActiveSessionID()
	if sid == "" {
		t.Fatal("empty session id")
	}
	rt.deliverTaskNotification(sid, inboxEntry{
		Kind: "background_task", TaskID: "t1", Status: TaskStatusDone,
		Summary: "build finished",
	})
	if got := rt.taskMgr.store.pendingInbox(sid); len(got) != 1 {
		t.Fatalf("pending inbox = %d, want 1", len(got))
	}

	before := rt.sessionExtra()
	if err := rt.Agent.RunTurn(context.Background(), "what happened?"); err != nil {
		t.Fatal(err)
	}
	if after := rt.sessionExtra(); after != before {
		t.Fatalf("system prompt changed after an inbox notification:\n--- before ---\n%s\n--- after ---\n%s", before, after)
	}

	req := llm.lastRequest()
	if len(req) == 0 {
		t.Fatal("no model request recorded")
	}
	joined := ""
	for _, m := range req {
		content, _ := m["content"].(string)
		joined += content + "\n"
	}
	if !strings.Contains(joined, "build finished") {
		t.Fatalf("inbox notification missing from the request: %q", joined)
	}
	if got := rt.taskMgr.store.pendingInbox(sid); len(got) != 0 {
		t.Fatalf("inbox entry was not marked delivered: %+v", got)
	}
	if strings.Contains(rt.sessionExtra(), "build finished") {
		t.Fatal("inbox notification leaked into the system prompt")
	}
}
