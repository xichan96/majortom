package router_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/xichan96/majortom/cmd/server/router"
	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/di"
)

func newSchedulerTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	dir := t.TempDir()
	cfg := agent.Config{
		Provider: "openai", BaseURL: "http://127.0.0.1:1/v1", Model: "m", APIKey: "x",
		ApprovalMode: "manual", MaxSteps: 5, MemoryWindow: 50, CompressThreshold: 100000, DataDir: dir,
	}
	rt, err := di.BuildRuntime(di.Params{Config: cfg, ConfigPath: filepath.Join(dir, "ops.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)
	srv := httptest.NewServer(router.New(rt))
	t.Cleanup(srv.Close)
	return srv
}

func TestScheduledTasksAPI(t *testing.T) {
	srv := newSchedulerTestServer(t)

	// Empty list.
	code, body := doJSON(t, http.MethodGet, srv.URL+"/api/scheduled-tasks", nil)
	if code != http.StatusOK {
		t.Fatalf("list: %d %s", code, body)
	}

	// Create.
	create := map[string]any{
		"name":            "echo task",
		"type":            "script",
		"schedule":        "0 3 * * *",
		"enabled":         true,
		"timeout_seconds": 30,
		"config":          map[string]any{"script": "echo hello"},
	}
	code, body = doJSON(t, http.MethodPost, srv.URL+"/api/scheduled-tasks", create)
	if code != http.StatusOK {
		t.Fatalf("create: %d %s", code, body)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &created); err != nil || created.ID == "" {
		t.Fatalf("create response = %s", body)
	}

	// Invalid create is rejected.
	code, _ = doJSON(t, http.MethodPost, srv.URL+"/api/scheduled-tasks", map[string]any{
		"type": "script", "schedule": "bogus", "config": map[string]any{"script": "echo hi"},
	})
	if code != http.StatusBadRequest {
		t.Fatalf("invalid create: %d", code)
	}

	// Get.
	code, body = doJSON(t, http.MethodGet, srv.URL+"/api/scheduled-tasks/"+created.ID, nil)
	if code != http.StatusOK || !bytes.Contains(body, []byte("echo task")) {
		t.Fatalf("get: %d %s", code, body)
	}
	code, _ = doJSON(t, http.MethodGet, srv.URL+"/api/scheduled-tasks/missing", nil)
	if code != http.StatusNotFound {
		t.Fatalf("get missing: %d", code)
	}

	// Update.
	update := map[string]any{
		"name": "echo task v2", "type": "script", "schedule": "*/5 * * * *", "enabled": true,
		"timeout_seconds": 30, "config": map[string]any{"script": "echo hello"},
	}
	code, body = doJSON(t, http.MethodPut, srv.URL+"/api/scheduled-tasks/"+created.ID, update)
	if code != http.StatusOK || !bytes.Contains(body, []byte("echo task v2")) {
		t.Fatalf("update: %d %s", code, body)
	}

	// Manual run.
	code, body = doJSON(t, http.MethodPost, srv.URL+"/api/scheduled-tasks/"+created.ID+"/run", nil)
	if code != http.StatusOK {
		t.Fatalf("run: %d %s", code, body)
	}
	var run struct {
		Status  string `json:"status"`
		Output  string `json:"output"`
		Trigger string `json:"trigger"`
	}
	if err := json.Unmarshal(body, &run); err != nil {
		t.Fatalf("run response: %s", body)
	}
	if run.Status != "ok" || run.Trigger != "manual" {
		t.Fatalf("run = %+v", run)
	}

	// Runs list.
	code, body = doJSON(t, http.MethodGet, srv.URL+"/api/scheduled-tasks/"+created.ID+"/runs", nil)
	if code != http.StatusOK || !bytes.Contains(body, []byte(`"runs"`)) {
		t.Fatalf("runs: %d %s", code, body)
	}

	// List now carries the last run summary.
	code, body = doJSON(t, http.MethodGet, srv.URL+"/api/scheduled-tasks", nil)
	if code != http.StatusOK || !bytes.Contains(body, []byte("last_run")) {
		t.Fatalf("list with last_run: %d %s", code, body)
	}

	// Delete.
	code, _ = doJSON(t, http.MethodDelete, srv.URL+"/api/scheduled-tasks/"+created.ID, nil)
	if code != http.StatusOK {
		t.Fatalf("delete: %d", code)
	}
	code, _ = doJSON(t, http.MethodDelete, srv.URL+"/api/scheduled-tasks/"+created.ID, nil)
	if code != http.StatusNotFound {
		t.Fatalf("delete missing: %d", code)
	}
}
