package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/xichan96/cortex/agent/types"
	sessionfactory "github.com/xichan96/cortex/session/factory"

	"github.com/xichan96/majortom/internal/appdto"
)

func matchToolPattern(patterns []string, name string) bool {
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if p == "*" || p == name {
			return true
		}
		if strings.HasSuffix(p, "*") && strings.HasPrefix(name, strings.TrimSuffix(p, "*")) {
			return true
		}
	}
	return false
}

func (rt *Runtime) knownToolNames() []string {
	known := make([]string, 0, len(builtinToolNames)+len(hostToolNames)+8)
	known = append(known, builtinToolNames...)
	known = append(known, hostToolNames...)
	if rt != nil && rt.mcp != nil {
		known = append(known, rt.mcp.ToolNames()...)
	}
	if rt != nil {
		known = append(known, rt.extensionToolNames()...)
	}
	return known
}

// currentToolPolicy computes the cortex session-level tool policy from the active role pack and Plan mode.
func (rt *Runtime) currentToolPolicy() *sessionfactory.SessionToolPolicy {
	var allowTools, denyTools []string
	if r, ok := rt.ActiveRoleInfo(); ok {
		allowTools = r.AllowTools
		denyTools = append(denyTools, r.DenyTools...)
	}
	if rt.Automated() {
		// Unattended runs (scheduled/background tasks) have no human to answer
		// questions and must not spawn nested background/scheduled tasks.
		denyTools = append(denyTools, "question", backgroundTaskToolName, "schedule_task", subagentDelegateToolName)
	}
	known := rt.knownToolNames()
	allowed := make([]string, 0, len(known))
	for _, name := range known {
		if len(allowTools) > 0 && !matchToolPattern(allowTools, name) {
			continue
		}
		if matchToolPattern(denyTools, name) {
			continue
		}
		allowed = append(allowed, name)
	}
	denied := []string{}
	for _, name := range known {
		if matchToolPattern(denyTools, name) {
			denied = append(denied, name)
		}
	}
	if rt.PlanMode() {
		denied = append(denied, "Write", "Edit")
	}
	if rt != nil && rt.extMgr != nil {
		extTools := rt.extensionToolNames()
		if rt.PlanMode() || rt.EffectivePermissionProfile() == "readonly" {
			denied = append(denied, extTools...)
		}
	}
	// Write/Edit and extension tools always go through the approval pipeline
	// (decided by the ApprovalBridge from the permission profile/mode).
	approvalRequired := []string{"Write", "Edit"}
	if rt != nil {
		approvalRequired = append(approvalRequired, rt.extensionToolNames()...)
	}
	return &sessionfactory.SessionToolPolicy{
		Allowed:          allowed,
		ApprovalRequired: approvalRequired,
		Denied:           dedupStrings(denied),
	}
}

func dedupStrings(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// sessionTools returns the host tools injected into the cortex session.
func (rt *Runtime) sessionTools(sessionID string) []types.Tool {
	out := make([]types.Tool, 0, 6)
	if rt.memorySvc != nil {
		out = append(out, rt.memorySvc.Tool())
	}
	if rt.Goal != nil {
		out = append(out, &planTool{rt: rt})
	}
	out = append(out, newGetTimeTool())
	if !rt.Automated() {
		if rt.Scheduler() != nil {
			out = append(out, &scheduleTaskTool{rt: rt})
		}
		if rt.Config.BackgroundTaskEnabled && rt.taskMgr != nil {
			out = append(out, &backgroundTaskTool{rt: rt})
		}
	}
	if rt.mcp != nil {
		out = append(out, rt.mcp.Tools()...)
	}
	if rt.hub != nil {
		if t := rt.hub.tool(sessionID); t != nil {
			out = append(out, t)
		}
	}
	return out
}

// planTool implements the update_plan tool.
type planTool struct{ rt *Runtime }

func (t *planTool) Name() string { return "update_plan" }
func (t *planTool) Description() string {
	return "Create or update the current task goal and structured plan (required in Plan mode; also used to keep progress updated while executing). Calling it shows a plan card and persists it to the session file."
}
func (t *planTool) Schema() map[string]interface{} {
	p := func(desc string) map[string]interface{} {
		return map[string]interface{}{"type": "string", "description": desc}
	}
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"goal":   p("task goal (required when creating for the first time)"),
			"status": map[string]interface{}{"type": "string", "enum": []string{"planning", "awaiting_approval", "executing", "blocked", "completed", "cancelled", "paused"}, "description": "plan/goal status; submitting a plan in Plan mode may set awaiting_approval"},
			"steps": map[string]interface{}{
				"type": "array",
				"items": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"id":     p("step ID (optional)"),
						"title":  p("step title"),
						"status": map[string]interface{}{"type": "string", "enum": []string{"pending", "in_progress", "completed", "blocked", "cancelled"}},
						"detail": p("step detail (optional)"),
					},
					"required": []string{"title"},
				},
				"description": "plan steps (in order)",
			},
			"constraints":  map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "constraints"},
			"risks":        map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "risks"},
			"verification": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "verification steps"},
			"budget_steps": map[string]interface{}{"type": "integer", "description": "max model step budget (optional)"},
		},
	}
}
func (t *planTool) Metadata() types.ToolMetadata {
	return types.ToolMetadata{ToolType: "builtin", SourceNodeName: "update_plan"}
}
func (t *planTool) Execute(_ context.Context, input map[string]interface{}) (interface{}, error) {
	if t.rt == nil || t.rt.Goal == nil {
		return nil, fmt.Errorf("goal management is disabled")
	}
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	var args appdto.UpdatePlanArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, fmt.Errorf("arguments are not valid JSON: %w", err)
	}
	state, err := t.rt.Goal.UpdatePlan(args)
	if err != nil {
		return nil, err
	}
	out, _ := json.Marshal(state)
	return string(out), nil
}

// getTimeTool wraps tools.NewGetTimeTool (keeps core from depending directly on the concrete time implementation).
type timeTool struct{ inner types.Tool }

func newGetTimeTool() types.Tool {
	return &timeTool{inner: newHostTimeTool()}
}

func (t *timeTool) Name() string                   { return t.inner.Name() }
func (t *timeTool) Description() string            { return t.inner.Description() }
func (t *timeTool) Schema() map[string]interface{} { return t.inner.Schema() }
func (t *timeTool) Metadata() types.ToolMetadata   { return t.inner.Metadata() }
func (t *timeTool) Execute(ctx context.Context, input map[string]interface{}) (interface{}, error) {
	return t.inner.Execute(ctx, input)
}
