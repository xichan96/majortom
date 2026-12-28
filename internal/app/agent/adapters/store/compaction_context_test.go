package store

import (
	"context"
	"strings"
	"testing"

	"github.com/xichan96/cortex/session/chatstore"
)

// A long turn can store one user message + one assistant message followed by
// more than memory_window tool results. GetMessages(0) is used by
// Hybrid.Compress as "all history"; truncating it to the window left only tool
// messages, so the summary lost the user request and the assistant's question
// and the next "yes" had no antecedent.
func TestGetMessagesZeroReturnsFullHistoryAcrossLongToolTurn(t *testing.T) {
	root := t.TempDir()
	id, err := NewSessionFile(root)
	if err != nil {
		t.Fatal(err)
	}
	rs := NewRoutingStore(root, 100)
	ctx := WithSessionID(context.Background(), id)

	if err := rs.AddMessage(ctx, summaryTestMsg("user", "配置 LLM 并修复 fresh install")); err != nil {
		t.Fatal(err)
	}
	if err := rs.AddMessage(ctx, summaryTestMsg("assistant", "下一步可选操作：1. push 2. 提 PR")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 130; i++ {
		if err := rs.AddMessage(ctx, summaryTestMsg("tool", "tool result")); err != nil {
			t.Fatal(err)
		}
	}

	msgs, err := rs.GetMessages(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 132 {
		t.Fatalf("GetMessages(0) returned %d messages, want all 132", len(msgs))
	}
	if msgs[0].Role != "user" || msgs[1].Role != "assistant" {
		t.Fatalf("leading conversation messages lost: first=%q second=%q", msgs[0].Role, msgs[1].Role)
	}
	// An explicit positive limit still returns the newest N messages.
	recent, err := rs.GetMessages(ctx, 20)
	if err != nil || len(recent) != 20 {
		t.Fatalf("GetMessages(20) = %d msgs, err=%v", len(recent), err)
	}
}

func TestHybridCompressKeepsConversationContextAfterLongToolTurn(t *testing.T) {
	root := t.TempDir()
	id, err := NewSessionFile(root)
	if err != nil {
		t.Fatal(err)
	}
	rs := NewRoutingStore(root, 100)
	ctx := WithSessionID(context.Background(), id)

	const userAsk = "在终端输入 mjt 提示 LLM 尚未配置"
	const assistantReply = "下一步可选操作：1. push 2. 提 PR。需要我执行 push 吗？"
	if err := rs.AddMessage(ctx, summaryTestMsg("user", userAsk)); err != nil {
		t.Fatal(err)
	}
	if err := rs.AddMessage(ctx, summaryTestMsg("assistant", assistantReply)); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 130; i++ {
		if err := rs.AddMessage(ctx, summaryTestMsg("tool", strings.Repeat("tool-output ", 400))); err != nil {
			t.Fatal(err)
		}
	}

	h := chatstore.NewHybrid(id, rs, nil, &chatstore.Config{
		KeepRecentCount:     10,
		MaxRecentTailTokens: 10,
	})
	if err := h.Compress(ctx); err != nil {
		t.Fatalf("Compress: %v", err)
	}
	data, err := LoadSession(root, id)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(data.Summary, "1 user") || !strings.Contains(data.Summary, "1 assistant") {
		t.Fatalf("summary lost user/assistant scope:\n%s", data.Summary)
	}
	if !strings.Contains(data.Summary, userAsk) {
		t.Fatalf("summary lost the user request:\n%s", data.Summary)
	}
	if !strings.Contains(data.Summary, "需要我执行 push 吗") {
		t.Fatalf("summary lost the assistant question:\n%s", data.Summary)
	}
}
