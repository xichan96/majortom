package router_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xichan96/majortom/cmd/majortom/router"
	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/di"
)

// newSettingsTestServer boots a runtime without an LLM: the settings endpoints never call the model.
func newSettingsTestServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("MAJORTOM_HOME", filepath.Join(dir, "home"))
	t.Setenv("MAJORTOM_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("MAJORTOM_MODEL", "")
	cfg := agent.Config{
		Provider: "openai", BaseURL: "http://127.0.0.1:1/v1", Model: "m", APIKey: "sk-test",
		ApprovalMode: "manual", MaxSteps: 5, MemoryWindow: 50, CompressThreshold: 100000, DataDir: filepath.Join(dir, "data"),
	}
	cfgPath := filepath.Join(dir, "cfg", "config.toml")
	rt, err := di.BuildRuntime(di.Params{Config: cfg, ConfigPath: cfgPath, Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)
	srv := httptest.NewServer(router.New(rt))
	t.Cleanup(srv.Close)
	return srv, cfgPath
}

// doJSON performs a JSON request and returns the status code with the raw body.
func doJSON(t *testing.T, method, url string, body any) (int, []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, url, rd)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode, raw
}

func TestSettingsGetSnapshot(t *testing.T) {
	srv, cfgPath := newSettingsTestServer(t)
	code, raw := doJSON(t, http.MethodGet, srv.URL+"/api/settings", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/settings = %d %s", code, raw)
	}
	var snap struct {
		Settings struct {
			Provider  string `json:"provider"`
			Model     string `json:"model"`
			APIKeySet bool   `json:"api_key_set"`
		} `json:"settings"`
		ConfigPath string `json:"config_path"`
		Roles      []any  `json:"roles"`
		Skills     []any  `json:"skills"`
	}
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if snap.Settings.Provider != "openai" || snap.Settings.Model != "m" || !snap.Settings.APIKeySet {
		t.Fatalf("unexpected settings: %s", raw)
	}
	if snap.ConfigPath != cfgPath {
		t.Fatalf("config_path = %q, want %q", snap.ConfigPath, cfgPath)
	}
	if strings.Contains(string(raw), "sk-test") {
		t.Fatalf("snapshot leaked the api key: %s", raw)
	}
}

