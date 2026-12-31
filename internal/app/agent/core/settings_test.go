package core

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/xichan96/majortom/internal/appdto"
	"github.com/xichan96/majortom/internal/config"
)

func strp(s string) *string   { return &s }
func intp(n int) *int         { return &n }
func boolp(b bool) *bool      { return &b }
func fltp(f float64) *float64 { return &f }

func TestSettingsSnapshotReflectsRuntimeConfig(t *testing.T) {
	rt := newTestRuntime(t, "")
	rt.Config.ReasoningEffort = "high"
	rt.Config.RolePermissions = map[string]string{"ops": "ask"}
	snap := rt.SettingsSnapshot()
	if snap.Settings.Provider != "openai" || snap.Settings.Model != "m" {
		t.Fatalf("snapshot settings = %+v", snap.Settings)
	}
	if snap.Settings.ReasoningEffort != "high" || snap.Settings.RolePermissions["ops"] != "ask" {
		t.Fatalf("snapshot lost fields: %+v", snap.Settings)
	}
	if !snap.Settings.APIKeySet || snap.Settings.APIKeyMask == "" {
		t.Fatalf("api_key_set / api_key_mask missing: %+v", snap.Settings)
	}
	rawJSON, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawJSON), `"api_key":"x"`) || strings.Contains(string(rawJSON), `"api_key":"sk-`) {
		t.Fatalf("snapshot leaked the raw api key: %s", rawJSON)
	}
	if snap.ConfigPath == "" || snap.Home == "" || snap.Workspace == "" {
		t.Fatalf("snapshot paths missing: %+v", snap)
	}
	if snap.Rules.GlobalPath == "" || !strings.HasSuffix(snap.Rules.GlobalPath, "AGENTS.md") {
		t.Fatalf("rules global path = %q", snap.Rules.GlobalPath)
	}
}

func TestSettingsLanguageDefaultsAndUpdates(t *testing.T) {
	rt := newTestRuntime(t, "")
	if got := rt.SettingsSnapshot().Settings.Language; got != "zh" {
		t.Fatalf("default language = %q, want zh", got)
	}
	res, err := rt.SaveSettings(appdto.SettingsUpdate{Language: strp("EN ")})
	if err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if !res.Saved {
		t.Fatal("expected saved=true")
	}
	if got := rt.SettingsSnapshot().Settings.Language; got != "en" {
		t.Fatalf("language after save = %q, want en", got)
	}
	if _, err := rt.SaveSettings(appdto.SettingsUpdate{Language: strp("fr")}); err == nil {
		t.Fatal("expected an error for an unsupported language")
	}
}

func TestSaveSettingsWritesConfigAndAppliesLive(t *testing.T) {
	rt := newTestRuntime(t, "")
	up := appdto.SettingsUpdate{
		Provider:          strp("anthropic"),
		BaseURL:           strp("https://api.anthropic.com"),
		Model:             strp("claude-sonnet-4"),
		ReasoningEffort:   strp("medium"),
		ContextWindow:     intp(200000),
		MaxTokens:         intp(8192),
		ApprovalMode:      strp("auto"),
		PermissionProfile: strp("readonly"),
		AutoCompact:       boolp(false),
		CompactRatio:      fltp(0.6),
		ModelAliases:      &map[string]string{"fast": "openai/gpt-4o-mini"},
	}
	res, err := rt.SaveSettings(up)
	if err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if !res.Saved {
		t.Fatal("expected saved=true")
	}
	if len(res.RestartRequired) != 0 {
		t.Fatalf("unexpected restart keys: %v", res.RestartRequired)
	}
	// Live state applied.
	if rt.Config.Provider != "anthropic" || rt.Config.Model != "claude-sonnet-4" {
		t.Fatalf("runtime config not reloaded: %+v", rt.Config)
	}
	if rt.Config.ApprovalMode != "auto" || rt.Policy.Mode() != "auto" {
		t.Fatalf("approval mode not applied: cfg=%q policy=%q", rt.Config.ApprovalMode, rt.Policy.Mode())
	}
	if rt.EffectivePermissionProfile() != "readonly" {
		t.Fatalf("permission profile not applied: %q", rt.EffectivePermissionProfile())
	}
	if rt.ContextWindow() != 200000 {
		t.Fatalf("context window not applied: %d", rt.ContextWindow())
	}
	// File written.
	raw, err := os.ReadFile(res.ConfigPath)
	if err != nil {
		t.Fatalf("config file not written: %v", err)
	}
	for _, want := range []string{`provider = "anthropic"`, `model = "claude-sonnet-4"`, `max_tokens = 8192`, `auto_compact = false`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("config file missing %q:\n%s", want, raw)
		}
	}
}

