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
