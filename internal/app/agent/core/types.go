// Package core is the runtime host of the majortom agent: it wires the cortex session/factory,
// the session lifecycle, and the host adapters.
package core

import (
	"context"
	"encoding/json"
	"io"

	"github.com/xichan96/majortom/internal/app/agent/adapters/audit"
	"github.com/xichan96/majortom/internal/app/agent/adapters/store"
	"github.com/xichan96/majortom/internal/app/agent/policy"
	"github.com/xichan96/majortom/internal/app/agent/tools"
	"github.com/xichan96/majortom/internal/appdto"
)

type (
	Msg              = store.Msg
	ToolCall         = store.ToolCall
	Attachment       = store.Attachment
	Usage            = store.Usage
	SessionData      = store.SessionData
	SessionMeta      = store.SessionMeta
	GoalState        = appdto.GoalState
	PlanStep         = appdto.PlanStep
	UpdatePlanArgs   = appdto.UpdatePlanArgs
	SubagentInfo     = appdto.SubagentInfo
	SubagentEnvelope = appdto.SubagentEnvelope

	ApprovalRequest  = policy.ApprovalRequest
	ApprovalDecision = policy.ApprovalDecision
	ApprovalMode     = policy.ApprovalMode
	Approver         = policy.Approver
	ScopedApprover   = policy.ScopedApprover
	CLIPrompt        = policy.CLIPrompt
	ApprovalPolicy   = policy.ApprovalPolicy
	AuditLogger      = audit.AuditLogger
	AuditEntry       = audit.AuditEntry
)

const (
	ApprovalManual = policy.ApprovalManual
	ApprovalAuto   = policy.ApprovalAuto
)

// Event is an event emitted while the agent runs (consumed by the TUI / plain-text / web output).
type Event struct {
	Type       string // assistant_delta / assistant / thinking_delta / tool_call / tool_result / notice / plan / todo
	ToolCallID string
	ToolName   string
	Summary    string
	Content    string
	// ToolInput is the raw tool-call arguments as JSON (clipped for very large payloads);
	// the web console renders it with a per-tool formatter. Empty when unavailable.
	ToolInput string
	IsError   bool
	// Todo carries the session's task list for a "todo" event (the todo tool's
	// full snapshot); nil for every other event type.
	Todo *appdto.TodoState
	// SessionID names the session a "session_title" event belongs to, so hosts
	// can update the right list entry without re-fetching the session list.
	SessionID string
	// Status is the terminal status of a "done" event (ok / error / cancelled),
	// so the turn-end frame can travel the same live-event path as the rest of
	// the turn and reach every attached connection, not just the one that
	// started it.
	Status string
	// TurnID is the turn a "done" event ends. The active turn is already
	// cleared when the frame is published, so the identity has to ride along
	// instead of being read back from the runtime.
	TurnID string
}

// QuestionOption / QuestionItem / QuestionRequest are host DTOs for structured questions.
type QuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Preview     string `json:"preview,omitempty"`
}

type QuestionItem struct {
	ID          string           `json:"id"`
	Header      string           `json:"header"`
	Question    string           `json:"question"`
	Options     []QuestionOption `json:"options,omitempty"`
	MultiSelect bool             `json:"multiSelect,omitempty"`
	IsSecret    bool             `json:"isSecret,omitempty"`
}

type QuestionRequest struct {
	Questions []QuestionItem
}

// Questioner is implemented by the host UI (TUI / web dialog).
type Questioner interface {
	Ask(ctx context.Context, req QuestionRequest) (map[string]string, error)
}

// SubagentManager is the narrow interface the tool/UI layer uses for read-only subagents.
type SubagentManager interface {
	Execute(ctx context.Context, raw json.RawMessage) (string, bool)
	Snapshot() []SubagentInfo
	Cancel(id string) (string, bool)
	FormatText() string
}

// PlanManager is the narrow interface of the plan/goal manager.
type PlanManager interface {
	UpdatePlan(args UpdatePlanArgs) (*GoalState, error)
}

// ScheduleManager is the narrow interface of the scheduled-task engine
// (internal/app/agent/scheduler). The scheduler package imports this package, so core
// cannot name its concrete types; the host wiring (core.NewRuntime) injects the engine
// through this interface.
// A nil manager (tests that build a bare Runtime) means the schedule_task tool is not offered.
type ScheduleManager interface {
	// CreateTask validates and persists a new task; task is a scheduler.Task value.
	CreateTask(task any) (any, error)
	// ListTasks returns every task; the result is a []scheduler.Task.
	ListTasks() []any
	// Stop shuts the cron scheduler down; called from Runtime.Close.
	Stop()
}

// Toolbox keeps the original host wiring surface (the TUI / web / CLI use it to inject the approver, questioner, and view state).
type Toolbox struct {
	Store             *store.Store
	Approver          Approver
	Questioner        Questioner
	Subagents         SubagentManager
	Workspace         string
	Policy            *ApprovalPolicy
	Audit             *AuditLogger
	AuditSession      string
	AuditRole         string
	PermissionProfile string
	Goal              PlanManager
	PlanMode          bool
	Scheduler         ScheduleManager
	MCP               *tools.MCPManager
	Out               io.Writer
}

// Scheduler returns the scheduled-task manager wired into the toolbox, or nil when the host
// did not provide one (tests that build a bare Runtime). It reads the Toolbox so the host
// wiring can inject the engine after NewRuntime without touching the runtime's private fields.
func (rt *Runtime) Scheduler() ScheduleManager {
	if rt == nil || rt.Toolbox == nil {
		return nil
	}
	return rt.Toolbox.Scheduler
}