func TestSaveSettingsReportsRestartOnlyKeys(t *testing.T) {
	rt := newTestRuntime(t, "")
	res, err := rt.SaveSettings(appdto.SettingsUpdate{
		MCPServers: &[]config.MCPServerConfig{{Name: "fs", Command: "npx", Args: []string{"-y", "x"}}},
		Hooks:      &[]config.HookConfig{{Name: "g", Event: "before_tool", Command: "echo hi"}},
	})
	if err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if len(res.RestartRequired) != 2 {
		t.Fatalf("restart required = %v, want mcp_servers + hooks", res.RestartRequired)
	}
	fileCfg, err := config.LoadFileConfig(res.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(fileCfg.MCP) != 1 || len(fileCfg.Hooks) != 1 {
		t.Fatalf("file config missing mcp/hooks: %+v", fileCfg)
	}
}

func TestSaveSettingsRejectsInvalidValues(t *testing.T) {
	rt := newTestRuntime(t, "")
	cases := []struct {
		name string
		up   appdto.SettingsUpdate
	}{
		{"bad provider", appdto.SettingsUpdate{Provider: strp("gemini")}},
		{"bad reasoning", appdto.SettingsUpdate{ReasoningEffort: strp("turbo")}},
		{"bad ratio", appdto.SettingsUpdate{CompactRatio: fltp(1.4)}},
		{"bad approval", appdto.SettingsUpdate{ApprovalMode: strp("yolo")}},
		{"bad profile", appdto.SettingsUpdate{PermissionProfile: strp("admin")}},
		{"bad model", appdto.SettingsUpdate{Model: strp("")}},
		{"bad hook event", appdto.SettingsUpdate{Hooks: &[]config.HookConfig{{Event: "nope", Command: "echo"}}}},
		{"mcp missing command", appdto.SettingsUpdate{MCPServers: &[]config.MCPServerConfig{{Name: "x"}}}},
		{"negative reserve", appdto.SettingsUpdate{ReserveTokens: intp(0)}},
	}
	for _, tc := range cases {
		if _, err := rt.SaveSettings(tc.up); err == nil {
			t.Fatalf("%s: SaveSettings should fail", tc.name)
		}
	}
	// A rejected save must not have touched the config file.
	if _, err := os.Stat(rt.configFilePath()); err == nil {
		raw, _ := os.ReadFile(rt.configFilePath())
		t.Fatalf("rejected save wrote the config file: %q", raw)
	}
}

func TestSaveSettingsPermissionPresetsRoundTrip(t *testing.T) {
	rt := newTestRuntime(t, "")
	presets := []config.PermissionPreset{
		{Name: " Review ", Profile: "readonly", ApprovalMode: "manual", Label: "Review", Description: "只读巡检"},
		{Name: "", Profile: ""}, // empty editor row is dropped
	}
	res, err := rt.SaveSettings(appdto.SettingsUpdate{
		PermissionPresets:           &presets,
		DefaultPermissionPreset:     strp("review"),
		PermissionSkipConfirmations: boolp(true),
	})
	if err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	for _, key := range []string{"permission_presets", "default_permission_preset", "permission_skip_confirmations"} {
		if !slices.Contains(res.Applied, key) {
			t.Fatalf("%s not reported as applied: %v", key, res.Applied)
		}
	}
	fileCfg, err := config.LoadFileConfig(res.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(fileCfg.PermissionPresets) != 1 || fileCfg.PermissionPresets[0].Name != "review" {
		t.Fatalf("file config presets = %+v", fileCfg.PermissionPresets)
	}
	if fileCfg.DefaultPermissionPreset != "review" || !fileCfg.PermissionSkipConfirmations {
		t.Fatalf("file config defaults not saved: %+v", fileCfg)
	}
	snap := rt.SettingsSnapshot()
	if snap.Settings.DefaultPermissionPreset != "review" || !snap.Settings.PermissionSkipConfirmations {
		t.Fatalf("snapshot lost preset defaults: %+v", snap.Settings)
	}
	// The effective table keeps the four built-ins and appends the custom preset.
	names := make([]string, 0, len(snap.Settings.PermissionPresets))
	for _, p := range snap.Settings.PermissionPresets {
		names = append(names, p.Name)
	}
	if !slices.Equal(names, []string{"readonly", "ask", "auto", "full", "review"}) {
		t.Fatalf("effective presets = %v", names)
	}
}

func TestSaveSettingsRejectsInvalidPresets(t *testing.T) {
	rt := newTestRuntime(t, "")
	cases := []struct {
		name string
		up   appdto.SettingsUpdate
	}{
		{"missing name", appdto.SettingsUpdate{PermissionPresets: &[]config.PermissionPreset{{Profile: "ask"}}}},
		{"bad profile", appdto.SettingsUpdate{PermissionPresets: &[]config.PermissionPreset{{Name: "x", Profile: "admin"}}}},
		{"bad approval mode", appdto.SettingsUpdate{PermissionPresets: &[]config.PermissionPreset{{Name: "x", Profile: "ask", ApprovalMode: "yolo"}}}},
		{"duplicate name", appdto.SettingsUpdate{PermissionPresets: &[]config.PermissionPreset{{Name: "x", Profile: "ask"}, {Name: "X", Profile: "auto"}}}},
		{"unknown default preset", appdto.SettingsUpdate{DefaultPermissionPreset: strp("nope")}},
	}
	for _, tc := range cases {
		if _, err := rt.SaveSettings(tc.up); err == nil {
			t.Fatalf("%s: SaveSettings should fail", tc.name)
		}
	}
}

func TestSaveSettingsWritesGlobalRules(t *testing.T) {
	t.Setenv("MAJORTOM_HOME", t.TempDir())
	rt := newTestRuntime(t, "")
	res, err := rt.SaveSettings(appdto.SettingsUpdate{RulesText: strp("# 全局规则\n\n回答用中文。\n")})
	if err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if len(res.Applied) == 0 || res.Applied[0] != "rules_text" {
		t.Fatalf("rules_text not reported as applied: %v", res.Applied)
	}
	path := GlobalRulesPath()
	raw, err := os.ReadFile(path) //nolint:gosec // G304: path is inside the test's own MAJORTOM_HOME
	if err != nil {
		t.Fatalf("global rules file not written: %v", err)
	}
	if !strings.Contains(string(raw), "回答用中文") {
		t.Fatalf("rules content = %q", raw)
	}
}

func TestSaveRoleAndDeleteRole(t *testing.T) {
	t.Setenv("MAJORTOM_HOME", t.TempDir())
	rt := newTestRuntime(t, "")
	path, err := rt.SaveRole(appdto.RoleDraft{
		Name: "auditor", Description: "审计", Model: "m2", Skills: []string{"a, b"},
		AllowTools: []string{"Read", "Grep"}, DenyTools: []string{"Bash"}, Prompt: "你是审计员。",
	})
	if err != nil {
		t.Fatalf("SaveRole: %v", err)
	}
	if !strings.HasSuffix(path, filepath.Join("roles", "auditor.md")) {
		t.Fatalf("role path = %q", path)
	}
	raw, err := os.ReadFile(path) //nolint:gosec // G304: path is the role file SaveRole just wrote
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "name: auditor") || !strings.Contains(string(raw), "你是审计员。") {
		t.Fatalf("role file content:\n%s", raw)
	}
	snap := rt.SettingsSnapshot()
	var found *appdto.RoleEntry
	for i := range snap.Roles {
		if snap.Roles[i].Name == "auditor" {
			found = &snap.Roles[i]
		}
	}
	if found == nil || !found.Editable || len(found.Skills) != 2 || found.DenyTools[0] != "Bash" {
		t.Fatalf("saved role not discovered/editable: %+v", found)
	}
	if err := rt.DeleteRole("auditor"); err != nil {
		t.Fatalf("DeleteRole: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("role file still exists after delete: %v", err)
	}
	// Empty prompt is rejected.
	if _, err := rt.SaveRole(appdto.RoleDraft{Name: "empty", Prompt: "   "}); err == nil {
		t.Fatal("empty prompt should fail")
	}
	// A role written outside the editable roles dir cannot be deleted from the UI.
	outside := t.TempDir()
	proj := filepath.Join(outside, "proj")
	if err := os.MkdirAll(filepath.Join(proj, ".majortom", "roles"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, ".majortom", "roles", "pinned.md"), []byte("---\nname: pinned\n---\n\n项目角色\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rt.ConfigPath = filepath.Join(outside, "cfg", "config.toml")
	if _, err := rt.SetWorkspace(proj); err != nil {
		t.Fatal(err)
	}
	rt.RefreshRoles()
	if err := rt.DeleteRole("pinned"); err == nil {
		t.Fatal("deleting a project role outside the editable dir should fail")
	}
}

func TestTestConnectionProbesModelsEndpoint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{{"id": "a"}, {"id": "b"}}})
	}))
	defer srv.Close()
	rt := newTestRuntime(t, srv.URL)
	res := rt.TestConnection(appdto.ConnectionTestRequest{Provider: "openai", BaseURL: srv.URL + "/v1", APIKey: "k"})
	if !res.OK || res.Models != 2 {
		t.Fatalf("TestConnection = %+v", res)
	}
	bad := rt.TestConnection(appdto.ConnectionTestRequest{Provider: "openai", BaseURL: "http://127.0.0.1:1/v1"})
	if bad.OK {
		t.Fatalf("TestConnection against a dead endpoint should fail: %+v", bad)
	}
}
