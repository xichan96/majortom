package config

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ProjectConfigDir is the project-level config directory: it holds the /init
// rules file (AGENTS.md) and the project MCP declaration (.mcp.json).
const ProjectConfigDir = ".mjt"

// ProjectMCPFile is the project-level MCP declaration inside ProjectConfigDir.
const ProjectMCPFile = ".mcp.json"

// projectMCPFile mirrors the subset of the Claude Code .mcp.json schema that
// majortom understands, so one file can be shared with other tooling.
type projectMCPFile struct {
	MCPServers map[string]struct {
		Type    string   `json:"type"`
		Command string   `json:"command"`
		Args    []string `json:"args"`
		URL     string   `json:"url"`
	} `json:"mcpServers"`
}

// LoadProjectMCPServers reads <root>/.mjt/.mcp.json and returns the declared
// stdio MCP servers sorted by name. Entries without a command, or declaring a
// non-stdio transport (a url, or a type other than "stdio"), are skipped
// because majortom only speaks stdio; a missing or malformed file yields nil.
// The file spawns a repository-controlled command, so callers must only use
// the result when the project is trusted.
func LoadProjectMCPServers(root string) []MCPServerConfig {
	raw, err := readProjectMCPFile(root)
	if err != nil {
		return nil
	}
	var file projectMCPFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil
	}
	names := make([]string, 0, len(file.MCPServers))
	for name := range file.MCPServers {
		names = append(names, name)
	}
	sort.Strings(names)
	var out []MCPServerConfig
	for _, name := range names {
		srv := file.MCPServers[name]
		if strings.TrimSpace(name) == "" || strings.TrimSpace(srv.Command) == "" {
			continue
		}
		if t := strings.ToLower(strings.TrimSpace(srv.Type)); t != "" && t != "stdio" {
			continue
		}
		if strings.TrimSpace(srv.URL) != "" {
			continue
		}
		out = append(out, MCPServerConfig{Name: name, Command: srv.Command, Args: append([]string(nil), srv.Args...)})
	}
	return out
}

// readProjectMCPFile reads <root>/.mjt/.mcp.json through an os.Root, so a symlink inside the
// project cannot make the read escape the project directory.
func readProjectMCPFile(root string) ([]byte, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	f, err := dir.Open(filepath.Join(ProjectConfigDir, ProjectMCPFile))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(f)
}

// MergeMCPServers appends extra servers whose name is not already taken by
// base, so an explicit config.toml entry always wins over a project-level one.
func MergeMCPServers(base, extra []MCPServerConfig) []MCPServerConfig {
	if len(extra) == 0 {
		return base
	}
	seen := make(map[string]bool, len(base)+len(extra))
	out := make([]MCPServerConfig, 0, len(base)+len(extra))
	for _, s := range base {
		seen[s.Name] = true
		out = append(out, s)
	}
	for _, s := range extra {
		if seen[s.Name] {
			continue
		}
		seen[s.Name] = true
		out = append(out, s)
	}
	return out
}
