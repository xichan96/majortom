package core

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xichan96/majortom/internal/config"
)

func toolCallSSEWithID(id, name, args string) string {
	return sseData(fmt.Sprintf(
		`{"id":"c1","model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":%q,"type":"function","function":{"name":%q,"arguments":%s}}]},"finish_reason":null}]}`,
		id, name, mustJSONString(args))) +
		sseData(`{"id":"c1","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`) +
		"data: [DONE]\n\n"
}

// TestAlternatingBashLoopStopsTurn reproduces the incident where the model
// alternated two Bash commands forever. The first full cycle only warns the
// model; if it keeps looping the turn is unwound instead of continuing to
// spend model requests.
func TestAlternatingBashLoopStopsTurn(t *testing.T) {
	dir := t.TempDir()
	cmds := []string{`{"command":"echo a"}`, `{"command":"echo b"}`}
	llm, calls := newScriptedLLM(t, func(call int) string {
		if call > 7 {
			return contentSSE("recovered")
		}
		return toolCallSSEWithID(fmt.Sprintf("call_%d", call), "Bash", cmds[(call-1)%2])
	})
	cfg := config.Config{
		Provider: "openai", BaseURL: llm.URL + "/v1", Model: "m", APIKey: "x",
		ApprovalMode: "auto", MaxSteps: 0, MemoryWindow: 50, DataDir: dir, CompressThreshold: 100000,
	}
	rt, err := NewRuntime(Options{Config: cfg, ConfigPath: filepath.Join(dir, "config.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)

	err = rt.Agent.RunTurn(context.Background(), "loop forever")
	if err == nil || !strings.Contains(err.Error(), "repeated tool-call cycle") {
		t.Fatalf("RunTurn error = %v, want repeated tool-call cycle", err)
	}
	if *calls != 7 {
		t.Fatalf("first turn model calls = %d, want 7 (6th call warns, 7th aborts)", *calls)
	}
	// The session must be clean after the aborted turn: a follow-up turn works.
	if err := rt.Agent.RunTurn(context.Background(), "next"); err != nil {
		t.Fatalf("follow-up turn after loop stop: %v", err)
	}
	if *calls != 8 {
		t.Fatalf("total model calls = %d, want 8", *calls)
	}
}
