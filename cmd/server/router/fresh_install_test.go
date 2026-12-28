package router_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/xichan96/majortom/cmd/server/router"
	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/di"
)

// TestFreshInstallConfiguresViaWebAPI covers the fresh-install path: no model configured, the
// server still starts and the LLM can be configured from the web console settings API.
func TestFreshInstallConfiguresViaWebAPI(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MAJORTOM_HOME", filepath.Join(dir, "home"))
	t.Setenv("MAJORTOM_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("MAJORTOM_MODEL", "")
	cfg := agent.Config{
		Provider: "openai", BaseURL: "https://api.openai.com/v1", Model: "",
		ApprovalMode: "manual", MaxSteps: 5, MemoryWindow: 50, CompressThreshold: 100000,
		DataDir: filepath.Join(dir, "data"),
	}
	cfgPath := filepath.Join(dir, "cfg", "config.toml")
	rt, err := di.BuildRuntime(di.Params{Config: cfg, ConfigPath: cfgPath, Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatalf("BuildRuntime without model: %v", err)
	}
	t.Cleanup(rt.Close)
	srv := httptest.NewServer(router.New(rt))
	t.Cleanup(srv.Close)

	code, raw := doJSON(t, http.MethodPut, srv.URL+"/api/settings", map[string]any{
		"provider": "openai", "base_url": "http://127.0.0.1:1/v1",
		"model": "m1", "api_key": "sk-x",
	})
	if code != http.StatusOK {
		t.Fatalf("PUT /api/settings = %d %s", code, raw)
	}
	if rt.Config.Model != "m1" || rt.Config.APIKey != "sk-x" {
		t.Fatalf("runtime config not applied: %+v", rt.Config)
	}
	code, raw = doJSON(t, http.MethodGet, srv.URL+"/api/settings", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/settings = %d %s", code, raw)
	}
}
