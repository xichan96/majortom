package handler

import "github.com/xichan96/majortom/internal/app/agent"

// sendAgents pushes a snapshot of the current session's subagent tasks to the WS client.
func (h *Handler) sendAgents(c *wsClient) {
	var tasks []agent.SubagentInfo
	if h.rt.Toolbox != nil && h.rt.Toolbox.Subagents != nil {
		tasks = h.rt.Toolbox.Subagents.Snapshot()
	}
	if tasks == nil {
		tasks = []agent.SubagentInfo{}
	}
	c.send(map[string]any{"type": "agents", "tasks": tasks})
}
