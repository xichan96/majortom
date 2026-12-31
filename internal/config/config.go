// Package config 负责 majortom 配置加载与 ~/.majortom 主目录约定。
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/xichan96/majortom/internal/pkg/util"
)

// Config 是 majortom 的运行时配置。
// toml 标签的 omitempty 只影响写回 config.toml（SaveConfig）时的取舍，不影响解码。
// 注意：auto_compact / compact_ratio 不能加 omitempty，否则 false 会被读回成默认的 true。
type Config struct {
	Provider          string `toml:"provider"` // openai（OpenAI 兼容接口）或 anthropic
	BaseURL           string `toml:"base_url,omitempty"`
	APIKey            string `toml:"api_key,omitempty"`
	Model             string `toml:"model"`
	MaxSteps          int    `toml:"max_steps"` // <= 0 表示单轮不限步数（默认）
	DataDir           string `toml:"data_dir,omitempty"`
	ApprovalMode      string `toml:"approval_mode,omitempty"`
	MemoryWindow      int    `toml:"memory_window,omitempty"`
	CompressThreshold int    `toml:"compress_threshold,omitempty"`
	// AutoCompact 默认开启：上下文占用达到 CompactRatio * context_window 时
	// 自动合并/压缩历史（中段生成摘要，保留头部锚点与最近尾部）。
	AutoCompact  bool    `toml:"auto_compact"`
	CompactRatio float64 `toml:"compact_ratio"`
	// LoopJudge 默认开启：每 N 次工具调用让一个轻量 LLM 看最近的调用结果，
	// 判断是否在无进展地打转；先发纠正提醒，再次判定停止才中止本轮。
	LoopJudge      bool   `toml:"loop_judge"`
	LoopJudgeModel string `toml:"loop_judge_model,omitempty"` // 空值沿用当前主模型
	// PermissionClassifier 默认开启：在 auto 审批模式 / auto 权限画像下，
	// 规则判定为 prompt 的命令和文件写入会先交给轻量 LLM 分类器判断是否安全；
	// allow 自动放行，ask 回退人工确认，deny 拒绝。分类器不可用时按 deny 处理（fail-closed）。
	PermissionClassifier      bool   `toml:"permission_classifier"`
	PermissionClassifierModel string `toml:"permission_classifier_model,omitempty"` // 空值沿用当前主模型
	// PermissionClassifierAskBlocks 控制分类器返回 ask 时是否阻塞等人工确认。
	// 默认 true（回退人工确认）；设为 false 时 auto 模式直接放行并记 flagged_classifier 审计，
	// 只保留 deny 作为硬拒绝，使 auto 模式真正自动执行。
	PermissionClassifierAskBlocks bool `toml:"permission_classifier_ask_blocks"`
	// 会话标题生成：首条用户消息后异步用轻量 LLM 生成标题，失败保留确定性 fallback。
	// 默认开启；仅交互会话生成（定时任务/子代理跳过），用户手动改名后不再覆盖。
	TitleGeneration      bool   `toml:"title_generation"`
	TitleModel           string `toml:"title_model,omitempty"` // 空值沿用当前主模型
	TitleMaxInputBytes   int    `toml:"title_max_input_bytes,omitempty"`
	TitleMaxOutputTokens int    `toml:"title_max_output_tokens,omitempty"`
	TitleTimeoutSeconds  int    `toml:"title_timeout_seconds,omitempty"`
	// 工具结果落盘：超预算的工具输出写到磁盘，模型只看到首尾预览 + 文件路径。
	// 默认开启；目录默认 <DataDir>/tool-results，保留期默认 7 天。
	ToolResultSpill              bool   `toml:"tool_result_spill"`
	ToolResultSpillDir           string `toml:"tool_result_spill_dir,omitempty"`
	ToolResultSpillRetentionDays int    `toml:"tool_result_spill_retention_days,omitempty"`
	// 落盘结果在上下文里保留首尾预览（而非只给路径），并附省略字节数与文件路径。
	// 默认开启；Read 类工具永不落盘（模型可直接重读原文件）。
	ToolResultSpillHeadTail  bool     `toml:"tool_result_spill_head_tail"`
	ToolResultSpillSkipTools []string `toml:"tool_result_spill_skip_tools,omitempty"`
	// 读前写保护：Write/Edit 要求本会话先 Read 过目标文件，且内容未在读取后被外部修改。
	// 默认开启；关闭后恢复「不读也能改」的旧行为。
	FsObservationPolicy bool `toml:"fs_observation_policy"`
	// 对话 session 的守卫参数（定时任务等自动化 run 不启用这些对话守卫）。
	BashTimeoutSeconds    int `toml:"bash_timeout_seconds,omitempty"`
	BashMaxTimeoutSeconds int `toml:"bash_max_timeout_seconds,omitempty"`
	LoopGuardRepeats      int `toml:"loop_guard_repeats,omitempty"`
	LoopGuardPeriod       int `toml:"loop_guard_period,omitempty"`
	// 重复工具调用提醒（建议式，不阻断）：同一调用连续重复到阈值时追加一条提醒。
	RepeatReminderThresholds   []int    `toml:"repeat_reminder_thresholds,omitempty"`
	RepeatReminderInclude      []string `toml:"repeat_reminder_include,omitempty"`
	RepeatReminderExclude      []string `toml:"repeat_reminder_exclude,omitempty"`
	RepeatReminderRestartAfter []string `toml:"repeat_reminder_restart_after,omitempty"`
	// LoopGuardHardStop 为 true 时恢复旧行为：精确重复也由周期守卫停 turn。
	LoopGuardHardStop              bool   `toml:"loop_guard_hard_stop"`
	PermissionClassifierDenyStreak int    `toml:"permission_classifier_deny_streak,omitempty"`
	PermissionClassifierDenyWindow int    `toml:"permission_classifier_deny_window,omitempty"`
	PermissionClassifierOnError    string `toml:"permission_classifier_on_error,omitempty"` // deny (默认) / ask
	// Background tasks (docs/adr/0006-async-tasks.md).
	BackgroundTaskEnabled               bool              `toml:"background_task_enabled"`
	BackgroundTaskMaxConcurrent         int               `toml:"background_task_max_concurrent,omitempty"`
	BackgroundTaskMaxConcurrentGlobal   int               `toml:"background_task_max_concurrent_global,omitempty"`
	BackgroundTaskDefaultTimeoutSeconds int               `toml:"background_task_default_timeout_seconds,omitempty"`
	BackgroundTaskMaxTimeoutSeconds     int               `toml:"background_task_max_timeout_seconds,omitempty"`
	BackgroundTaskMaxSteps              int               `toml:"background_task_max_steps,omitempty"`
	BackgroundTaskWaitMaxMs             int               `toml:"background_task_wait_max_ms,omitempty"`
	BackgroundTaskAllowFullPermission   bool              `toml:"background_task_allow_full_permission"`
	BackgroundTaskMaxOutputChars        int               `toml:"background_task_max_output_chars,omitempty"`
	BackgroundTaskRetentionCount        int               `toml:"background_task_retention_count,omitempty"`
	BackgroundTaskRetentionDays         int               `toml:"background_task_retention_days,omitempty"`
	BackgroundTaskQueue                 bool              `toml:"background_task_queue"`
	BackgroundTaskMaxRetries            int               `toml:"background_task_max_retries,omitempty"`
	BackgroundTaskWorktree              bool              `toml:"background_task_worktree"`
	BackgroundShellTimeoutSeconds       int               `toml:"background_shell_timeout_seconds,omitempty"`
	BackgroundShellMaxTimeoutSeconds    int               `toml:"background_shell_max_timeout_seconds,omitempty"`
	BackgroundNotifyEnabled             bool              `toml:"background_notify_enabled"`
	APIKeys                             []string          `toml:"api_keys,omitempty"`
	ModelAliases                        map[string]string `toml:"model_aliases,omitempty"`
	MCP                                 []MCPServerConfig `toml:"mcp_servers,omitempty"`

	// 项目/全局规则与信任
	TrustProject bool `toml:"trust_project,omitempty"`
	// 模型元数据与推理/上下文控制
	ContextWindow   int    `toml:"context_window,omitempty"`
	MaxTokens       int    `toml:"max_tokens,omitempty"` // 单次回复最大输出 token；<=0 使用模型元数据
	ReserveTokens   int    `toml:"reserve_tokens,omitempty"`
	ReasoningEffort string `toml:"reasoning_effort,omitempty"`
	// ShowThinking 控制是否把模型的 thinking 流（thinking_delta 事件）转发给界面。
	// 默认开启；关闭后界面不再收到思考过程，但思考文本仍随消息持久化并进入搜索索引。
	// 它是展示开关，与请求侧的 reasoning_effort 无关。
	ShowThinking bool          `toml:"show_thinking"`
	Models       []ModelConfig `toml:"models,omitempty"`
	// 权限画像、Hook 与审计
	PermissionProfile    string            `toml:"permission_profile,omitempty"` // readonly / ask / auto / full
	RolePermissions      map[string]string `toml:"role_permissions,omitempty"`
	WorkspacePermissions map[string]string `toml:"workspace_permissions,omitempty"`
	// 权限预设：把 permission_profile 与 approval_mode 捆绑成具名预设（docs/designs/harness-borrowing.md §3.4）。
	// 内置 readonly/ask/auto/full 四个预设；同名条目覆盖内置预设。
	PermissionPresets []PermissionPreset `toml:"permission_presets,omitempty"`
	// DefaultPermissionPreset 是未指定预设时使用的预设名；空值表示沿用上面的 profile + approval_mode。
	DefaultPermissionPreset string `toml:"default_permission_preset,omitempty"`
	// PermissionSkipConfirmations 为 true 时切换预设不要求确认（full 预设默认会要求确认）。
	PermissionSkipConfirmations bool   `toml:"permission_skip_confirmations,omitempty"`
	AuditLog                    string `toml:"audit_log,omitempty"`
	Telemetry                   string `toml:"telemetry,omitempty"` // ""/"on" 默认开启；"off" 关闭
	// Language 是界面语言：zh（默认）/ en。
	Language   string            `toml:"language,omitempty"`
	Hooks      []HookConfig      `toml:"hooks,omitempty"`
	Extensions []ExtensionConfig `toml:"extensions,omitempty"`
}

