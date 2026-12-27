package core

import (
	"github.com/xichan96/majortom/internal/app/agent/adapters/instructions"
	"github.com/xichan96/majortom/internal/config"
)

// mcpServerConfigs returns the MCP servers this runtime starts: the global
// ones from config.toml plus the project-level ones declared in
// <project root>/.mjt/.mcp.json. The project file spawns a repository-controlled
// command, so it is only honoured when the project is trusted (/trust on,
// trust_project = true, or MAJORTOM_TRUST_PROJECT=1); a config.toml server with
// the same name wins. Trust changes take effect on the next launch, because the
// managers are connected once in NewRuntime.
func (rt *Runtime) mcpServerConfigs() []config.MCPServerConfig {
	servers := rt.Config.MCP
	ws := rt.workspaceDir()
	if !instructions.ProjectTrusted(rt.ConfigPath, rt.Config, ws) {
		return servers
	}
	return config.MergeMCPServers(servers, config.LoadProjectMCPServers(instructions.ProjectRoot(ws)))
}