func TestSettingsPutPersistsAndReloads(t *testing.T) {
	srv, cfgPath := newSettingsTestServer(t)
	body := map[string]any{
		"provider": "anthropic", "base_url": "https://api.anthropic.com", "model": "claude-sonnet-4",
		"approval_mode": "auto", "permission_profile": "ask", "max_steps": 12,
		"role_permissions":      map[string]string{"ops": "readonly"},
		"workspace_permissions": map[string]string{"/srv/prod": "readonly"},
		"model_aliases":         map[string]string{"fast": "openai/gpt-4o-mini"},
		"models":                []map[string]any{{"provider": "openai", "model": "gpt-4o-mini", "context_window": 128000}},
		"mcp_servers":           []map[string]any{{"name": "fs", "command": "npx", "args": []string{"-y", "x"}}},
		"hooks":                 []map[string]any{{"name": "g", "event": "before_tool", "command": "echo hi"}},
		"rules_text":            "# 全局规则\n\n测试规则\n",
	}
	code, raw := doJSON(t, http.MethodPut, srv.URL+"/api/settings", body)
	if code != http.StatusOK {
		t.Fatalf("PUT /api/settings = %d %s", code, raw)
	}
	var out struct {
		Saved           bool     `json:"saved"`
		Applied         []string `json:"applied"`
		RestartRequired []string `json:"restart_required"`
		ConfigPath      string   `json:"config_path"`
		Snapshot        struct {
			Settings struct {
				Provider      string            `json:"provider"`
				Model         string            `json:"model"`
				ApprovalMode  string            `json:"approval_mode"`
				MaxSteps      int               `json:"max_steps"`
				RolePerms     map[string]string `json:"role_permissions"`
				MCPServers    []any             `json:"mcp_servers"`
				Hooks         []any             `json:"hooks"`
				PermissionSet string            `json:"permission_profile"`
			} `json:"settings"`
			Rules struct {
				GlobalContent string `json:"global_content"`
			} `json:"rules"`
		} `json:"snapshot"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode put response: %v", err)
	}
	if !out.Saved || out.ConfigPath != cfgPath {
		t.Fatalf("unexpected save result: %s", raw)
	}
	if out.Snapshot.Settings.Provider != "anthropic" || out.Snapshot.Settings.Model != "claude-sonnet-4" {
		t.Fatalf("snapshot after save: %s", raw)
	}
	if out.Snapshot.Settings.ApprovalMode != "auto" || out.Snapshot.Settings.MaxSteps != 12 {
		t.Fatalf("approval/max_steps not applied: %s", raw)
	}
	if out.Snapshot.Settings.RolePerms["ops"] != "readonly" {
		t.Fatalf("role permissions not applied: %s", raw)
	}
	if !strings.Contains(out.Snapshot.Rules.GlobalContent, "测试规则") {
		t.Fatalf("rules not applied: %s", raw)
	}
	restart := strings.Join(out.RestartRequired, ",")
	if !strings.Contains(restart, "mcp_servers") || !strings.Contains(restart, "hooks") {
		t.Fatalf("restart_required = %v, want mcp_servers + hooks", out.RestartRequired)
	}
	// File content.
	rawFile, err := readFileString(cfgPath)
	if err != nil {
		t.Fatalf("config file: %v", err)
	}
	for _, want := range []string{`provider = "anthropic"`, `model = "claude-sonnet-4"`, `max_steps = 12`, `[[mcp_servers]]`} {
		if !strings.Contains(rawFile, want) {
			t.Fatalf("config.toml missing %q:\n%s", want, rawFile)
		}
	}
	// The follow-up GET sees the same state (persisted, not only in memory).
	code, raw = doJSON(t, http.MethodGet, srv.URL+"/api/settings", nil)
	if code != http.StatusOK || !strings.Contains(string(raw), `"model":"claude-sonnet-4"`) {
		t.Fatalf("GET after PUT = %d %s", code, raw)
	}
}

func TestSettingsPutRejectsBadDraft(t *testing.T) {
	srv, _ := newSettingsTestServer(t)
	code, raw := doJSON(t, http.MethodPut, srv.URL+"/api/settings", map[string]any{"provider": "nope"})
	if code != http.StatusBadRequest {
		t.Fatalf("bad provider = %d %s, want 400", code, raw)
	}
	code, raw = doJSON(t, http.MethodPut, srv.URL+"/api/settings", map[string]any{"compact_ratio": 2.5})
	if code != http.StatusBadRequest {
		t.Fatalf("bad ratio = %d %s, want 400", code, raw)
	}
}

func TestSettingsRolesCRUD(t *testing.T) {
	srv, _ := newSettingsTestServer(t)
	// Create a role through the API.
	code, raw := doJSON(t, http.MethodPost, srv.URL+"/api/settings/roles", map[string]any{
		"name": "auditor", "description": "审计", "model": "m2",
		"skills": []string{"a, b"}, "allow_tools": []string{"Read"}, "deny_tools": []string{"Bash"},
		"prompt": "你是审计员。",
	})
	if code != http.StatusOK {
		t.Fatalf("POST role = %d %s", code, raw)
	}
	var created struct {
		Path     string `json:"path"`
		Snapshot struct {
			Roles []struct {
				Name     string   `json:"name"`
				Editable bool     `json:"editable"`
				Skills   []string `json:"skills"`
			} `json:"roles"`
		} `json:"snapshot"`
	}
	if err := json.Unmarshal(raw, &created); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(created.Path, filepath.Join("roles", "auditor.md")) {
		t.Fatalf("role path = %q", created.Path)
	}
	found := false
	for _, r := range created.Snapshot.Roles {
		if r.Name == "auditor" {
			found = true
			if !r.Editable || len(r.Skills) != 2 {
				t.Fatalf("created role not editable/skills parsed: %+v", r)
			}
		}
	}
	if !found {
		t.Fatalf("created role missing from snapshot: %s", raw)
	}
	// Delete it.
	code, raw = doJSON(t, http.MethodDelete, srv.URL+"/api/settings/roles/auditor", nil)
	if code != http.StatusOK {
		t.Fatalf("DELETE role = %d %s", code, raw)
	}
	if strings.Contains(string(raw), `"name":"auditor"`) {
		t.Fatalf("deleted role still in snapshot: %s", raw)
	}
	// Invalid name is rejected with 400.
	code, _ = doJSON(t, http.MethodPost, srv.URL+"/api/settings/roles", map[string]any{"name": "../evil", "prompt": "x"})
	if code != http.StatusBadRequest {
		t.Fatalf("path traversal role name = %d, want 400", code)
	}
}

func TestSettingsTestConnectionEndpoint(t *testing.T) {
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/models") {
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{{"id": "m1"}, {"id": "m2"}}})
			return
		}
		http.Error(w, "unexpected", http.StatusOK)
	}))
	defer llm.Close()
	srv, _ := newSettingsTestServer(t)
	code, raw := doJSON(t, http.MethodPost, srv.URL+"/api/settings/test", map[string]any{
		"provider": "openai", "base_url": llm.URL + "/v1", "api_key": "sk-x", "model": "m1",
	})
	if code != http.StatusOK {
		t.Fatalf("POST /api/settings/test = %d %s", code, raw)
	}
	var out struct {
		OK      bool   `json:"ok"`
		Models  int    `json:"models"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if !out.OK || out.Models != 2 {
		t.Fatalf("test connection = %+v", out)
	}
	code, raw = doJSON(t, http.MethodPost, srv.URL+"/api/settings/test", map[string]any{
		"provider": "openai", "base_url": "http://127.0.0.1:1/v1", "api_key": "sk-x",
	})
	if code != http.StatusOK {
		t.Fatalf("failed test connection should still answer 200: %d %s", code, raw)
	}
	out.OK = false
	if err := json.Unmarshal(raw, &out); err != nil || out.OK {
		t.Fatalf("dead endpoint should report ok=false: %s", raw)
	}
}

func readFileString(path string) (string, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // G304: path is a test temp file created by the test itself
	return string(raw), err
}