// ExtensionConfig configures one out-of-process agent extension.
// Packages live in ~/.majortom/extensions/<name>/ or the project's
// .mjt/extensions/<name>/ (trusted projects only), each with a
// cortex-plugin.json manifest. Entries without path match a discovered package
// by name to toggle or override it.
type ExtensionConfig struct {
	Name           string   `toml:"name" json:"name"`
	Path           string   `toml:"path,omitempty" json:"path,omitempty"`
	Enabled        *bool    `toml:"enabled,omitempty" json:"enabled,omitempty"`
	Env            []string `toml:"env,omitempty" json:"env,omitempty"`
	TimeoutSeconds int      `toml:"timeout_seconds,omitempty" json:"timeout_seconds,omitempty"`
	// ApproveTools explicitly pre-approves matching extension tools without a
	// manual prompt (raw tool name, full ext__name__tool, or a trailing *).
	ApproveTools []string `toml:"approve_tools,omitempty" json:"approve_tools,omitempty"`
}

// IsEnabled reports whether the entry is enabled (default true when omitted).
func (e ExtensionConfig) IsEnabled() bool { return e.Enabled == nil || *e.Enabled }

// MCPServerConfig 定义一个 MCP stdio 服务。
type MCPServerConfig struct {
	Name    string   `toml:"name" json:"name"`
	Command string   `toml:"command" json:"command"`
	Args    []string `toml:"args,omitempty" json:"args,omitempty"`
}

