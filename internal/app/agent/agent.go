// Package agent is the stable entry point of the majortom agent:
// the runtime host lives in core, generic mechanics come from cortex, and host adapters live in adapters.
package agent

import (
	"github.com/xichan96/majortom/internal/app/agent/adapters/audit"
	"github.com/xichan96/majortom/internal/app/agent/adapters/hooks"
	"github.com/xichan96/majortom/internal/app/agent/adapters/instructions"
	"github.com/xichan96/majortom/internal/app/agent/adapters/skills"
	"github.com/xichan96/majortom/internal/app/agent/adapters/store"
	"github.com/xichan96/majortom/internal/app/agent/adapters/workspace"
	"github.com/xichan96/majortom/internal/app/agent/core"
	"github.com/xichan96/majortom/internal/app/agent/policy"
	"github.com/xichan96/majortom/internal/app/agent/role"
	"github.com/xichan96/majortom/internal/app/agent/tools"
	"github.com/xichan96/majortom/internal/appdto"
)

// ---- runtime ----

type (
	Runtime          = core.Runtime
	Options          = core.Options
	Config           = core.Config
	ModelConfig      = core.ModelConfig
	MCPServerConfig  = core.MCPServerConfig
	HookConfig       = core.HookConfig
	Event            = core.Event
	Msg              = core.Msg
	ToolCall         = core.ToolCall
	Attachment       = core.Attachment
	Usage            = core.Usage
	GoalState        = core.GoalState
	PlanStep         = core.PlanStep
	TodoState        = appdto.TodoState
	TodoTask         = appdto.TodoTask
	PresetOption     = appdto.PresetOption
	SearchHit        = appdto.SearchHit
	SearchResult     = appdto.SearchResult
	UpdatePlanArgs   = core.UpdatePlanArgs
	SubagentInfo     = core.SubagentInfo
	SubagentEnvelope = core.SubagentEnvelope
	SessionData      = core.SessionData
	SessionMeta      = core.SessionMeta
	SearchScope      = core.SearchScope
	QuestionOption   = core.QuestionOption
	QuestionItem     = core.QuestionItem
	QuestionRequest  = core.QuestionRequest
	Questioner       = core.Questioner
	Toolbox          = core.Toolbox
	ModelInfo        = core.ModelInfo
	ScheduleManager  = core.ScheduleManager
	Store            = store.Store
	Note             = store.Note
	Skill            = skills.Skill
	Role             = role.Role
	InstructionFile  = instructions.InstructionFile
	InstructionState = instructions.InstructionState
	Agent            = core.Agent
	SessionLog       = core.SessionLog
	GoalManager      = core.GoalManager
	// Live trace stream (docs/internals/inspector.md §4.3).
	TraceHub        = core.TraceHub
	TraceSubscriber = core.TraceSubscriber
	ActiveTurn      = core.ActiveTurn
	// Live turn-event stream: every connection attached to a session receives
	// the events of a turn it did not start (browser refresh / WS reconnect).
	LiveEventHub   = core.LiveEventHub
	LiveSubscriber = core.LiveSubscriber
	LiveTurn       = core.LiveTurn

	BackgroundTaskRecord = core.BackgroundTaskRecord
	BackgroundShellInfo  = core.BackgroundShellInfo
)

var (
	NewRuntime           = core.NewRuntime
	NewSessionRuntime    = core.NewSessionRuntime
	DefaultConfigPath    = core.DefaultConfigPath
	DefaultDataDir       = core.DefaultDataDir
	LoadConfig           = core.LoadConfig
	MajortomHome         = core.MajortomHome
	EnsureMajortomHome   = core.EnsureMajortomHome
	SampleConfig         = core.SampleConfig
	FallbackAPIKey       = core.FallbackAPIKey
	NormalizeProviderURL = core.NormalizeProviderURL
	NewEmptySession      = core.NewEmptySession
	TouchSession         = core.TouchSession
	ListSessions         = core.ListSessions
	SearchSessions       = core.SearchSessions
	SearchSessionsScoped = core.SearchSessionsScoped
	LoadSession          = core.LoadSession
	DeleteSession        = core.DeleteSession
	RenameSession        = core.RenameSession
	FormatSessionList    = core.FormatSessionList
	ResolveSessionRef    = core.ResolveSessionRef
	SummarizeToolCall    = core.SummarizeToolCall
	NewGoalManager       = core.NewGoalManager
	NewSessionLog        = core.NewSessionLog
	GitBranch            = workspace.GitBranch
	ResolveModelInfo     = core.ResolveModelInfo
	ListModels           = core.ListModels
	SaveSessionGoal      = core.SaveSessionGoal
	// ErrPresetNeedsConfirm is returned when a permission preset requires explicit confirmation
	// (the built-in full preset) before it can be selected.
	ErrPresetNeedsConfirm = core.ErrPresetNeedsConfirm
)

