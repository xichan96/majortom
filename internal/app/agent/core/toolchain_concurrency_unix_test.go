//go:build unix

package core

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xichan96/majortom/internal/config"
)

type scriptedToolCall struct {
	ID   string
	Name string
	Args string
}

func multiToolCallsSSE(calls []scriptedToolCall) string {
	var b strings.Builder
	for i, c := range calls {
		payload := fmt.Sprintf(
			`{"id":"c1","model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":%d,"id":%q,"type":"function","function":{"name":%q,"arguments":%q}}]},"finish_reason":null}]}`,
			i, c.ID, c.Name, c.Args)
		b.WriteString(sseData(payload))
	}
	b.WriteString(sseData(`{"id":"c1","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`))
	b.WriteString("data: [DONE]\n\n")
	return b.String()
}

// TestParallelReadOnlyToolBatch verifies that a batch of independent read-only
// tool calls executes concurrently (10-way scheduling, not the old 3-way cap).
func TestParallelReadOnlyToolBatch(t *testing.T) {
	dir := t.TempDir()
	const n = 8
	calls := make([]scriptedToolCall, 0, n)
	for i := 0; i < n; i++ {
		p := filepath.Join(dir, fmt.Sprintf("fifo-%d", i))
		if err := syscall.Mkfifo(p, 0o600); err != nil {
			t.Fatal(err)
		}
		calls = append(calls, scriptedToolCall{ID: fmt.Sprintf("call_%d", i), Name: "Read", Args: fmt.Sprintf(`{"file_path":%q}`, p)})
		go func(path string) {
			time.Sleep(200 * time.Millisecond)
			f, err := os.OpenFile(path, os.O_WRONLY, 0)
			if err != nil {
				return
			}
			_, _ = f.WriteString("ok\n")
			_ = f.Close()
		}(p)
	}
	llm, modelCalls := newScriptedLLM(t, func(call int) string {
		if call == 1 {
			return multiToolCallsSSE(calls)
		}
		return contentSSE("all read")
	})
	cfg := config.Config{
		Provider: "openai", BaseURL: llm.URL + "/v1", Model: "m", APIKey: "x",
		ApprovalMode: "manual", MaxSteps: 5, MemoryWindow: 50, DataDir: dir, CompressThreshold: 100000,
	}
	rt, err := NewRuntime(Options{Config: cfg, ConfigPath: filepath.Join(dir, "config.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)

	start := time.Now()
	if err := rt.Agent.RunTurn(context.Background(), "read all"); err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(start)
	if *modelCalls != 2 {
		t.Fatalf("model calls = %d, want 2", *modelCalls)
	}
	sum := rt.telemetry.LastSummary()
	if sum == nil || sum.ToolCalls != n {
		t.Fatalf("summary = %+v", sum)
	}
	if sum.ToolMaxConcurrent < 6 {
		t.Fatalf("max concurrent = %d, want >= 6 (elapsed %s)", sum.ToolMaxConcurrent, elapsed)
	}
	// 8 calls at 200ms each: 3-way concurrency would need ~600ms; 10-way ~200ms.
	if elapsed > 450*time.Millisecond {
		t.Fatalf("batch took %s, expected parallel execution under 450ms", elapsed)
	}
}