// HookConfig 定义一个生命周期 Hook（通过 shell 命令执行，stdin/stdout 为 JSON）。
type HookConfig struct {
	Name           string `toml:"name" json:"name"`
	Event          string `toml:"event" json:"event"` // before_tool / after_tool / before_approval / session_start / session_end
	Command        string `toml:"command" json:"command"`
	TimeoutSeconds int    `toml:"timeout_seconds,omitempty" json:"timeout_seconds,omitempty"`
	FailClosed     bool   `toml:"fail_closed,omitempty" json:"fail_closed,omitempty"`
}

// ModelConfig 是 config.toml 中自定义模型元数据。
type ModelConfig struct {
	Provider      string  `toml:"provider" json:"provider"`
	Model         string  `toml:"model" json:"model"`
	ContextWindow int     `toml:"context_window,omitempty" json:"context_window,omitempty"`
	MaxOutput     int     `toml:"max_output,omitempty" json:"max_output,omitempty"`
	Reasoning     bool    `toml:"reasoning,omitempty" json:"reasoning,omitempty"`
	InputPrice    float64 `toml:"input_price,omitempty" json:"input_price,omitempty"`   // USD / 1M tokens
	OutputPrice   float64 `toml:"output_price,omitempty" json:"output_price,omitempty"` // USD / 1M tokens
}

const (
	defaultMemoryWindow  = 100
	defaultReserveTokens = 16384
)

// DefaultLanguage 是界面语言的默认值（中文）。
const DefaultLanguage = "zh"

// SupportedLanguages 是界面支持的语言（默认中文与英文）。
var SupportedLanguages = []string{"zh", "en"}

// NormalizeLanguage 把语言值归一化为受支持的语言；空值或未知值回落到默认中文。
// 返回归一化后的值以及它是否是受支持的取值。
func NormalizeLanguage(v string) (string, bool) {
	l := strings.ToLower(strings.TrimSpace(v))
	if l == "" {
		return DefaultLanguage, true
	}
	for _, s := range SupportedLanguages {
		if l == s {
			return l, true
		}
	}
	return l, false
}

// DefaultConfigPath 返回 majortom 配置文件路径：
// MAJORTOM_CONFIG → ~/.majortom/config.toml。
func DefaultConfigPath() string {
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_CONFIG")); v != "" {
		return v
	}
	return filepath.Join(MajortomHome(), "config.toml")
}

// DefaultDataDir 返回 ~/.majortom（或 MAJORTOM_DATA_DIR）。
func DefaultDataDir() string {
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_DATA_DIR")); v != "" {
		return util.ExpandHomePath(v)
	}
	return MajortomHome()
}