// ---- approval policy ----

type (
	ApprovalRequest  = policy.ApprovalRequest
	ApprovalDecision = policy.ApprovalDecision
	ApprovalMode     = policy.ApprovalMode
	Approver         = policy.Approver
	ScopedApprover   = policy.ScopedApprover
	CLIPrompt        = policy.CLIPrompt
	ApprovalPolicy   = policy.ApprovalPolicy
)

const (
	ApprovalManual = policy.ApprovalManual
	ApprovalAuto   = policy.ApprovalAuto
)

var (
	NewApprovalPolicy     = policy.NewApprovalPolicy
	NormalizeApprovalMode = policy.NormalizeApprovalMode
	FormatPolicyResult    = policy.FormatPolicyResult
	LoadApprovalRules     = policy.LoadApprovalRules
	ErrNoApprovalPolicy   = policy.ErrNoApprovalPolicy
)

// ---- audit / hooks ----

type (
	AuditEntry  = audit.AuditEntry
	AuditLogger = audit.AuditLogger
	HookResult  = hooks.HookResult
	HookRunner  = hooks.HookRunner
)

const (
	HookBeforeTool     = hooks.HookBeforeTool
	HookAfterTool      = hooks.HookAfterTool
	HookBeforeApproval = hooks.HookBeforeApproval
	HookSessionStart   = hooks.HookSessionStart
	HookSessionEnd     = hooks.HookSessionEnd

	HookTurnStart            = hooks.HookTurnStart
	HookTurnEnd              = hooks.HookTurnEnd
	HookTurnError            = hooks.HookTurnError
	HookApprovalWaiting      = hooks.HookApprovalWaiting
	HookPlanAwaitingApproval = hooks.HookPlanAwaitingApproval
	HookGoalCompleted        = hooks.HookGoalCompleted
	HookQuestionWaiting      = hooks.HookQuestionWaiting
)

var (
	NewAuditLogger = audit.NewAuditLogger
	NewHookRunner  = hooks.NewHookRunner
	RedactSecrets  = audit.RedactSecrets
)

// ---- skills / roles / rules ----

var (
	SkillSearchDirs          = skills.SkillSearchDirs
	DefaultSkillsDir         = skills.DefaultSkillsDir
	DiscoverSkills           = skills.DiscoverSkills
	FindSkill                = skills.FindSkill
	FormatSkillList          = skills.FormatSkillList
	ExpandSkillPrompt        = skills.ExpandSkillPrompt
	ReadSkillFile            = skills.ReadSkillFile
	SplitSlashCommand        = skills.SplitSlashCommand
	LooksLikeSlashCommand    = skills.LooksLikeSlashCommand
	RoleSearchDirs           = role.RoleSearchDirs
	DefaultRolesDir          = role.DefaultRolesDir
	DiscoverRoles            = role.DiscoverRoles
	FindRole                 = role.FindRole
	FormatRoleList           = role.FormatRoleList
	RoleSkillDirs            = role.RoleSkillDirs
	SplitRoleMention         = role.SplitRoleMention
	InvalidRoleError         = role.InvalidRoleError
	ProjectRoot              = instructions.ProjectRoot
	ProjectTrusted           = instructions.ProjectTrusted
	SetProjectTrust          = instructions.SetProjectTrust
	BuildInstructions        = instructions.BuildInstructions
	FormatInstructionSummary = instructions.FormatInstructionSummary
	GlobalRulesPath          = instructions.GlobalRulesPath
	SaveGlobalRules          = instructions.SaveGlobalRules
	RoleRolesDirFor          = role.RolesDirFor
	ValidRoleName            = role.ValidName
)

// ---- note store ----

var (
	NewStore           = store.NewStore
	FormatNoteList     = store.FormatNoteList
	SaveSession        = store.SaveSession
	AuditPathFor       = audit.AuditPathFor
	ErrSessionNotFound = store.ErrSessionNotFound
)

// ---- tools ----

var (
	NewMCPManager = tools.NewMCPManager
)

// Ensure appdto stays referenced (goal/plan DTOs are exposed through aliases).
var _ = appdto.GoalState{}
