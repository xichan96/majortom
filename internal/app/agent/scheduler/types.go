// Package scheduler implements majortom's scheduled tasks (docs/adr/0004-scheduled-tasks.md):
// cron-driven script execution and unattended agent runs.
package scheduler

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
)

// Task type identifiers.
const (
	TypeScript   = "script"
	TypeAgentRun = "agent.task"
)

// Run statuses.
const (
	StatusRunning = "running"
	StatusOK      = "ok"
	StatusFailed  = "failed"
	StatusTimeout = "timeout"
	StatusSkipped = "skipped"
)

// Run triggers.
const (
	TriggerCron   = "cron"
	TriggerManual = "manual"
)

// Limits shared by validation and the runners.
const (
	DefaultTimeoutSecs = 300
	MaxTimeoutSecs     = 3600
	MaxScriptBytes     = 64 << 10
	MaxInstructionSize = 16 << 10
	MaxEnvEntries      = 20
	MaxEnvBytes        = 8 << 10
	MaxOutputBytes     = 4 << 10
	MaxRunsPerTask     = 200
)

// Task is one scheduled task definition.
type Task struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Type        string     `json:"type"`
	Schedule    string     `json:"schedule"`
	Enabled     bool       `json:"enabled"`
	TimeoutSecs int        `json:"timeout_seconds"`
	Config      TaskConfig `json:"config"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// TaskConfig holds the type-specific settings of a task.
type TaskConfig struct {
	// script
	Script string            `json:"script,omitempty"`
	Shell  string            `json:"shell,omitempty"`
	Env    map[string]string `json:"env,omitempty"`
	// agent.task
	Instruction       string `json:"instruction,omitempty"`
	Model             string `json:"model,omitempty"`
	MaxSteps          int    `json:"max_steps,omitempty"`
	PermissionProfile string `json:"permission_profile,omitempty"`
	SessionID         string `json:"session_id,omitempty"`
}

// Run is one execution record of a task.
type Run struct {
	ID         string    `json:"id"`
	TaskID     string    `json:"task_id"`
	Status     string    `json:"status"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	DurationMS int64     `json:"duration_ms"`
	ExitCode   int       `json:"exit_code,omitempty"`
	Output     string    `json:"output,omitempty"`
	Error      string    `json:"error,omitempty"`
	Trigger    string    `json:"trigger"`
}

// Validate normalizes the task in place and rejects invalid definitions.
func (t *Task) Validate(registered func(string) bool) error {
	if t == nil {
		return errors.New("task must not be nil")
	}
	t.Name = strings.TrimSpace(t.Name)
	t.Type = strings.TrimSpace(t.Type)
	t.Schedule = strings.TrimSpace(t.Schedule)
	if t.Type == "" {
		return errors.New("type must not be empty")
	}
	if registered != nil && !registered(t.Type) {
		return fmt.Errorf("unknown task type %q", t.Type)
	}
	if t.Schedule == "" {
		return errors.New("schedule must not be empty")
	}
	if _, err := cron.ParseStandard(t.Schedule); err != nil {
		return fmt.Errorf("invalid schedule %q: %w", t.Schedule, err)
	}
	if t.TimeoutSecs <= 0 {
		t.TimeoutSecs = DefaultTimeoutSecs
	}
	if t.TimeoutSecs > MaxTimeoutSecs {
		return fmt.Errorf("timeout_seconds must be <= %d", MaxTimeoutSecs)
	}
	if t.Config.MaxSteps < 0 {
		t.Config.MaxSteps = 0
	}
	t.Config.PermissionProfile = strings.ToLower(strings.TrimSpace(t.Config.PermissionProfile))
	if t.Config.PermissionProfile == "" {
		t.Config.PermissionProfile = "auto"
	}
	switch t.Config.PermissionProfile {
	case "ro", "readonly":
		t.Config.PermissionProfile = "ro"
	case "ask", "auto":
	case "yolo", "full":
		t.Config.PermissionProfile = "yolo"
	default:
		return fmt.Errorf("unknown permission profile %q (expected ro / ask / auto / yolo)", t.Config.PermissionProfile)
	}
	switch t.Type {
	case TypeScript:
		return t.validateScript()
	case TypeAgentRun:
		return t.validateAgent()
	}
	return nil
}

func (t *Task) validateScript() error {
	if strings.TrimSpace(t.Config.Script) == "" {
		return errors.New("config.script must not be empty")
	}
	if len(t.Config.Script) > MaxScriptBytes {
		return fmt.Errorf("config.script must be <= %d bytes", MaxScriptBytes)
	}
	shell := strings.ToLower(strings.TrimSpace(t.Config.Shell))
	if shell == "" {
		shell = "bash"
	}
	if shell != "sh" && shell != "bash" {
		return fmt.Errorf("config.shell must be sh or bash, got %q", t.Config.Shell)
	}
	t.Config.Shell = shell
	if len(t.Config.Env) > MaxEnvEntries {
		return fmt.Errorf("config.env must have <= %d entries", MaxEnvEntries)
	}
	if len(t.Config.Env) > 0 {
		b, err := json.Marshal(t.Config.Env)
		if err != nil {
			return fmt.Errorf("config.env: %w", err)
		}
		if len(b) > MaxEnvBytes {
			return fmt.Errorf("config.env must be <= %d bytes", MaxEnvBytes)
		}
	}
	return nil
}

func (t *Task) validateAgent() error {
	if strings.TrimSpace(t.Config.Instruction) == "" {
		return errors.New("config.instruction must not be empty")
	}
	if len(t.Config.Instruction) > MaxInstructionSize {
		return fmt.Errorf("config.instruction must be <= %d bytes", MaxInstructionSize)
	}
	return nil
}
