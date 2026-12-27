package store

import (
	"context"
	"testing"

	"github.com/xichan96/cortex/session/chatstore"
)

// TestBeginSessionTurnStampsMessages covers the write-time stamping contract:
// AddMessage reads the scope inside the storage lock and writes Msg.TurnID.
func TestBeginSessionTurnStampsMessages(t *testing.T) {
	root := t.TempDir()
	id, err := NewSessionFile(root)
	if err != nil {
		t.Fatal(err)
	}
	rs := NewRoutingStore(root, 100)
	ctx := WithSessionID(context.Background(), id)

	// Outside a turn scope: no turn_id.
	if err := rs.AddMessage(ctx, chatstore.Message{Role: "user", Content: "outside"}); err != nil {
		t.Fatal(err)
	}
	token, err := BeginSessionTurn(id, "8f4c2a1b9d3e4f60a1b2c3d4e5f60718")
	if err != nil {
		t.Fatal(err)
	}
	if token == "" {
		t.Fatal("empty token")
	}
	for i := 0; i < 3; i++ {
		if err := rs.AddMessage(ctx, chatstore.Message{Role: "assistant", Content: "in turn"}); err != nil {
			t.Fatal(err)
		}
	}
	EndSessionTurn(id, token)
	if err := rs.AddMessage(ctx, chatstore.Message{Role: "user", Content: "after"}); err != nil {
		t.Fatal(err)
	}
	data, err := LoadSession(root, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Messages) != 5 {
		t.Fatalf("messages = %d, want 5", len(data.Messages))
	}
	if data.Messages[0].TurnID != "" || data.Messages[4].TurnID != "" {
		t.Errorf("messages outside the scope got a turn_id: %q / %q", data.Messages[0].TurnID, data.Messages[4].TurnID)
	}
	for i := 1; i <= 3; i++ {
		if data.Messages[i].TurnID != "8f4c2a1b9d3e4f60a1b2c3d4e5f60718" {
			t.Errorf("message %d turn_id = %q", i, data.Messages[i].TurnID)
		}
	}
}

// TestEndSessionTurnOnlyClearsMatchingToken verifies the token pairing: a
// stale end (a late defer from a previous turn) must not clear the scope of
// the turn that is running now.
func TestEndSessionTurnOnlyClearsMatchingToken(t *testing.T) {
	id := "sess-token"
	first, err := BeginSessionTurn(id, "11111111111111111111111111111111")
	if err != nil {
		t.Fatal(err)
	}
	second, err := BeginSessionTurn(id, "22222222222222222222222222222222")
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("two scopes share a token")
	}
	// The stale end is a no-op.
	EndSessionTurn(id, first)
	if got := CurrentSessionTurnID(id); got != "22222222222222222222222222222222" {
		t.Fatalf("scope after a stale end = %q, want the current turn", got)
	}
	EndSessionTurn(id, second)
	if got := CurrentSessionTurnID(id); got != "" {
		t.Fatalf("scope after the matching end = %q, want empty", got)
	}
}

// TestBeginSessionTurnRejectsEmptyInput guards the scope contract.
func TestBeginSessionTurnRejectsEmptyInput(t *testing.T) {
	if _, err := BeginSessionTurn("", "abc"); err == nil {
		t.Error("empty session id accepted")
	}
	if _, err := BeginSessionTurn("s", ""); err == nil {
		t.Error("empty turn id accepted")
	}
}

// TestCloneSessionDataKeepsTurnID checks the cache clone preserves the stamp.
func TestCloneSessionDataKeepsTurnID(t *testing.T) {
	in := SessionData{ID: "s", Messages: []Msg{{Role: "user", Content: "x", TurnID: "8f4c2a1b9d3e4f60a1b2c3d4e5f60718"}}}
	out := cloneSessionData(in)
	if out.Messages[0].TurnID != in.Messages[0].TurnID {
		t.Fatalf("clone turn_id = %q, want %q", out.Messages[0].TurnID, in.Messages[0].TurnID)
	}
}
