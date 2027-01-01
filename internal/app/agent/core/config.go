package core

import (
	"strings"

	cortexconfig "github.com/xichan96/cortex/session/config"

	"github.com/xichan96/majortom/internal/app/agent/adapters/instructions"
	"github.com/xichan96/majortom/internal/config"
)

type (
	Config          = config.Config
	ModelConfig     = config.ModelConfig
	MCPServerConfig = config.MCPServerConfig
	HookConfig      = config.HookConfig
)

// Entry points that bridge to the majortom config (thin wrappers; the config itself lives in internal/config).
func DefaultConfigPath() string              { return config.DefaultConfigPath() }
func DefaultDataDir() string                 { return config.DefaultDataDir() }
func LoadConfig(path string) (Config, error) { return config.LoadConfig(path) }
func MajortomHome() string                   { return config.MajortomHome() }
func EnsureMajortomHome() error              { return config.EnsureMajortomHome() }
func SampleConfig() string                   { return config.SampleConfig() }
func FallbackAPIKey(provider string) string  { return config.FallbackAPIKey(provider) }

// GlobalRulesPath returns the global rules file edited from the settings UI.
func GlobalRulesPath() string { return instructions.GlobalRulesPath() }

// SaveGlobalRules writes the global rules file (empty content clears it).
func SaveGlobalRules(text string) error { return instructions.SaveGlobalRules(text) }
func NormalizeProviderURL(provider, baseURL string) string {
	return config.NormalizeProviderURL(provider, baseURL)
}

// defaultToolParallelism bounds concurrent read-only tool execution.
const defaultToolParallelism = 10

// sessionOutputBufferSize is the capacity of a session's output event channel.
// cortex defaults to 10 and emit drops events once the channel stays full, so a
// streaming turn that forwards thinking deltas needs a much larger buffer.
const sessionOutputBufferSize = 256

var (
	builtinToolNames = []string{
		"Read", "Write", "Edit", "Bash", "Glob", "Grep",
		"question", "job_output", "job_kill", "WebFetch", "WebSearch",
		"todo", "skill", "mcp_client",
	}
	hostToolNames = []string{
		"memory", "update_plan", "get_time", "delegate_to_agent", "schedule_task", "background_task",
	}
)

func providerBaseURL(provider, baseURL string) string {
	b := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.EqualFold(provider, "anthropic") {
		// cortex's anthropic provider appends /v1/messages itself.
		b = strings.TrimSuffix(b, "/v1")
	}
	return strings.TrimRight(b, "/")
}

func providerAPIKey(cfg config.Config) string {
	key := strings.TrimSpace(cfg.APIKey)
	if key == "" && len(cfg.APIKeys) > 0 {
		key = strings.TrimSpace(cfg.APIKeys[0])
	}
	if key == "" {
		// cortex's built-in provider constructors require a non-empty key; local compatible endpoints may not need one.
		key = "local-no-key"
	}
	return key
}

func providerName(cfg config.Config) string {
	if strings.EqualFold(strings.TrimSpace(cfg.Provider), "anthropic") {
		return "anthropic"
	}
	return "openai"
}

// lightweightLLMConfig builds the cortex provider config for the small
// auxiliary LLM calls (permission classifier, progress judge).
//
// Thinking is explicitly disabled: gateways fronting reasoning models default
// to hidden thinking when the thinking field is absent, which eats the small
// MaxTokens budget and leaves an empty or truncated reply (no closing JSON
// brace), so the call fails to parse.
func lightweightLLMConfig(cfg config.Config, model string, maxTokens int) *cortexconfig.Config {
	provider := providerName(cfg)
	ccfg := cortexconfig.DefaultConfig()
	ccfg.DefaultModel = model
	ccfg.DefaultProvider = provider
	ccfg.Provider = cortexconfig.ProviderConfig{
		Type:    provider,
		APIKey:  providerAPIKey(cfg),
		BaseURL: providerBaseURL(provider, cfg.BaseURL),
	}
	ccfg.MaxTokens = maxTokens
	ccfg.Temperature = 0.01
	ccfg.ThinkingLevel = "off"
	return ccfg
}
