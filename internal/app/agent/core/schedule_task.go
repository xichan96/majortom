package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/xichan96/cortex/agent/types"
)

// scheduleTaskTool implements the schedule_task tool: the agent can create a cron-driven
// task (script or unattended agent run) without the user opening the web console.
//
// The engine lives in internal/app/agent/scheduler, which imports this package, so the
// runtime holds it behind ScheduleManager and forwards the raw task definition. The
// scheduler validates every field (cron expression, script size, permission profile, ...)
// so this tool only checks that the engine is wired.
type scheduleTaskTool struct{ rt *Runtime }

func (t *scheduleTaskTool) Name() string { return "schedule_task" }

func (t *scheduleTaskTool) Description() string {
	return "Create a scheduled task that runs on a cron schedule. type=script runs a shell script; " +
		"type=agent.task runs an unattended agent turn with the given instruction. " +
		"Scheduled runs do not prompt for approval. Use action=list to inspect existing tasks."
}

func (t *scheduleTaskTool) Schema() map[string]interface{} {
	str := func(desc string) map[string]interface{} {
		return map[string]interface{}{"type": "string", "description": desc}
	}
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"action": map[string]interface{}{
				"type":        "string",
				"enum":        []string{"create", "list"},
				"description": "create (default) adds a task; list returns the existing tasks",
			},
			"name": str("task name"),
			"type": map[string]interface{}{
				"type":        "string",
				"enum":        []string{"script", "agent.task"},
				"description": "script runs config.script; agent.task runs config.instruction as an agent turn",
			},
			"schedule":  str("cron expression, 5 fields: minute hour day month weekday (e.g. \"0 3 * * *\")"),
			"enabled":   map[string]interface{}{"type": "boolean", "description": "whether the task is active (default true)"},
			"timeout_seconds": map[string]interface{}{
				"type":        "integer",
				"description": "per-run timeout in seconds (default 300, max 3600)",
			},
			"config": map[string]interface{}{
				"type":        "object",
				"description": "type-specific settings: script/shell/env for script tasks; instruction/model/max_steps/permission_profile/session_id for agent.task",
				"properties": map[string]interface{}{
					"script":             str("shell script body (type=script)"),
					"shell":              str("sh or bash (type=script, default bash)"),
					"env":                map[string]interface{}{"type": "object", "description": "extra environment variables (max 20 entries)"},
					"instruction":        str("agent instruction (type=agent.task)"),
					"model":              str("model override (type=agent.task)"),
					"max_steps":          map[string]interface{}{"type": "integer", "description": "max model steps (type=agent.task, 0 inherits the global setting)"},
					"permission_profile": str("readonly / ask / auto / full (type=agent.task, default auto)"),
					"session_id":         str("reuse an existing session (type=agent.task, empty = one-off session)"),
				},
			},
		},
	}
}

func (t *scheduleTaskTool) Metadata() types.ToolMetadata {
	return types.ToolMetadata{ToolType: "builtin", SourceNodeName: "schedule_task"}
}

func (t *scheduleTaskTool) Execute(_ context.Context, input map[string]interface{}) (interface{}, error) {
	if t.rt == nil || t.rt.Scheduler() == nil {
		return nil, fmt.Errorf("scheduler is not available")
	}
	action := strings.ToLower(strings.TrimSpace(stringValue(input["action"])))
	if action == "" {
		action = "create"
	}
	switch action {
	case "list":
		tasks := t.rt.Scheduler().ListTasks()
		out, err := json.Marshal(map[string]interface{}{"tasks": tasks})
		if err != nil {
			return nil, err
		}
		return string(out), nil
	case "create":
		raw, err := json.Marshal(input)
		if err != nil {
			return nil, err
		}
		var args struct {
			Name          string                 `json:"name"`
			Type          string                 `json:"type"`
			Schedule      string                 `json:"schedule"`
			Enabled       *bool                  `json:"enabled"`
			TimeoutSecs   int                    `json:"timeout_seconds"`
			Config        map[string]interface{} `json:"config"`
			PermissionPro string                 `json:"permission_profile"`
		}
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, fmt.Errorf("arguments are not valid JSON: %w", err)
		}
		enabled := true
		if args.Enabled != nil {
			enabled = *args.Enabled
		}
		cfg := args.Config
		if cfg == nil {
			cfg = map[string]interface{}{}
		}
		// Accept the permission profile both inside config and at the top level.
		if p := strings.TrimSpace(args.PermissionPro); p != "" {
			if _, ok := cfg["permission_profile"]; !ok {
				cfg["permission_profile"] = p
			}
		}
		task := map[string]interface{}{
			"name":            args.Name,
			"type":            args.Type,
			"schedule":        args.Schedule,
			"enabled":         enabled,
			"timeout_seconds": args.TimeoutSecs,
			"config":          cfg,
		}
		created, err := t.rt.Scheduler().CreateTask(task)
		if err != nil {
			return nil, err
		}
		out, err := json.Marshal(created)
		if err != nil {
			return nil, err
		}
		return string(out), nil
	default:
		return nil, fmt.Errorf("unknown action %q (expected create or list)", action)
	}
}

// stringValue returns the trimmed string value of a tool argument, or "" when absent.
func stringValue(v interface{}) string {
	s, _ := v.(string)
	return s
}