// defaultConfig 返回解码 config.toml 之前的内置默认值。
func defaultConfig() Config {
	return Config{
		Provider:                            "openai",
		MaxSteps:                            0, // unlimited by default; set max_steps > 0 to cap a turn
		ApprovalMode:                        "manual",
		MemoryWindow:                        defaultMemoryWindow,
		CompressThreshold:                   0, // 0 表示按模型真实 context_window - reserve_tokens 自动计算
		ReserveTokens:                       defaultReserveTokens,
		AutoCompact:                         true,
		CompactRatio:                        0.75,
		ToolResultSpill:                     true,
		ToolResultSpillRetentionDays:        7,
		ToolResultSpillHeadTail:             true,
		ToolResultSpillSkipTools:            []string{"read", "glob", "grep"},
		FsObservationPolicy:                 true,
		LoopJudge:                           true,
		PermissionClassifier:                true,
		PermissionClassifierAskBlocks:       true,
		TitleGeneration:                     true,
		ShowThinking:                        true,
		TitleMaxInputBytes:                  4000,
		TitleMaxOutputTokens:                64,
		TitleTimeoutSeconds:                 15,
		BashTimeoutSeconds:                  120,
		BashMaxTimeoutSeconds:               600,
		LoopGuardRepeats:                    3,
		LoopGuardPeriod:                     4,
		RepeatReminderThresholds:            []int{3, 5, 8},
		RepeatReminderExclude:               []string{"todo", "update_plan"},
		RepeatReminderRestartAfter:          []string{"job_output", "background_task", "question"},
		PermissionClassifierDenyStreak:      3,
		PermissionClassifierDenyWindow:      10,
		PermissionClassifierOnError:         "deny",
		BackgroundTaskEnabled:               true,
		BackgroundTaskMaxConcurrent:         3,
		BackgroundTaskMaxConcurrentGlobal:   10,
		BackgroundTaskDefaultTimeoutSeconds: 300,
		BackgroundTaskMaxTimeoutSeconds:     3600,
		BackgroundTaskMaxSteps:              100,
		BackgroundTaskWaitMaxMs:             60000,
		BackgroundTaskMaxOutputChars:        4000,
		BackgroundTaskRetentionCount:        200,
		BackgroundTaskRetentionDays:         7,
		BackgroundShellTimeoutSeconds:       600,
		BackgroundShellMaxTimeoutSeconds:    3600,
		BackgroundNotifyEnabled:             true,
		Language:                            DefaultLanguage,
	}
}

