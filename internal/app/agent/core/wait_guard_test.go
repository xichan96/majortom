package core

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xichan96/majortom/internal/config"
)

// TestWaitGuardBlocksForegroundSleepInConversation reproduces the CI polling
// incident: a foreground `sleep N` Bash call must be answered with a hint
// pointing at run_in_background/job_output, without actually sleeping, and the
// turn must continue so the model can switch approach.
func TestWaitGuardBlocksForegroundSleepInConversation(t *testing.T) {
	dir := t.TempDir()
	llm, calls := newScriptedLLM(t, func(call int) string {
		if call == 1 {
			return toolCallSSEWithID("call_1", "Bash", `{"command":"sleep 30"}`)
		}
		return contentSSE("switched to background")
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
	var toolResults []string
	rt.Agent.OnEvent = func(ev Event) {
		if ev.Type == "tool_result" {
			toolResults = append(toolResults, ev.Content)
		}
	}
	if err := rt.Agent.RunTurn(context.Background(), "wait for CI"); err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if len(toolResults) == 0 || !strings.Contains(toolResults[0], "Blocking foreground sleep") {
		t.Fatalf("wait guard hint not delivered: %v", toolResults)
	}
	if *calls != 2 {
		t.Fatalf("model calls = %d, want 2", *calls)
	}
}

// TestWaitGuardAllowsBackgroundSleep verifies explicit background execution
// is not blocked by the foreground sleep guard.
func TestWaitGuardAllowsBackgroundSleep(t *testing.T) {
	dir := t.TempDir()
	llm, _ := newScriptedLLM(t, func(call int) string {
		if call == 1 {
			return toolCallSSEWithID("call_1", "Bash", `{"command":"sleep 0","run_in_background":true}`)
		}
		return contentSSE("done")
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
	var toolResults []string
	rt.Agent.OnEvent = func(ev Event) {
		if ev.Type == "tool_result" {
			toolResults = append(toolResults, ev.Content)
		}
	}
	if err := rt.Agent.RunTurn(context.Background(), "background sleep"); err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if len(toolResults) == 0 {
		t.Fatal("no tool result recorded")
	}
	if strings.Contains(toolResults[0], "Blocking foreground sleep") {
		t.Fatalf("background sleep was blocked: %q", toolResults[0])
	}
}

// TestWaitGuardSkippedForAutomatedRuntime verifies automated runs (scheduled
// tasks) are not subject to conversation-only guards.
func TestWaitGuardSkippedForAutomatedRuntime(t *testing.T) {
	dir := t.TempDir()
	llm, _ := newScriptedLLM(t, func(call int) string {
		if call == 1 {
			return toolCallSSEWithID("call_1", "Bash", `{"command":"sleep 0"}`)
		}
		return contentSSE("done")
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
	rt.SetAutomated(true)
	var toolResults []string
	rt.Agent.OnEvent = func(ev Event) {
		if ev.Type == "tool_result" {
			toolResults = append(toolResults, ev.Content)
		}
	}
	if err := rt.Agent.RunTurn(context.Background(), "automated"); err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	for _, r := range toolResults {
		if strings.Contains(r, "Blocking foreground sleep") {
			t.Fatalf("automated runtime should skip wait guard, got %q", r)
		}
	}
}
