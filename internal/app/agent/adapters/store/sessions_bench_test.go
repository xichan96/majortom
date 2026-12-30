package store

import (
	"context"
	"fmt"
	"testing"
)

// BenchmarkRoutingStoreAppend measures the per-message persistence cost while a
// session grows, which is the hot path during multi-step tool loops.
func BenchmarkRoutingStoreAppend(b *testing.B) {
	for _, size := range []int{20, 80, 200} {
		b.Run(fmt.Sprintf("msgs=%d", size), func(b *testing.B) {
			dir := b.TempDir()
			id, err := NewSessionFile(dir)
			if err != nil {
				b.Fatal(err)
			}
			rs := NewRoutingStore(dir, 500)
			ctx := WithSessionID(context.Background(), id)
			payload := make([]byte, 4096)
			for i := range payload {
				payload[i] = 'x'
			}
			for i := 0; i < size; i++ {
				if err := rs.AddMessage(ctx, MsgToCortex(Msg{
					Role: "tool", ToolName: "Bash", ToolCallID: fmt.Sprintf("c%d", i),
					Content: fmt.Sprintf("result-%d-%s", i, payload),
				})); err != nil {
					b.Fatal(err)
				}
			}
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if err := rs.AddMessage(ctx, MsgToCortex(Msg{
					Role: "tool", ToolName: "Bash", ToolCallID: fmt.Sprintf("bench-%d", i),
					Content: fmt.Sprintf("result-%d-%s", i, payload),
				})); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkRoutingStoreReadLoop measures preparing model history on every
// iteration of a turn (the engine calls GetMessages before each LLM call).
func BenchmarkRoutingStoreReadLoop(b *testing.B) {
	for _, size := range []int{20, 80, 200} {
		b.Run(fmt.Sprintf("msgs=%d", size), func(b *testing.B) {
			dir := b.TempDir()
			id, err := NewSessionFile(dir)
			if err != nil {
				b.Fatal(err)
			}
			rs := NewRoutingStore(dir, 500)
			ctx := WithSessionID(context.Background(), id)
			payload := make([]byte, 4096)
			for i := range payload {
				payload[i] = 'x'
			}
			for i := 0; i < size; i++ {
				if err := rs.AddMessage(ctx, MsgToCortex(Msg{
					Role: "tool", ToolName: "Bash", ToolCallID: fmt.Sprintf("c%d", i),
					Content: fmt.Sprintf("result-%d-%s", i, payload),
				})); err != nil {
					b.Fatal(err)
				}
			}
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := rs.GetMessages(ctx, 0); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkListSessions measures the session list over a directory of histories. Before the
// sidecar index (session_index.go) every call deserialised and cloned each session file.
func BenchmarkListSessions(b *testing.B) {
	for _, sessions := range []int{10, 50} {
		b.Run(fmt.Sprintf("sessions=%d", sessions), func(b *testing.B) {
			dir := b.TempDir()
			payload := make([]byte, 4096)
			for i := range payload {
				payload[i] = 'x'
			}
			for i := 0; i < sessions; i++ {
				id, err := NewSessionFile(dir)
				if err != nil {
					b.Fatal(err)
				}
				msgs := make([]Msg, 0, 40)
				for j := 0; j < 20; j++ {
					msgs = append(msgs,
						Msg{Role: "user", Content: fmt.Sprintf("question-%d-%s", j, payload)},
						Msg{Role: "assistant", Content: fmt.Sprintf("answer-%d-%s", j, payload)},
					)
				}
				if err := SaveSession(dir, SessionData{ID: id, Messages: msgs}); err != nil {
					b.Fatal(err)
				}
			}
			// Warm the index so the benchmark measures the steady-state list path.
			if got := ListSessions(dir, 0); len(got) != sessions {
				b.Fatalf("expected %d sessions, got %d", sessions, len(got))
			}
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if got := ListSessions(dir, 0); len(got) != sessions {
					b.Fatalf("expected %d sessions, got %d", sessions, len(got))
				}
			}
		})
	}
}