// LoadFileConfig 只读取 config.toml 本身（默认值 + 文件），不叠加环境变量也不再做归一化。
// 设置界面保存配置时以它为基底，这样环境变量带来的值（如 MAJORTOM_API_KEY）
// 不会被固化写进文件，界面上未涉及的键也保持原样。
func LoadFileConfig(path string) (Config, error) {
	cfg := defaultConfig()
	if strings.TrimSpace(path) == "" {
		path = DefaultConfigPath()
	}
	if _, err := os.Stat(path); err == nil {
		if _, err := toml.DecodeFile(path, &cfg); err != nil {
			return cfg, fmt.Errorf("failed to parse config file %s: %w", path, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return cfg, fmt.Errorf("failed to read config file %s: %w", path, err)
	}
	return cfg, nil
}

// LoadConfig 读取配置文件（不存在时用默认值），再叠加环境变量覆盖。
func LoadConfig(path string) (Config, error) {
	cfg, err := LoadFileConfig(path)
	if err != nil {
		return cfg, err
	}
	applyEnvOverrides(&cfg)
	normalizeLoaded(&cfg)
	return cfg, nil
}

// applyEnvOverrides 叠加 MAJORTOM_* 环境变量（非空才生效）。
func applyEnvOverrides(cfg *Config) {
	for _, e := range []struct {
		name string
		dst  *string
	}{
		{"MAJORTOM_PROVIDER", &cfg.Provider},
		{"MAJORTOM_BASE_URL", &cfg.BaseURL},
		{"MAJORTOM_API_KEY", &cfg.APIKey},
		{"MAJORTOM_MODEL", &cfg.Model},
		{"MAJORTOM_DATA_DIR", &cfg.DataDir},
	} {
		if v := strings.TrimSpace(os.Getenv(e.name)); v != "" {
			*e.dst = v
		}
	}
	for _, e := range []struct {
		name string
		dst  *int
		min  int
	}{
		{"MAJORTOM_MAX_STEPS", &cfg.MaxSteps, 0},
		{"MAJORTOM_MEMORY_WINDOW", &cfg.MemoryWindow, 1},
		{"MAJORTOM_COMPRESS_THRESHOLD", &cfg.CompressThreshold, 1},
		{"MAJORTOM_MAX_TOKENS", &cfg.MaxTokens, 1},
	} {
		if v := strings.TrimSpace(os.Getenv(e.name)); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n >= e.min {
				*e.dst = n
			}
		}
	}
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_APPROVAL_MODE")); v != "" {
		cfg.ApprovalMode = strings.ToLower(v)
	}
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_AUTO_COMPACT")); v != "" {
		switch strings.ToLower(v) {
		case "0", "false", "off", "no":
			cfg.AutoCompact = false
		case "1", "true", "on", "yes":
			cfg.AutoCompact = true
		}
	}
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_COMPACT_RATIO")); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 && f < 1 {
			cfg.CompactRatio = f
		}
	}
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_LOOP_JUDGE")); v != "" {
		switch strings.ToLower(v) {
		case "0", "false", "off", "no":
			cfg.LoopJudge = false
		case "1", "true", "on", "yes":
			cfg.LoopJudge = true
		}
	}
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_LOOP_JUDGE_MODEL")); v != "" {
		cfg.LoopJudgeModel = v
	}
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_PERMISSION_CLASSIFIER")); v != "" {
		switch strings.ToLower(v) {
		case "0", "false", "off", "no":
			cfg.PermissionClassifier = false
		case "1", "true", "on", "yes":
			cfg.PermissionClassifier = true
		}
	}
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_PERMISSION_CLASSIFIER_MODEL")); v != "" {
		cfg.PermissionClassifierModel = v
	}
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_PERMISSION_CLASSIFIER_ASK_BLOCKS")); v != "" {
		switch strings.ToLower(v) {
		case "0", "false", "off", "no":
			cfg.PermissionClassifierAskBlocks = false
		case "1", "true", "on", "yes":
			cfg.PermissionClassifierAskBlocks = true
		}
	}
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_PERMISSION_CLASSIFIER_ON_ERROR")); v != "" {
		cfg.PermissionClassifierOnError = strings.ToLower(v)
	}
	for _, e := range []struct {
		name string
		dst  *int
		min  int
	}{
		{"MAJORTOM_BASH_TIMEOUT_SECONDS", &cfg.BashTimeoutSeconds, 1},
		{"MAJORTOM_BASH_MAX_TIMEOUT_SECONDS", &cfg.BashMaxTimeoutSeconds, 1},
		{"MAJORTOM_LOOP_GUARD_REPEATS", &cfg.LoopGuardRepeats, 1},
		{"MAJORTOM_LOOP_GUARD_PERIOD", &cfg.LoopGuardPeriod, 1},
		{"MAJORTOM_PERMISSION_CLASSIFIER_DENY_STREAK", &cfg.PermissionClassifierDenyStreak, 1},
		{"MAJORTOM_PERMISSION_CLASSIFIER_DENY_WINDOW", &cfg.PermissionClassifierDenyWindow, 1},
		{"MAJORTOM_BACKGROUND_TASK_MAX_CONCURRENT", &cfg.BackgroundTaskMaxConcurrent, 1},
		{"MAJORTOM_BACKGROUND_TASK_MAX_CONCURRENT_GLOBAL", &cfg.BackgroundTaskMaxConcurrentGlobal, 1},
		{"MAJORTOM_BACKGROUND_TASK_DEFAULT_TIMEOUT_SECONDS", &cfg.BackgroundTaskDefaultTimeoutSeconds, 1},
		{"MAJORTOM_BACKGROUND_TASK_MAX_TIMEOUT_SECONDS", &cfg.BackgroundTaskMaxTimeoutSeconds, 1},
		{"MAJORTOM_BACKGROUND_TASK_MAX_STEPS", &cfg.BackgroundTaskMaxSteps, 1},
		{"MAJORTOM_BACKGROUND_TASK_WAIT_MAX_MS", &cfg.BackgroundTaskWaitMaxMs, 1},
		{"MAJORTOM_BACKGROUND_TASK_MAX_OUTPUT_CHARS", &cfg.BackgroundTaskMaxOutputChars, 1},
		{"MAJORTOM_BACKGROUND_TASK_RETENTION_COUNT", &cfg.BackgroundTaskRetentionCount, 1},
		{"MAJORTOM_BACKGROUND_TASK_RETENTION_DAYS", &cfg.BackgroundTaskRetentionDays, 1},
		{"MAJORTOM_BACKGROUND_TASK_MAX_RETRIES", &cfg.BackgroundTaskMaxRetries, 0},
		{"MAJORTOM_BACKGROUND_SHELL_TIMEOUT_SECONDS", &cfg.BackgroundShellTimeoutSeconds, 1},
		{"MAJORTOM_BACKGROUND_SHELL_MAX_TIMEOUT_SECONDS", &cfg.BackgroundShellMaxTimeoutSeconds, 1},
	} {
		if v := strings.TrimSpace(os.Getenv(e.name)); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n >= e.min {
				*e.dst = n
			}
		}
	}
	for _, e := range []struct {
		name string
		dst  *bool
	}{
		{"MAJORTOM_BACKGROUND_TASK_ENABLED", &cfg.BackgroundTaskEnabled},
		{"MAJORTOM_BACKGROUND_TASK_ALLOW_FULL_PERMISSION", &cfg.BackgroundTaskAllowFullPermission},
		{"MAJORTOM_BACKGROUND_TASK_QUEUE", &cfg.BackgroundTaskQueue},
		{"MAJORTOM_BACKGROUND_TASK_WORKTREE", &cfg.BackgroundTaskWorktree},
		{"MAJORTOM_BACKGROUND_NOTIFY_ENABLED", &cfg.BackgroundNotifyEnabled},
	} {
		if v := strings.TrimSpace(os.Getenv(e.name)); v != "" {
			switch strings.ToLower(v) {
			case "0", "false", "off", "no":
				*e.dst = false
			case "1", "true", "on", "yes":
				*e.dst = true
			}
		}
	}
}

// normalizeLoaded 校正读入/叠加环境变量后的取值并补齐默认值。
func normalizeLoaded(cfg *Config) {
	clampDefaults(cfg)
	cfg.ReasoningEffort = strings.ToLower(strings.TrimSpace(cfg.ReasoningEffort))
	cfg.PermissionProfile = strings.ToLower(strings.TrimSpace(cfg.PermissionProfile))
	cfg.DefaultPermissionPreset = strings.ToLower(strings.TrimSpace(cfg.DefaultPermissionPreset))
	cfg.PermissionPresets = normalizePermissionPresets(cfg.PermissionPresets)
	switch cfg.ReasoningEffort {
	case "off", "low", "medium", "high", "xhigh":
	default:
		cfg.ReasoningEffort = ""
	}
	if strings.TrimSpace(cfg.ApprovalMode) == "" {
		cfg.ApprovalMode = "manual"
	}
	normalizeProvider(cfg)
	if cfg.Model != "" && cfg.ModelAliases != nil {
		if alias, ok := cfg.ModelAliases[cfg.Model]; ok && alias != "" {
			cfg.Model = alias
		}
	}
	if strings.TrimSpace(cfg.DataDir) == "" {
		cfg.DataDir = DefaultDataDir()
	}
}

