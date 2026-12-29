// Package eval runs declarative agent-harness scenarios ("evals") against the
// real core.Runtime. Deterministic scenarios drive a scripted OpenAI-compatible
// SSE server; live scenarios use a configured provider. See docs/internals/evals.md.
package eval

import (
	"encoding/json"

	"github.com/xichan96/majortom/internal/app/agent/core"
)

// Scenario schema and runner versions are stamped into reports so baselines
// can reject incompatible files.
const (
	ReportSchema          = 1
	ScenarioSchemaVersion = 1
	RunnerVersion         = "1"
)

// Outcome strings mirror core.TurnOutcome values used in Expect.Outcome.
const (
	OutcomeCompleted     = string(core.TurnOutcomeCompleted)
	OutcomeLoopGuard     = string(core.TurnOutcomeLoopGuard)
	OutcomeProgressJudge = string(core.TurnOutcomeProgressJudge)
	OutcomeClassifier    = string(core.TurnOutcomeClassifier)
	OutcomeMaxSteps      = string(core.TurnOutcomeMaxSteps)
	OutcomeContext       = string(core.TurnOutcomeContextWindow)
	OutcomeCancelled     = string(core.TurnOutcomeCancelled)
	OutcomeError         = string(core.TurnOutcomeError)
)

// Scenario is one declarative eval case loaded from JSON.
type Scenario struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Tags        []string        `json:"tags,omitempty"`
	LiveOnly    bool            `json:"live_only,omitempty"`
	Prompt      string          `json:"prompt,omitempty"`
	Workspace   *WorkspaceSpec  `json:"workspace,omitempty"`
	Config      *ScenarioConfig `json:"config,omitempty"`
	Steps       []ScriptStep    `json:"steps,omitempty"`
	Fallback    *ScriptStep     `json:"fallback,omitempty"`
	Judge       []ScriptStep    `json:"judge,omitempty"`
	Classifier  []ScriptStep    `json:"classifier,omitempty"`
	Expect      Expect          `json:"expect"`
}

// WorkspaceSpec seeds files into the scenario's temp workspace.
type WorkspaceSpec struct {
	Files map[string]string `json:"files,omitempty"`
}

// ScriptStep is one scripted model response (or classifier/judge reply).
type ScriptStep struct {
	Content string          `json:"content,omitempty"`
	Tool    string          `json:"tool,omitempty"`
	Args    json.RawMessage `json:"args,omitempty"`
	ID      string          `json:"id,omitempty"`
	// Status, when >= 400, makes the fake server return that HTTP error
	// instead of an SSE response (used to exercise failure paths).
	Status int `json:"status,omitempty"`
}

// ScenarioConfig is the whitelist of host config overrides a scenario may set.
// It deliberately excludes hooks, MCP servers, API keys and permission profiles:
// scenario files are executable input and must not configure arbitrary code or
// bypass the approval policy.
type ScenarioConfig struct {
	ApprovalMode                   *string `json:"approval_mode,omitempty"`
	MaxSteps                       *int    `json:"max_steps,omitempty"`
	MemoryWindow                   *int    `json:"memory_window,omitempty"`
	CompressThreshold              *int    `json:"compress_threshold,omitempty"`
	AutoCompact                    *bool   `json:"auto_compact,omitempty"`
	LoopJudge                      *bool   `json:"loop_judge,omitempty"`
	LoopGuardRepeats               *int    `json:"loop_guard_repeats,omitempty"`
	LoopGuardPeriod                *int    `json:"loop_guard_period,omitempty"`
	PermissionClassifier           *bool   `json:"permission_classifier,omitempty"`
	PermissionClassifierOnError    *string `json:"permission_classifier_on_error,omitempty"`
	PermissionClassifierDenyStreak *int    `json:"permission_classifier_deny_streak,omitempty"`
	PermissionClassifierDenyWindow *int    `json:"permission_classifier_deny_window,omitempty"`
	ContextWindow                  *int    `json:"context_window,omitempty"`
	MaxTokens                      *int    `json:"max_tokens,omitempty"`
}

// FileExpect checks one file inside the temp workspace after the turn.
type FileExpect struct {
	Contains string  `json:"contains,omitempty"`
	Equals   *string `json:"equals,omitempty"`
	Absent   bool    `json:"absent,omitempty"`
}

// Expect holds the assertions evaluated against one scenario run.
type Expect struct {
	Outcome               string                `json:"outcome,omitempty"`
	ErrorContains         string                `json:"error_contains,omitempty"`
	ErrorNotContains      string                `json:"error_not_contains,omitempty"`
	FinalContains         string                `json:"final_contains,omitempty"`
	FinalNotContains      string                `json:"final_not_contains,omitempty"`
	ToolCallsMin          *int                  `json:"tool_calls_min,omitempty"`
	ToolCallsMax          *int                  `json:"tool_calls_max,omitempty"`
	MainModelCallsMin     *int                  `json:"main_model_calls_min,omitempty"`
	JudgeCallsMin         *int                  `json:"judge_calls_min,omitempty"`
	ClassifierCallsMin    *int                  `json:"classifier_calls_min,omitempty"`
	ToolNamesContains     []string              `json:"tool_names_contains,omitempty"`
	ToolResultsContain    []string              `json:"tool_results_contain,omitempty"`
	ToolResultsNotContain []string              `json:"tool_results_not_contain,omitempty"`
	NoticesContain        []string              `json:"notices_contain,omitempty"`
	NoticesNotContain     []string              `json:"notices_not_contain,omitempty"`
	WorkspaceFiles        map[string]FileExpect `json:"workspace_files,omitempty"`
}

// Metrics is the per-scenario measure block in a report.
type Metrics struct {
	DurationMS      int64 `json:"duration_ms"`
	MainModelCalls  int   `json:"main_model_calls"`
	JudgeCalls      int   `json:"judge_calls"`
	ClassifierCalls int   `json:"classifier_calls"`
	ToolCalls       int   `json:"tool_calls"`
	NoticeCount     int   `json:"notice_count"`
	SteerCount      int   `json:"steer_count"`
	AssistantChars  int   `json:"assistant_chars"`
}

// Result is one scenario's outcome in a report.
type Result struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Outcome     string   `json:"outcome,omitempty"`
	Passed      bool     `json:"passed"`
	Skipped     bool     `json:"skipped,omitempty"`
	Failures    []string `json:"failures,omitempty"`
	Metrics     Metrics  `json:"metrics"`
	Error       string   `json:"error,omitempty"`
}

// TagSummary aggregates passed/total per tag.
type TagSummary struct {
	Total  int `json:"total"`
	Passed int `json:"passed"`
}

// Summary aggregates the report.
type Summary struct {
	Total      int                   `json:"total"`
	Passed     int                   `json:"passed"`
	Failed     int                   `json:"failed"`
	Skipped    int                   `json:"skipped"`
	PassRate   float64               `json:"pass_rate"`
	DurationMS int64                 `json:"duration_ms"`
	ByTag      map[string]TagSummary `json:"by_tag,omitempty"`
}

// Report is the machine-readable eval report.
type Report struct {
	Schema                int      `json:"schema"`
	ScenarioSchemaVersion int      `json:"scenario_schema_version"`
	RunnerVersion         string   `json:"runner_version"`
	GeneratedAt           string   `json:"generated_at"`
	Mode                  string   `json:"mode"`
	Model                 string   `json:"model,omitempty"`
	Summary               Summary  `json:"summary"`
	Results               []Result `json:"results"`
}
