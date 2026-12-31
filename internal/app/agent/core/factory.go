package core

import (
	"strings"
	"time"

	sessionfactory "github.com/xichan96/cortex/session/factory"

	"github.com/xichan96/majortom/internal/app/agent/prompt"
	"github.com/xichan96/majortom/internal/config"
)

// buildSessionFactoryConfig maps majortom's Config to a cortex sessionfactory.Config.
func buildSessionFactoryConfig(cfg config.Config, workspace string, skillRoots []string) *sessionfactory.Config {
	dino := sessionfactory.DefaultConfig()
	dino.DefaultModel = cfg.Model
	provider := providerName(cfg)
	dino.DefaultProvider = provider

	// <= 0 means unlimited in cortex; LoadConfig defaults max_steps to 0.
	dino.MaxIterations = cfg.MaxSteps
	maxInfo := ResolveModelInfo(cfg, provider, cfg.Model)
	if maxInfo.MaxOutput > 0 {
		// The model's declared output limit must be passed to cortex: the upstream default is only 4096,
		// and reasoning tokens count against that budget, so 4k is easily cut off before any body text.
		dino.MaxTokens = maxInfo.MaxOutput
	}
	if effort := strings.TrimSpace(cfg.ReasoningEffort); effort != "" {
		dino.ThinkingLevel = effort
	}
	dino.Timeout = 5 * time.Minute
	// Read-only tool concurrency cap is 10: the old value 3 split 10 independent reads into 4 serial rounds,
	// stretching the latency of each batch of pipelined tool calls.
	dino.MaxToolCallsPerRound = defaultToolParallelism
	dino.Tools.MaxToolParallelism = defaultToolParallelism
	dino.Tools.StreamBufferSize = 128
	// Read-before-write: cortex's fs tools refuse to overwrite or edit a file
	// this session has not read, and refuse content changed since the read.
	dino.Tools.FsObservationPolicy = cfg.FsObservationPolicy
	dino.SystemPrompt = prompt.Build("")
	dino.WorkspaceRoot = workspace
	dino.AllowedReadRoots = append([]string(nil), skillRoots...)
	// The model reads spilled tool output back with Read/Grep, so the spill
	// directory must not be treated as an external path. cortex only has one
	// root list (it also grants write access); the directory holds nothing but
	// disposable tool output, and each file is 0600 inside a 0700 session dir.
	if cfg.ToolResultSpill {
		dino.AllowedReadRoots = append(dino.AllowedReadRoots, toolResultSpillDir(cfg))
	}

	dino.Skills = sessionfactory.SkillsConfig{
		Paths:    append([]string(nil), skillRoots...),
		AutoLoad: len(skillRoots) > 0,
	}

	memoryWindow := cfg.MemoryWindow
	if memoryWindow <= 0 {
		memoryWindow = 100
	}
	// Automatic context merging/compaction (on by default):
	//   - trigger = compact_ratio * context_window, fires when the estimated prompt reaches it;
	//   - target  = trigger * 0.6, the post-compaction budget, leaving headroom for later tool calls.
	// MaxBudgetTokens also serves as the history token budget for prepareMessages at the start of each turn.
	modelInfo := ResolveModelInfo(cfg, provider, cfg.Model)
	ctxWindow := modelInfo.ContextWindow
	if ctxWindow <= 0 {
		ctxWindow = defaultContextWindow
	}
	budgetTokens := 0
	triggerTokens := 0
	ratio := cfg.CompactRatio
	if ratio <= 0 || ratio >= 1 {
		ratio = 0.75
	}
	if cfg.AutoCompact {
		triggerTokens = int(float64(ctxWindow) * ratio)
		budgetTokens = int(float64(triggerTokens) * 0.6)
		if budgetTokens < 4096 {
			budgetTokens = 4096
		}
		if budgetTokens > triggerTokens {
			budgetTokens = triggerTokens
		}
	}
	compressThreshold := cfg.CompressThreshold
	if compressThreshold <= 0 {
		// cortex's fallback triggers summary compaction at Budget.MaxToolCalls/2 (=25) messages.
		// majortom already compacts automatically based on the token budget; keeping the 25-message fallback would make long
		// tasks fire an extra summarization LLM call (and rewrite the session file) every turn, so follow memory_window instead
		// and only compact by message count when the history is genuinely very long.
		compressThreshold = memoryWindow
	}
	dino.Memory = sessionfactory.MemoryConfig{
		EnableCompress:       true,
		EnableLLMCompress:    true,
		CompactionPrefix:     true,
		CacheAnchorTokens:    8000,
		MaxHistoryMessages:   memoryWindow,
		MaxBudgetTokens:      budgetTokens,
		AutoCompact:          cfg.AutoCompact && triggerTokens > 0,
		CompactTriggerTokens: triggerTokens,
		CompressThreshold:    compressThreshold,
		KeepRecentCount:      10,
		Type:                 "memory",
	}
	// majortom does not cap a single turn's budget (the old implementation only had max_steps).
	dino.Budget.Enabled = false

	dino.ToolPipeline = sessionfactory.ToolPipelineConfig{
		Enabled:       true,
		Authorizer:    sessionfactory.ToolPipelineAuthorizerApproval,
		ApprovalScope: "once",
		MaxConcurrent: defaultToolParallelism,
	}
	// Tool results over the pipeline budget are written to a session-private
	// file and the model gets a path hint instead of a middle-truncated body.
	// cortex defaults the spill threshold to 8x the budget (only 960KB+ reaches
	// disk); factor 1 spills as soon as the budget is exceeded.
	if writer := toolResultSpillWriter(cfg, ""); writer != nil {
		dino.ToolPipeline.SpillWriter = writer
		dino.ToolPipeline.SpillThresholdFactor = 1
		// Phase B: keep a head/tail preview plus the omitted byte count and the
		// spill path in the context, and never spill tools whose output the
		// model can re-read from the original file.
		dino.ToolPipeline.SpillRetainHeadTail = cfg.ToolResultSpillHeadTail
		dino.ToolPipeline.SpillSkipTools = append([]string(nil), cfg.ToolResultSpillSkipTools...)
	}
	dino.ApprovalTimeout = 0 // 0 = no timeout while waiting for a manual decision
	// The question tool blocks until the user answers, so it must not inherit the
	// default 60s tool execution timeout. 0 is honored as "no timeout" by the engine.
	if dino.ToolTimeouts == nil {
		dino.ToolTimeouts = make(map[string]time.Duration)
	}
	dino.ToolTimeouts["question"] = 0
	// Bash: default foreground timeout is bash_timeout_seconds; an explicit
	// timeout argument may raise it up to bash_max_timeout_seconds. Long waits
	// should use run_in_background instead of blocking foreground sleep.
	dino.ToolTimeoutCalculator = func(toolName string, input map[string]interface{}) time.Duration {
		return bashToolTimeout(cfg, toolName, input)
	}

	// Keep the factory-level rule set permissive; real per-role filtering is provided by WithSessionToolPolicy,
	// so the parent rule set for subagents does not accidentally block read-only tools.
	dino.Tools.Allowed = append(append([]string(nil), builtinToolNames...), hostToolNames...)
	dino.Tools.ApprovalRequired = []string{"Write", "Edit"}
	dino.Tools.Denied = nil
	dino.Tools.MCPDeferred = false
	dino.Tools.ToolSearchEnabled = false

	dino.Provider = sessionfactory.ProviderConfig{
		Type:    provider,
		APIKey:  providerAPIKey(cfg),
		BaseURL: providerBaseURL(provider, cfg.BaseURL),
	}
	dino.Subagent.Enabled = false
	dino.Trace.Enabled = false
	// cortex's loop detection buckets Bash commands by their first two words, which misclassifies every
	// "cd <dir> && ..." command as the same command, so a few in a row force termination
	// (StopCause=doom_loop). Turn that detection off here and rely on max_steps (when set)
	// and context auto-compaction instead, so normal multi-step tasks are not killed by mistake.
	dino.LoopDetection.Enabled = false
	dino.LoopDetection.MaxRepeats = 0
	return dino
}