// clampDefaults 把越界的数值字段拉回合法范围。
func clampDefaults(cfg *Config) {
	if cfg.MemoryWindow <= 0 {
		cfg.MemoryWindow = defaultMemoryWindow
	}
	if cfg.ReserveTokens <= 0 {
		cfg.ReserveTokens = defaultReserveTokens
	}
	if cfg.CompactRatio <= 0 || cfg.CompactRatio >= 1 {
		cfg.CompactRatio = 0.75
	}
	if cfg.ToolResultSpillRetentionDays <= 0 {
		cfg.ToolResultSpillRetentionDays = 7
	}
	if cfg.BashTimeoutSeconds <= 0 {
		cfg.BashTimeoutSeconds = 120
	}
	if cfg.BashMaxTimeoutSeconds <= 0 {
		cfg.BashMaxTimeoutSeconds = 600
	}
	if cfg.BashMaxTimeoutSeconds < cfg.BashTimeoutSeconds {
		cfg.BashMaxTimeoutSeconds = cfg.BashTimeoutSeconds
	}
	if cfg.LoopGuardRepeats <= 0 {
		cfg.LoopGuardRepeats = 3
	}
	if cfg.LoopGuardPeriod <= 0 {
		cfg.LoopGuardPeriod = 4
	}
	if len(cfg.RepeatReminderThresholds) == 0 {
		cfg.RepeatReminderThresholds = []int{3, 5, 8}
	}
	if len(cfg.RepeatReminderExclude) == 0 {
		cfg.RepeatReminderExclude = []string{"todo", "update_plan"}
	}
	if len(cfg.RepeatReminderRestartAfter) == 0 {
		cfg.RepeatReminderRestartAfter = []string{"job_output", "background_task", "question"}
	}
	if cfg.PermissionClassifierDenyStreak <= 0 {
		cfg.PermissionClassifierDenyStreak = 3
	}
	if cfg.TitleMaxInputBytes <= 0 {
		cfg.TitleMaxInputBytes = 4000
	}
	if cfg.TitleMaxOutputTokens <= 0 {
		cfg.TitleMaxOutputTokens = 64
	}
	if cfg.TitleTimeoutSeconds <= 0 {
		cfg.TitleTimeoutSeconds = 15
	}
	if cfg.PermissionClassifierDenyWindow <= 0 {
		cfg.PermissionClassifierDenyWindow = 10
	}
	if strings.EqualFold(strings.TrimSpace(cfg.PermissionClassifierOnError), "ask") {
		cfg.PermissionClassifierOnError = "ask"
	} else {
		cfg.PermissionClassifierOnError = "deny"
	}
	if cfg.BackgroundTaskMaxConcurrent <= 0 {
		cfg.BackgroundTaskMaxConcurrent = 3
	}
	if cfg.BackgroundTaskMaxConcurrentGlobal <= 0 {
		cfg.BackgroundTaskMaxConcurrentGlobal = 10
	}
	if cfg.BackgroundTaskMaxConcurrentGlobal < cfg.BackgroundTaskMaxConcurrent {
		cfg.BackgroundTaskMaxConcurrentGlobal = cfg.BackgroundTaskMaxConcurrent
	}
	if cfg.BackgroundTaskDefaultTimeoutSeconds <= 0 {
		cfg.BackgroundTaskDefaultTimeoutSeconds = 300
	}
	if cfg.BackgroundTaskMaxTimeoutSeconds <= 0 {
		cfg.BackgroundTaskMaxTimeoutSeconds = 3600
	}
	if cfg.BackgroundTaskMaxTimeoutSeconds < cfg.BackgroundTaskDefaultTimeoutSeconds {
		cfg.BackgroundTaskMaxTimeoutSeconds = cfg.BackgroundTaskDefaultTimeoutSeconds
	}
	if cfg.BackgroundShellTimeoutSeconds <= 0 {
		cfg.BackgroundShellTimeoutSeconds = 600
	}
	if cfg.BackgroundShellMaxTimeoutSeconds <= 0 {
		cfg.BackgroundShellMaxTimeoutSeconds = 3600
	}
	if cfg.BackgroundShellMaxTimeoutSeconds < cfg.BackgroundShellTimeoutSeconds {
		cfg.BackgroundShellMaxTimeoutSeconds = cfg.BackgroundShellTimeoutSeconds
	}
	if cfg.BackgroundTaskMaxSteps <= 0 {
		cfg.BackgroundTaskMaxSteps = 100
	}
	if cfg.BackgroundTaskWaitMaxMs <= 0 {
		cfg.BackgroundTaskWaitMaxMs = 60000
	}
	if cfg.BackgroundTaskMaxOutputChars <= 0 {
		cfg.BackgroundTaskMaxOutputChars = 4000
	}
	if cfg.BackgroundTaskRetentionCount <= 0 {
		cfg.BackgroundTaskRetentionCount = 200
	}
	if cfg.BackgroundTaskRetentionDays <= 0 {
		cfg.BackgroundTaskRetentionDays = 7
	}
}

