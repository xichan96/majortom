package scheduler_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/app/agent/scheduler"
	"github.com/xichan96/majortom/internal/di"
)

// fakeLLM serves a single streaming completion so an agent.task run can finish offline.
func fakeLLM(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{"delta": map[string]any{"content": "scheduled hello"}}},
		})
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: " + string(b) + "\n\ndata: [DONE]\n\n"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newTestRuntime(t *testing.T) *agent.Runtime {
	t.Helper()
	llm := fakeLLM(t)
	dir := t.TempDir()
	cfg := agent.Config{
		Provider: "openai", BaseURL: llm.URL + "/v1", Model: "m", APIKey: "x",
		ApprovalMode: "manual", MaxSteps: 5, MemoryWindow: 50, CompressThreshold: 100000, DataDir: dir,
	}
	rt, err := di.BuildRuntime(di.Params{Config: cfg, ConfigPath: filepath.Join(dir, "ops.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)
	return rt
}

func TestAgentTaskRun(t *testing.T) {
	rt := newTestRuntime(t)
	st, err := scheduler.NewStore(rt.Config.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	eng := scheduler.NewEngine(st, scheduler.NewRunner(rt, st))
	if err := eng.Start(); err != nil {
		t.Fatal(err)
	}
	defer eng.Stop()

	created, err := eng.Create(scheduler.Task{
		Name: "agent nightly", Type: scheduler.TypeAgentRun, Schedule: "0 3 * * *", Enabled: true, TimeoutSecs: 60,
		Config: scheduler.TaskConfig{Instruction: "say hello", MaxSteps: 3},
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err := eng.RunNow(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != scheduler.StatusOK {
		t.Fatalf("status = %s, error = %q, output = %q", run.Status, run.Error, run.Output)
	}
	if run.Output == "" {
		t.Fatal("expected assistant output in the run record")
	}
}

func TestAgentTaskUnknownSessionFails(t *testing.T) {
	rt := newTestRuntime(t)
	st, err := scheduler.NewStore(rt.Config.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	eng := scheduler.NewEngine(st, scheduler.NewRunner(rt, st))
	if err := eng.Start(); err != nil {
		t.Fatal(err)
	}
	defer eng.Stop()

	created, err := eng.Create(scheduler.Task{
		Name: "bad session", Type: scheduler.TypeAgentRun, Schedule: "0 3 * * *", Enabled: true, TimeoutSecs: 30,
		Config: scheduler.TaskConfig{Instruction: "hi", SessionID: "does-not-exist"},
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err := eng.RunNow(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != scheduler.StatusFailed {
		t.Fatalf("status = %s, want failed", run.Status)
	}
	if run.Error == "" {
		t.Fatal("expected an error message")
	}
}
