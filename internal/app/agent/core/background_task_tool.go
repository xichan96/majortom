package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/xichan96/cortex/agent/types"
)

// backgroundTaskTool is the model-facing background_task tool.
type backgroundTaskTool struct{ rt *Runtime }

func (t *backgroundTaskTool) Name() string { return backgroundTaskToolName }
func (t *backgroundTaskTool) Description() string {
	return "Run a full agent task asynchronously in an isolated session. Actions: start, status, list, cancel, wait. " +
		"start returns task_id immediately; the task runs with automated=true (no conversational loop guards) and the effective permission profile can only be narrowed, never escalated. " +
		"Background tasks share the same workspace/git worktree as this session. Completion is delivered as an untrusted notification."
}
func (t *backgroundTaskTool) Schema() map[string]interface{} {
	str := func(desc string) map[string]interface{} {
		return map[string]interface{}{"type": "string", "description": desc}
	}
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"action":             map[string]interface{}{"type": "string", "enum": []string{"start", "status", "list", "cancel", "wait"}, "description": "Action to perform (default start)"},
			"instruction":        str("Task instruction for the background agent (required for start)"),
			"model":              str("Optional model override (defaults to the caller model)"),
			"permission_profile": str("Optional permission profile; may only narrow the caller's effective profile (readonly / ask / auto / full)"),
			"timeout_seconds":    map[string]interface{}{"type": "integer", "description": "Optional task timeout in seconds"},
			"max_steps":          map[string]interface{}{"type": "integer", "description": "Optional maximum model steps (capped by config)"},
			"task_id":            str("Task id for status/cancel/wait"),
			"status":             str("Optional status filter for list"),
			"wait_timeout_ms":    map[string]interface{}{"type": "integer", "description": "Optional wait timeout in milliseconds"},
		},
		"required": []string{"action"},
	}
}
func (t *backgroundTaskTool) Metadata() types.ToolMetadata {
	return types.ToolMetadata{ToolType: "builtin", SourceNodeName: backgroundTaskToolName}
}

func (t *backgroundTaskTool) Execute(ctx context.Context, input map[string]interface{}) (interface{}, error) {
	if t.rt == nil || t.rt.taskMgr == nil {
		return nil, errors.New("background task manager not available")
	}
	action := strings.ToLower(strings.TrimSpace(strValue(input["action"])))
	if action == "" {
		action = "start"
	}
	origin := t.rt.ActiveSessionID()
	mgr := t.rt.taskMgr
	switch action {
	case "start":
		req := startBackgroundTaskRequest{
			Instruction:       strValue(input["instruction"]),
			Model:             strValue(input["model"]),
			PermissionProfile: strValue(input["permission_profile"]),
			TimeoutSeconds:    intValue(input["timeout_seconds"]),
			MaxSteps:          intValue(input["max_steps"]),
		}
		rec, err := mgr.Start(t.rt, req)
		if err != nil {
			return nil, err
		}
		return map[string]interface{}{
			"task_id": rec.ID, "session_id": rec.TaskSessionID, "status": rec.Status,
			"permission_profile": rec.PermissionProfile,
			"note":               "session_id is an internal task session id for debugging; it is not an input to reuse",
		}, nil
	case "status":
		rec, err := mgr.Status(origin, strValue(input["task_id"]))
		if err != nil {
			return nil, err
		}
		return rec, nil
	case "list":
		return map[string]interface{}{"tasks": mgr.List(origin, strValue(input["status"]))}, nil
	case "cancel":
		rec, err := mgr.Cancel(origin, strValue(input["task_id"]))
		if err != nil {
			return nil, err
		}
		return rec, nil
	case "wait":
		rec, timedOut, err := mgr.Wait(ctx, origin, strValue(input["task_id"]), intValue(input["wait_timeout_ms"]))
		if err != nil {
			return nil, err
		}
		return map[string]interface{}{"timed_out": timedOut, "task": rec}, nil
	default:
		return nil, fmt.Errorf("unknown action %q (expected start/status/list/cancel/wait)", action)
	}
}

func strValue(v interface{}) string {
	s, _ := v.(string)
	return s
}

func intValue(v interface{}) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	default:
		return 0
	}
}
