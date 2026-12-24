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
type Config struct {
	Provider          string `toml:"provider"` // openai（OpenAI 兼容接口）或 anthropic
	BaseURL           string `toml:"base_url"`
	APIKey            string `toml:"api_key"`
	Model             string `toml:"model"`
	MaxSteps          int    `toml:"max_steps"` // <= 0 表示单轮不限步数（默认）
	DataDir           string `toml:"data_dir"`
	ApprovalMode      string `toml:"approval_mode"`
	MemoryWindow      int    `toml:"memory_window"`
	CompressThreshold int    `toml:"compress_threshold"`
	// AutoCompact 默认开启：上下文占用达到 CompactRatio * context_window 时
	// 自动合并/压缩历史（中段生成摘要，保留头部锚点与最近尾部）。
	AutoCompact  bool              `toml:"auto_compact"`
	CompactRatio float64           `toml:"compact_ratio"`
	APIKeys      []string          `toml:"api_keys"`
	ModelAliases map[string]string `toml:"model_aliases"`
	MCP          []MCPServerConfig `toml:"mcp_servers"`

	// 项目/全局规则与信任
	TrustProject bool `toml:"trust_project"`
	// 模型元数据与推理/上下文控制
	ContextWindow   int           `toml:"context_window"`
	MaxTokens       int           `toml:"max_tokens"` // 单次回复最大输出 token；<=0 使用模型元数据
	ReserveTokens   int           `toml:"reserve_tokens"`
	ReasoningEffort string        `toml:"reasoning_effort"`
	Models          []ModelConfig `toml:"models"`
	// 权限画像、Hook 与审计
	PermissionProfile    string            `toml:"permission_profile"` // readonly / ask / auto / full
	RolePermissions      map[string]string `toml:"role_permissions"`
	WorkspacePermissions map[string]string `toml:"workspace_permissions"`
	AuditLog             string            `toml:"audit_log"`
	Telemetry            string            `toml:"telemetry"` // ""/"on" 默认开启；"off" 关闭
	Hooks                []HookConfig      `toml:"hooks"`
}

// MCPServerConfig 定义一个 MCP stdio 服务。
type MCPServerConfig struct {
	Name    string   `toml:"name"`
	Command string   `toml:"command"`
	Args    []string `toml:"args"`
}

// HookConfig 定义一个生命周期 Hook（通过 shell 命令执行，stdin/stdout 为 JSON）。
type HookConfig struct {
	Name           string `toml:"name"`
	Event          string `toml:"event"` // before_tool / after_tool / before_approval / session_start / session_end
	Command        string `toml:"command"`
	TimeoutSeconds int    `toml:"timeout_seconds"`
	FailClosed     bool   `toml:"fail_closed"`
}

// ModelConfig 是 config.toml 中自定义模型元数据。
type ModelConfig struct {
	Provider      string  `toml:"provider"`
	Model         string  `toml:"model"`
	ContextWindow int     `toml:"context_window"`
	MaxOutput     int     `toml:"max_output"`
	Reasoning     bool    `toml:"reasoning"`
	InputPrice    float64 `toml:"input_price"`  // USD / 1M tokens
	OutputPrice   float64 `toml:"output_price"` // USD / 1M tokens
}

const (
	defaultMemoryWindow  = 100
	defaultReserveTokens = 16384
)

