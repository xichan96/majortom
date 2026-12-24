package core

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/xichan96/majortom/internal/config"
)

func TestMCPServerConfigsGateProjectFileByTrust(t *testing.T) {
	t.Setenv("MAJORTOM_TRUST_PROJECT", "")
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, config.ProjectConfigDir), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"mcpServers": {"proj": {"type": "stdio", "command": "proj-cmd"}, "global": {"command": "project-shadow"}}}`
	if err := os.WriteFile(filepath.Join(root, config.ProjectConfigDir, config.ProjectMCPFile), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	rt := &Runtime{
		Config:     config.Config{MCP: []config.MCPServerConfig{{Name: "global", Command: "cfg-cmd"}}},
		ConfigPath: filepath.Join(root, "config.toml"),
		Workspace:  root,
	}

	got := rt.mcpServerConfigs()
	if len(got) != 1 || got[0].Name != "global" || got[0].Command != "cfg-cmd" {
		t.Fatalf("untrusted project must not add project MCP servers: %+v", got)
	}

	rt.Config.TrustProject = true
	got = rt.mcpServerConfigs()
	if len(got) != 2 {
		t.Fatalf("trusted project should merge project servers, got %+v", got)
	}
	if got[0].Name != "global" || got[0].Command != "cfg-cmd" {
		t.Fatalf("config.toml server must win over the project shadow: %+v", got[0])
	}
	if got[1].Name != "proj" || got[1].Command != "proj-cmd" {
		t.Fatalf("project server missing: %+v", got[1])
	}
}
