package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveConfigRoundTripKeepsEditedKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	cfg := Config{
		Provider: "anthropic", BaseURL: "https://api.anthropic.com", APIKey: "sk-secret", Model: "claude-sonnet-4",
		MaxSteps: 7, ApprovalMode: "auto", MemoryWindow: 40, CompressThreshold: 9000,
		AutoCompact: false, CompactRatio: 0.6, ReserveTokens: 4096,
		ContextWindow: 200000, MaxTokens: 8192, ReasoningEffort: "high",
		PermissionProfile:    "ask",
		RolePermissions:      map[string]string{"ops": "readonly"},
		WorkspacePermissions: map[string]string{"/srv/prod": "full"},
		ModelAliases:         map[string]string{"fast": "openai/gpt-4o-mini"},
		Models: []ModelConfig{{
			Provider: "openai", Model: "gpt-4o-mini", ContextWindow: 128000, MaxOutput: 16384,
			Reasoning: true, InputPrice: 0.15, OutputPrice: 0.6,
		}},
		MCP:   []MCPServerConfig{{Name: "fs", Command: "npx", Args: []string{"-y", "server-fs"}}},
		Hooks: []HookConfig{{Name: "guard", Event: "before_tool", Command: "echo hi", TimeoutSeconds: 5, FailClosed: true}},
	}
	if err := SaveConfig(path, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	raw, err := os.ReadFile(path) //nolint:gosec // G304: path is the temp config file the test just wrote
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "base_url = \"https://api.anthropic.com\"") {
		t.Fatalf("saved file missing base_url:\n%s", raw)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("config permission = %v, want 0600", st.Mode().Perm())
	}
	got, err := LoadFileConfig(path)
	if err != nil {
		t.Fatalf("LoadFileConfig: %v", err)
	}
	if got.Provider != cfg.Provider || got.MaxSteps != 7 || got.AutoCompact || got.CompactRatio != 0.6 {
		t.Fatalf("roundtrip lost scalar keys: %+v", got)
	}
	if got.RolePermissions["ops"] != "readonly" || got.WorkspacePermissions["/srv/prod"] != "full" {
		t.Fatalf("roundtrip lost permission maps: %+v", got.RolePermissions)
	}
	if got.ModelAliases["fast"] != "openai/gpt-4o-mini" {
		t.Fatalf("roundtrip lost model_aliases: %+v", got.ModelAliases)
	}
	if len(got.Models) != 1 || got.Models[0].Model != "gpt-4o-mini" || !got.Models[0].Reasoning || got.Models[0].InputPrice != 0.15 {
		t.Fatalf("roundtrip lost models: %+v", got.Models)
	}
	if len(got.MCP) != 1 || got.MCP[0].Name != "fs" || len(got.MCP[0].Args) != 2 {
		t.Fatalf("roundtrip lost mcp_servers: %+v", got.MCP)
	}
	if len(got.Hooks) != 1 || got.Hooks[0].Command != "echo hi" || !got.Hooks[0].FailClosed {
		t.Fatalf("roundtrip lost hooks: %+v", got.Hooks)
	}
}

// auto_compact=false is a meaningful value: it must survive the round trip (no omitempty on it).
func TestSaveConfigKeepsAutoCompactFalse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := SaveConfig(path, Config{Provider: "openai", Model: "m", AutoCompact: false, CompactRatio: 0.75}); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AutoCompact {
		t.Fatal("auto_compact=false was lost on reload (default true leaked in)")
	}
}

// LoadFileConfig reads only the file: environment overrides must not be baked into a later save.
func TestLoadFileConfigIgnoresEnv(t *testing.T) {
	t.Setenv("MAJORTOM_API_KEY", "sk-from-env")
	t.Setenv("MAJORTOM_MODEL", "env-model")
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("provider = \"openai\"\nmodel = \"file-model\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fileCfg, err := LoadFileConfig(path)
	if err != nil {
		t.Fatalf("LoadFileConfig: %v", err)
	}
	if fileCfg.APIKey != "" || fileCfg.Model != "file-model" {
		t.Fatalf("LoadFileConfig leaked env into file config: api_key=%q model=%q", fileCfg.APIKey, fileCfg.Model)
	}
	eff, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if eff.APIKey != "sk-from-env" || eff.Model != "env-model" {
		t.Fatalf("LoadConfig did not apply env overrides: %q %q", eff.APIKey, eff.Model)
	}
}

// data_dir equal to the default is omitted so the file stays portable.
func TestSaveConfigOmitsDefaultDataDir(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := SaveConfig(path, Config{Provider: "openai", Model: "m", DataDir: DefaultDataDir()}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path) //nolint:gosec // G304: path is the temp config file the test just wrote
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "data_dir") {
		t.Fatalf("default data_dir should be omitted:\n%s", raw)
	}
}