// normalizeProvider 归一化 provider 与 base_url（含默认地址与网关前缀互转）。
func normalizeProvider(cfg *Config) {
	cfg.Provider = strings.ToLower(strings.TrimSpace(cfg.Provider))
	if cfg.Provider == "" {
		cfg.Provider = "openai"
	}
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if cfg.BaseURL == "" {
		switch cfg.Provider {
		case "anthropic":
			cfg.BaseURL = "https://api.anthropic.com"
		default:
			cfg.BaseURL = "https://api.openai.com/v1"
		}
	}
	cfg.BaseURL = NormalizeProviderURL(cfg.Provider, cfg.BaseURL)
	// max_steps = 0 (or any negative value) disables the per-turn cap; the
	// default of 24 is already applied before decoding when the key is absent.
	if cfg.MaxSteps < 0 {
		cfg.MaxSteps = 0
	}
}

func SampleConfig() string {
	return `# majortom configuration (default path ~/.majortom/config.toml, mode 0600 recommended)
#
# provider: "openai" means an OpenAI-compatible API (OpenAI/DeepSeek/gateways/Ollama, etc.);
#           "anthropic" means the Anthropic Messages API.
provider = "openai"
base_url = "https://api.openai.com/v1"
model = "gpt-4o-mini"
# Do not commit a real key to version control; you can also leave it empty and use env vars:
#   MAJORTOM_API_KEY or OPENAI_API_KEY / ANTHROPIC_API_KEY
api_key = ""
# Maximum model steps per turn (0 = unlimited, default)
max_steps = 0
# Approval mode: manual (default, prompt asks the user) or auto (prompt always denies, for unattended runs)
# approval_mode = "manual"
# Custom approval rules file (YAML/JSON, same id overrides built-in rules; or use MAJORTOM_APPROVAL_RULES)
# approval_rules = "~/.majortom/approval.yaml"
# Ops knowledge and session directory (hosts/ runbooks/ incidents/ corrections/ sessions/)
# data_dir = "~/.majortom"
# Automatic conversation compaction: enabled by default. When context usage reaches compact_ratio * context_window
# the middle of the history is summarized (keeping the opening anchor and recent turns) so long tasks do not fill the context.
auto_compact = true
compact_ratio = 0.75
# Semantic progress judge: enabled by default. Every few tool calls a lightweight LLM reads the
# recent tool calls/results and warns the agent (then stops the turn on a repeat) if it is looping
# without progress. Set loop_judge = false to disable.
loop_judge = true
# Optional separate (cheaper) model for the progress judge; empty uses the main model.
# loop_judge_model = ""
# Permission classifier for auto approval mode / the auto permission profile:
# enabled by default. Prompt commands and writes that auto mode would otherwise
# auto-approve are judged by a lightweight LLM: allow runs automatically, ask
# falls back to manual confirmation, deny blocks the action (fail-closed when
# the classifier is unavailable). Set permission_classifier = false to restore
# the old auto-approve-everything-except-forbidden behavior.
permission_classifier = true
# Optional separate (cheaper) model for the permission classifier; empty uses the main model.
# permission_classifier_model = ""
# Failure policy when the classifier call fails: deny (default, fail-closed) or ask (manual confirmation).
# permission_classifier_on_error = "deny"
# When the classifier returns ask: true (default) blocks and waits for manual confirmation,
# false auto-runs the action and records a flagged_classifier audit entry instead (auto mode
# still hard-denies on the deny verdict and on forbidden policy rules).
# permission_classifier_ask_blocks = true
# Stop the turn after this many classifier denials (consecutive / in the recent window).
# permission_classifier_deny_streak = 3
# permission_classifier_deny_window = 10
# Session title generation: enabled by default. After a turn the deterministic fallback
# (the first user message preview) is written, then a lightweight LLM call upgrades it.
# A manual rename pins the title and is never overwritten; scheduled and subagent
# sessions are skipped. Set title_generation = false to disable.
title_generation = true
# Optional separate (cheaper) model for titles; empty uses the main model.
# title_model = ""
# title_max_input_bytes = 4000
# title_max_output_tokens = 64
# title_timeout_seconds = 15
# Bash foreground timeout (seconds) and the cap for an explicit timeout argument.
# bash_timeout_seconds = 120
# bash_max_timeout_seconds = 600
# Exact tool-call cycle guard: a period repeated this many times trips the guard.
# loop_guard_repeats = 3
# loop_guard_period = 4
# Repeat reminder (advisory, never blocks): the same tool call repeated this many
# times in a row appends a reminder to the model context.
# repeat_reminder_thresholds = [3, 5, 8]
# repeat_reminder_exclude = ["todo", "update_plan"]
# repeat_reminder_restart_after = ["job_output", "background_task", "question"]
# Set true to restore the old behavior where an exact repeat also stops the turn.
# loop_guard_hard_stop = false
# Tool output over the per-result budget (~120KB) is written to a session-private
# file and the model gets a path hint it can read back with Read/Grep.
# tool_result_spill = true
# tool_result_spill_dir = ""            # default: <data_dir>/tool-results
# tool_result_spill_retention_days = 7
# Read-before-write: Write/Edit require this session to have read the file first
# and refuse content that changed since that read.
# fs_observation_policy = true
# Background tasks (docs/adr/0006-async-tasks.md)
# background_task_enabled = true
# background_task_max_concurrent = 3
# background_task_max_concurrent_global = 10
# background_task_default_timeout_seconds = 300
# background_task_max_timeout_seconds = 3600
# background_task_max_steps = 100
# background_task_wait_max_ms = 60000
# background_task_allow_full_permission = false
# background_task_max_output_chars = 4000
# background_task_retention_count = 200
# background_task_retention_days = 7
# background_task_queue = false
# background_task_max_retries = 0
# background_task_worktree = false
# Background Bash shells (Bash run_in_background=true) are terminated automatically after this timeout (seconds);
# an explicit timeout argument on the Bash call may raise it up to the max.
# background_shell_timeout_seconds = 600
# background_shell_max_timeout_seconds = 3600
# background_notify_enabled = true
# History message window and fallback thresholds
# memory_window = 100
# compress_threshold = 0
# Max output tokens per reply (including reasoning tokens); empty or 0 uses the model metadata default.
# Reasoning models may spend the whole output budget on thinking and return an empty body; raise this (e.g. 16384/32768).
# max_tokens = 16384
# reserve_tokens = 16384
# Reasoning effort (off/low/medium/high/xhigh; support varies by model)
# off explicitly sends thinking disabled to the server; when this field is omitted, reasoning gateways
# enable long hidden thinking by default, which can be several times slower; set off explicitly when needed.
# reasoning_effort = ""
# Forward the model's thinking stream to the UI as collapsed thinking_delta events.
# Display-only switch: the reasoning text is still persisted with the message and indexed
# for search. Set show_thinking = false for automated/background sessions that don't show it.
show_thinking = true
# Trust the current project and load project-level .mjt/AGENTS.md / .majortom/rules (or /trust on in the TUI)
# trust_project = false
# Permission profile (readonly/ask/auto/full; empty follows approval_mode)
# permission_profile = ""
# Named permission presets bundle a profile with an approval mode (built-in: readonly / ask / auto / full).
# default_permission_preset = "ask"
# permission_skip_confirmations = false
# [[permission_presets]]
# name = "review"
# profile = "readonly"
# approval_mode = "manual"
# label = "Review"
# description = "Read-only inspection"
# Override permission profile per role / workspace
# [role_permissions]
# ops = "ask"
# [workspace_permissions]
# "/srv/prod" = "readonly"
# Audit log (default <data_dir>/audit.jsonl; set to "off" to disable)
# audit_log = ""
# Tool-chain telemetry (enabled by default, writes <data_dir>/traces/toolchain.jsonl; "off" disables it)
# telemetry = "on"
# Lifecycle hook example:
# [[hooks]]
# name = "guard-rm"
# event = "before_tool"
# command = "python3 ~/.majortom/hooks/guard.py"
# timeout_seconds = 5
# fail_closed = true
# Extension example (cortex-plugin.json package under ~/.majortom/extensions/<name>/ or trusted .mjt/extensions/<name>/):
# [[extensions]]
# name = "builder"
# enabled = true
# timeout_seconds = 15
# approve_tools = ["echo"]   # optional explicit auto-approval; default is manual confirmation
`
}

