package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xichan96/cortex/session/chatstore"
)

func summaryTestMsg(role, content string) chatstore.Message {
	return chatstore.Message{Role: role, Content: content}
}

// A summary written by compaction must reach the session file immediately: a
// summary that only lives in the in-process cache is lost on a crash, and the
// next start would inject a stale (possibly wrong) summary.
func TestSaveSummaryPersistsToDisk(t *testing.T) {
	root := t.TempDir()
	id, err := NewSessionFile(root)
	if err != nil {
		t.Fatal(err)
	}
	rs := NewRoutingStore(root, 10)
	ctx := WithSessionID(context.Background(), id)

	if err := rs.SaveSummary(ctx, "real summary"); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(SessionsDir(root), id+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "real summary") {
		t.Fatalf("summary not flushed to %s: %s", path, raw)
	}
}

// Hybrid.Compress calls Clear and then SaveSummary. Clear must not wipe the
// summary, otherwise the session ends up with neither messages nor summary.
func TestClearKeepsSummaryForFollowingSave(t *testing.T) {
	root := t.TempDir()
	id, err := NewSessionFile(root)
	if err != nil {
		t.Fatal(err)
	}
	rs := NewRoutingStore(root, 10)
	ctx := WithSessionID(context.Background(), id)

	if err := rs.AddMessage(ctx, summaryTestMsg("user", "hello")); err != nil {
		t.Fatal(err)
	}
	if err := rs.SaveSummary(ctx, "compacted"); err != nil {
		t.Fatal(err)
	}
	if err := rs.Clear(ctx); err != nil {
		t.Fatal(err)
	}

	got, err := rs.GetSummary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got != "compacted" {
		t.Fatalf("Clear wiped the summary: %q", got)
	}
	if n, err := rs.StoredMessageCount(ctx); err != nil || n != 0 {
		t.Fatalf("Clear kept messages: n=%d err=%v", n, err)
	}
}

// ClearSummary is the /summary clear path: drop the summary, keep the messages,
// and make the cleared state durable.
func TestClearSummaryKeepsMessagesAndFlushes(t *testing.T) {
	root := t.TempDir()
	id, err := NewSessionFile(root)
	if err != nil {
		t.Fatal(err)
	}
	rs := NewRoutingStore(root, 10)
	ctx := WithSessionID(context.Background(), id)

	if err := rs.AddMessage(ctx, summaryTestMsg("user", "keep me")); err != nil {
		t.Fatal(err)
	}
	if err := rs.SaveSummary(ctx, "polluted"); err != nil {
		t.Fatal(err)
	}
	if err := rs.ClearSummary(ctx); err != nil {
		t.Fatal(err)
	}

	if got, err := rs.GetSummary(ctx); err != nil || got != "" {
		t.Fatalf("summary not cleared: %q %v", got, err)
	}
	if n, err := rs.StoredMessageCount(ctx); err != nil || n != 1 {
		t.Fatalf("messages lost: n=%d err=%v", n, err)
	}
	raw, err := os.ReadFile(filepath.Join(SessionsDir(root), id+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "polluted") {
		t.Fatalf("cleared summary still on disk: %s", raw)
	}
}