func defaultConfigDir() string {
	return MajortomHome()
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

// LoadConfig 读取配置文件（不存在时用默认值），再叠加环境变量覆盖。
func LoadConfig(path string) (Config, error) {
	cfg := Config{
		Provider:          "openai",
		MaxSteps:          0, // unlimited by default; set max_steps > 0 to cap a turn
		ApprovalMode:      "manual",
		MemoryWindow:      defaultMemoryWindow,
		CompressThreshold: 0, // 0 表示按模型真实 context_window - reserve_tokens 自动计算
		ReserveTokens:     defaultReserveTokens,
		AutoCompact:       true,
		CompactRatio:      0.75,
	}
	if strings.TrimSpace(path) == "" {
		path = DefaultConfigPath()
	}
	if _, err := os.Stat(path); err == nil {
		if _, err := toml.DecodeFile(path, &cfg); err != nil {
			return cfg, fmt.Errorf("解析配置文件 %s 失败: %w", path, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return cfg, fmt.Errorf("读取配置文件 %s 失败: %w", path, err)
	}

	// 环境变量覆盖（非空生效）：MAJORTOM_*。
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_PROVIDER")); v != "" {
		cfg.Provider = v
	}
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_BASE_URL")); v != "" {
		cfg.BaseURL = v
	}
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_API_KEY")); v != "" {
		cfg.APIKey = v
	}
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_MODEL")); v != "" {
		cfg.Model = v
	}
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_DATA_DIR")); v != "" {
		cfg.DataDir = v
	}
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_MAX_STEPS")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			cfg.MaxSteps = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_APPROVAL_MODE")); v != "" {
		cfg.ApprovalMode = strings.ToLower(v)
	}
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_MEMORY_WINDOW")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.MemoryWindow = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_COMPRESS_THRESHOLD")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.CompressThreshold = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("MAJORTOM_MAX_TOKENS")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.MaxTokens = n
		}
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
	if cfg.MemoryWindow <= 0 {
		cfg.MemoryWindow = defaultMemoryWindow
	}
	if cfg.ReserveTokens <= 0 {
		cfg.ReserveTokens = defaultReserveTokens
	}
	if cfg.CompactRatio <= 0 || cfg.CompactRatio >= 1 {
		cfg.CompactRatio = 0.75
	}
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
	if cfg.Model != "" && cfg.ModelAliases != nil {
		if alias, ok := cfg.ModelAliases[cfg.Model]; ok && alias != "" {
			cfg.Model = alias
		}
	}
	if strings.TrimSpace(cfg.DataDir) == "" {
		cfg.DataDir = DefaultDataDir()
	}
	return cfg, nil
}

func SampleConfig() string {
	return `# majortom 配置（默认路径 ~/.majortom/config.toml，权限建议 0600）
#
# provider: "openai" 表示 OpenAI 兼容接口（OpenAI/DeepSeek/中转网关/Ollama 等）；
#           "anthropic" 表示 Anthropic Messages API。
provider = "openai"
base_url = "https://api.openai.com/v1"
model = "gpt-4o-mini"
# 不要把真实 key 提交到版本库；也可以留空，改用环境变量：
#   MAJORTOM_API_KEY 或 OPENAI_API_KEY / ANTHROPIC_API_KEY
api_key = ""
# 单轮对话最多模型调用步数（0 = 不限制，默认）
max_steps = 0
# 审批模式: manual（默认，prompt 询问用户）或 auto（prompt 一律拒绝，适合无人值守）
# approval_mode = "manual"
# 自定义审批规则文件（YAML/JSON，同 id 覆盖内置规则；也可用 MAJORTOM_APPROVAL_RULES）
# approval_rules = "~/.majortom/approval.yaml"
# 运维经验与会话目录（hosts/ runbooks/ incidents/ corrections/ sessions/）
# data_dir = "~/.majortom"
# 对话记忆自动合并/压缩：默认开启。上下文占用达到 compact_ratio * context_window 时
# 自动把历史中段压缩为摘要（保留开头锚点与最近对话），避免长任务顶满上下文。
auto_compact = true
compact_ratio = 0.75
# 历史消息条数窗口与兜底阈值
# memory_window = 100
# compress_threshold = 0
# 单次回复最大输出 token（含推理模型的思考过程）；留空或 0 使用模型元数据默认值。
# 推理模型在思考上可能耗尽输出预算并返回空正文，遇到时可调大此值（如 16384/32768）。
# max_tokens = 16384
# reserve_tokens = 16384
# 推理强度（可选 off/low/medium/high/xhigh，不同模型支持不同）
# reasoning_effort = ""
# 信任当前项目并加载项目级 AGENTS.md / .majortom/rules（也可在 TUI 里 /trust on）
# trust_project = false
# 权限画像（可选 readonly/ask/auto/full；留空跟随 approval_mode）
# permission_profile = ""
# 按角色/工作区覆盖权限画像
# [role_permissions]
# ops = "ask"
# [workspace_permissions]
# "/srv/prod" = "readonly"
# 审计日志（默认 <data_dir>/audit.jsonl；设为 "off" 关闭）
# audit_log = ""
# 工具调用链埋点（默认开启，写入 <data_dir>/traces/toolchain.jsonl；"off" 关闭）
# telemetry = "on"
# 生命周期 Hook 示例：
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