// fallbackAPIKey 按 provider 读取对应的环境变量 key。
func FallbackAPIKey(provider string) string {
	if provider == "anthropic" {
		return strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY"))
	}
	return strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
}

// NormalizeProviderURL 根据 provider 修正接口地址：
//   - 官方 OpenAI/Anthropic 地址之间切换；
//   - 同一 LLM 网关的 OpenAI 兼容前缀（/llm/v1）与 Anthropic 兼容前缀（/llm/anthropic/v1）互转。
//
// 这样在 /provider 或 /model 选择器切换 provider 时，不会把请求发到网关不存在的路径。
func NormalizeProviderURL(provider, baseURL string) string {
	b := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if b == "" {
		return b
	}
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "anthropic":
		if b == "https://api.openai.com/v1" {
			return "https://api.anthropic.com"
		}
	case "openai", "":
		if b == "https://api.anthropic.com" {
			return "https://api.openai.com/v1"
		}
	}
	u, err := url.Parse(b)
	if err != nil {
		return b
	}
	path := strings.TrimRight(u.Path, "/")
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "anthropic":
		if strings.HasSuffix(path, "/llm/v1") {
			u.Path = strings.TrimSuffix(path, "/v1") + "/anthropic/v1"
			return strings.TrimRight(u.String(), "/")
		}
	case "openai", "":
		if strings.HasSuffix(path, "/llm/anthropic/v1") {
			u.Path = strings.TrimSuffix(path, "/anthropic/v1") + "/v1"
			return strings.TrimRight(u.String(), "/")
		}
	}
	return b
}
