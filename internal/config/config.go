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
	LoopJudge      bool              `toml:"loop_judge"`
	LoopJudgeModel string            `toml:"loop_judge_model,omitempty"` // 空值沿用当前主模型
	APIKeys        []string          `toml:"api_keys,omitempty"`
	ModelAliases   map[string]string `toml:"model_aliases,omitempty"`
	MCP            []MCPServerConfig `toml:"mcp_servers,omitempty"`

	// 项目/全局规则与信任
	TrustProject bool `toml:"trust_project,omitempty"`
	// 模型元数据与推理/上下文控制
	ContextWindow   int           `toml:"context_window,omitempty"`
	MaxTokens       int           `toml:"max_tokens,omitempty"` // 单次回复最大输出 token；<=0 使用模型元数据
	ReserveTokens   int           `toml:"reserve_tokens,omitempty"`
	ReasoningEffort string        `toml:"reasoning_effort,omitempty"`
	Models          []ModelConfig `toml:"models,omitempty"`
	// 权限画像、Hook 与审计
	PermissionProfile    string            `toml:"permission_profile,omitempty"` // readonly / ask / auto / full
	RolePermissions      map[string]string `toml:"role_permissions,omitempty"`
	WorkspacePermissions map[string]string `toml:"workspace_permissions,omitempty"`
	AuditLog             string            `toml:"audit_log,omitempty"`
	Telemetry            string            `toml:"telemetry,omitempty"` // ""/"on" 默认开启；"off" 关闭
	// Language 是界面语言：zh（默认）/ en。
	Language string       `toml:"language,omitempty"`
	Hooks    []HookConfig `toml:"hooks,omitempty"`
}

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
		Provider:          "openai",
		MaxSteps:          0, // unlimited by default; set max_steps > 0 to cap a turn
		ApprovalMode:      "manual",
		MemoryWindow:      defaultMemoryWindow,
		CompressThreshold: 0, // 0 表示按模型真实 context_window - reserve_tokens 自动计算
		ReserveTokens:     defaultReserveTokens,
		AutoCompact:       true,
		CompactRatio:      0.75,
		LoopJudge:         true,
		Language:          DefaultLanguage,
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
}

// normalizeLoaded 校正读入/叠加环境变量后的取值并补齐默认值。
func normalizeLoaded(cfg *Config) {
	clampDefaults(cfg)
	cfg.ReasoningEffort = strings.ToLower(strings.TrimSpace(cfg.ReasoningEffort))
	cfg.PermissionProfile = strings.ToLower(strings.TrimSpace(cfg.PermissionProfile))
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
# Trust the current project and load project-level .mjt/AGENTS.md / .majortom/rules (or /trust on in the TUI)
# trust_project = false
# Permission profile (readonly/ask/auto/full; empty follows approval_mode)
# permission_profile = ""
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
