package config

import (
	"os"
	"path/filepath"
	"testing"
)

func writeProjectMCP(t *testing.T, root, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, ProjectConfigDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ProjectConfigDir, ProjectMCPFile), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadProjectMCPServersMissingOrMalformed(t *testing.T) {
	root := t.TempDir()
	if got := LoadProjectMCPServers(root); got != nil {
		t.Fatalf("missing file should yield nil, got %+v", got)
	}
	writeProjectMCP(t, root, `{"mcpServers": {`)
	if got := LoadProjectMCPServers(root); got != nil {
		t.Fatalf("malformed file should yield nil, got %+v", got)
	}
}

func TestLoadProjectMCPServersFiltersAndSorts(t *testing.T) {
	root := t.TempDir()
	writeProjectMCP(t, root, `{
	  "mcpServers": {
	    "zeta": {"command": "z", "args": ["serve", "--mcp"]},
	    "alpha": {"type": "stdio", "command": "a", "alwaysLoad": true},
	    "remote": {"type": "http", "url": "http://127.0.0.1:9000"},
	    "empty": {"type": "stdio"},
	    "": {"command": "ignored"}
	  }
	}`)
	got := LoadProjectMCPServers(root)
	if len(got) != 2 {
		t.Fatalf("want 2 stdio servers, got %+v", got)
	}
	if got[0].Name != "alpha" || got[0].Command != "a" || len(got[0].Args) != 0 {
		t.Fatalf("unexpected first server: %+v", got[0])
	}
	if got[1].Name != "zeta" || got[1].Command != "z" || len(got[1].Args) != 2 || got[1].Args[1] != "--mcp" {
		t.Fatalf("unexpected second server: %+v", got[1])
	}
}

func TestMergeMCPServersGlobalWins(t *testing.T) {
	base := []MCPServerConfig{{Name: "codegraph", Command: "global-codegraph"}}
	extra := []MCPServerConfig{{Name: "codegraph", Command: "project-codegraph"}, {Name: "local", Command: "p"}}
	got := MergeMCPServers(base, extra)
	if len(got) != 2 {
		t.Fatalf("want 2 merged servers, got %+v", got)
	}
	if got[0].Name != "codegraph" || got[0].Command != "global-codegraph" {
		t.Fatalf("config.toml entry must win over project entry: %+v", got[0])
	}
	if got[1].Name != "local" {
		t.Fatalf("unexpected second server: %+v", got[1])
	}
	if got := MergeMCPServers(base, nil); len(got) != 1 || got[0].Command != "global-codegraph" {
		t.Fatalf("empty extra must return base unchanged: %+v", got)
	}
}
