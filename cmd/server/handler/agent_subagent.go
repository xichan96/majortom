package handler

import "github.com/xichan96/majortom/internal/app/agent"

// sendAgents pushes a snapshot of the session's subagent tasks to the WS client.
func sendAgents(rt *agent.Runtime, c *wsClient) {
	var tasks []agent.SubagentInfo
	if rt.Toolbox != nil && rt.Toolbox.Subagents != nil {
		tasks = rt.Toolbox.Subagents.Snapshot()
	}
	if tasks == nil {
		tasks = []agent.SubagentInfo{}
	}
	c.send(map[string]any{"type": "agents", "tasks": tasks})
}
