package core

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xichan96/cortex/pkg/shell"

	"github.com/xichan96/majortom/internal/config"
)

func TestBackgroundShellTimeoutTerminatesShell(t *testing.T) {
	mgr := shell.NewBackgroundShellManager()
	t.Cleanup(func() { _ = mgr.Close(context.Background()) })
	ctx := shell.WithBackgroundShellManager(context.Background(), mgr)
	dir := t.TempDir()
	bs, err := mgr.Start(ctx, dir, nil, "sleep 30")
	if err != nil {
		t.Fatal(err)
	}
	rt := &Runtime{
		Config: config.Config{
			BackgroundShellTimeoutSeconds:    1,
			BackgroundShellMaxTimeoutSeconds: 2,
		},
		bgShells: newBackgroundShellRegistry(),
	}
	rt.watchBackgroundShellResult(ctx, "Bash", map[string]any{
		"command":           "sleep 30",
		"run_in_background": true,
	}, map[string]any{"shell_id": bs.ID})

	deadline := time.Now().Add(5 * time.Second)
	for {
		list := rt.bgShells.list("")
		if len(list) == 1 && list[0].Status == "timed_out" {
			if !strings.Contains(list[0].Error, "timed out") {
				t.Fatalf("error = %q, want timed out", list[0].Error)
			}
			if list[0].FinishedAt.IsZero() {
				t.Fatal("timed out shell must have FinishedAt")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("shell not marked timed_out: %+v", list)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, still := mgr.Get(bs.ID); still {
		t.Fatal("timed out shell must be removed from the manager")
	}
}

func TestWaitForBackgroundShellChange(t *testing.T) {
	mgr := shell.NewBackgroundShellManager()
	t.Cleanup(func() { _ = mgr.Close(context.Background()) })
	dir := t.TempDir()
	bs, err := mgr.Start(context.Background(), dir, nil, "sleep 0.3; echo done")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if !waitForBackgroundShellChange(context.Background(), bs, 3*time.Second) {
		t.Fatal("expected to observe output change/completion")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("wait took too long: %s", time.Since(start))
	}
}

func TestDuplicateBackgroundCommandRejected(t *testing.T) {
	dir := t.TempDir()
	llm, _ := newScriptedLLM(t, func(call int) string {
		if call == 1 {
			return toolCallSSEWithID("call_1", "Bash", `{"command":"sleep 30","run_in_background":true}`)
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

	mgr := shell.NewBackgroundShellManager()
	t.Cleanup(func() { _ = mgr.Close(context.Background()) })
	bs, err := mgr.Start(context.Background(), dir, nil, "sleep 30")
	if err != nil {
		t.Fatal(err)
	}
	rt.bgShells.register("", bs.ID, "sleep 30", mgr, bs)

	var toolResults []string
	rt.Agent.OnEvent = func(ev Event) {
		if ev.Type == "tool_result" {
			toolResults = append(toolResults, ev.Content)
		}
	}
	if err := rt.Agent.RunTurn(context.Background(), "run it again"); err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if len(toolResults) == 0 || !strings.Contains(toolResults[0], "already running this exact command") {
		t.Fatalf("duplicate background hint not delivered: %v", toolResults)
	}
	if shells := rt.BackgroundShells(""); len(shells) != 1 {
		t.Fatalf("duplicate shell was started: %+v", shells)
	}
}
