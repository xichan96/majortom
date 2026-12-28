package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/xichan96/majortom/internal/appdto"
)

// envEmpty reports whether all of these environment variables are empty (used to keep old and new names compatible).
func envEmpty(keys ...string) bool {
	for _, k := range keys {
		if strings.TrimSpace(os.Getenv(k)) != "" {
			return false
		}
	}
	return true
}

const (
	defaultContextWindow = 128000
	// defaultMaxOutputTokens is the per-response output cap for unknown models. 16384 is used
	// (matching the default for custom models): reasoning tokens also count against this budget, and the old value
	// 4096 often truncated long thinking before any body text was emitted (showing up as an "empty reply"). Known models or
	// max_tokens / [[models]] max_output in config.toml override this default.
	defaultMaxOutputTokens = 16384
	defaultReserveTokens   = 16384
)

// ModelInfo holds the resolved model capabilities and pricing.
type ModelInfo struct {
	Provider      string  `json:"provider"`
	ID            string  `json:"id"`
	ContextWindow int     `json:"context_window"`
	MaxOutput     int     `json:"max_output"`
	Reasoning     bool    `json:"reasoning"`
	InputPrice    float64 `json:"input_price,omitempty"`
	OutputPrice   float64 `json:"output_price,omitempty"`
	Source        string  `json:"source,omitempty"`
}

func modelMatch(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// ResolveModelInfo merges custom model config ([[models]]), global overrides, and defaults.
// No hardcoded model catalog: capabilities and pricing come from config or the provider's dynamic /models list.
func ResolveModelInfo(cfg Config, provider, model string) ModelInfo {
	provider = strings.ToLower(strings.TrimSpace(provider))
	model = strings.TrimSpace(model)
	info := ModelInfo{Provider: provider, ID: model, ContextWindow: defaultContextWindow, MaxOutput: defaultMaxOutputTokens, Source: "default"}
	for _, custom := range cfg.Models {
		cp := strings.ToLower(strings.TrimSpace(custom.Provider))
		if strings.TrimSpace(custom.Model) == "" {
			continue
		}
		if (cp == "" || cp == provider) && modelMatch(custom.Model, model) {
			if custom.ContextWindow > 0 {
				info.ContextWindow = custom.ContextWindow
			}
			if custom.MaxOutput > 0 {
				info.MaxOutput = custom.MaxOutput
			}
			if custom.Reasoning {
				info.Reasoning = true
			}
			if custom.InputPrice > 0 {
				info.InputPrice = custom.InputPrice
			}
			if custom.OutputPrice > 0 {
				info.OutputPrice = custom.OutputPrice
			}
			if cp != "" {
				info.Provider = cp
			}
			info.Source = "custom"
		}
	}
	if cfg.ContextWindow > 0 {
		info.ContextWindow = cfg.ContextWindow
		info.Source = "config"
	}
	if cfg.MaxTokens > 0 {
		info.MaxOutput = cfg.MaxTokens
		info.Source = "config"
	}
	return info
}

// ListModels returns the selectable models: configured [[models]], model_aliases, the current model,
// and models discovered dynamically from the provider's models endpoint (no hardcoded model list).
func ListModels(cfg Config) []ModelInfo {
	seen := map[string]bool{}
	var out []ModelInfo
	add := func(m ModelInfo) {
		m.Provider = strings.ToLower(strings.TrimSpace(m.Provider))
		m.ID = strings.TrimSpace(m.ID)
		if m.ID == "" {
			return
		}
		key := m.Provider + "|" + strings.ToLower(m.ID)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, m)
	}
	for _, c := range cfg.Models {
		provider := strings.ToLower(strings.TrimSpace(c.Provider))
		if provider == "" {
			provider = cfg.Provider
		}
		m := ResolveModelInfo(cfg, provider, c.Model)
		m.Source = "custom"
		add(m)
	}
	aliases := make([]string, 0, len(cfg.ModelAliases))
	for k := range cfg.ModelAliases {
		aliases = append(aliases, k)
	}
	sort.Strings(aliases)
	for _, alias := range aliases {
		target := strings.TrimSpace(cfg.ModelAliases[alias])
		if target == "" {
			continue
		}
		provider := cfg.Provider
		id := target
		if parts := strings.SplitN(target, "/", 2); len(parts) == 2 {
			provider, id = parts[0], parts[1]
		}
		m := ResolveModelInfo(cfg, provider, id)
		m.Source = "alias"
		add(m)
	}
	if strings.TrimSpace(cfg.Model) != "" {
		m := ResolveModelInfo(cfg, cfg.Provider, cfg.Model)
		m.Source = "current"
		add(m)
	}
	for _, id := range DiscoverProviderModels(cfg) {
		m := ResolveModelInfo(cfg, cfg.Provider, id)
		m.Source = "provider"
		add(m)
	}
	return out
}

type modelCatalogCacheEntry struct {
	ids     []string
	expires time.Time
}

var (
	modelCatalogMu    sync.Mutex
	modelCatalogCache = map[string]modelCatalogCacheEntry{}
)

// DiscoverProviderModels queries the configured provider's models endpoint and
// returns model IDs. Results are cached briefly; failures degrade to nil so
// /model still works offline with configured/current models.
func DiscoverProviderModels(cfg Config) []string {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		return nil
	}
	key := cfg.APIKey
	if strings.TrimSpace(key) == "" && len(cfg.APIKeys) > 0 {
		key = strings.TrimSpace(cfg.APIKeys[0])
	}
	cacheKey := strings.ToLower(strings.TrimSpace(cfg.Provider)) + "|" + base + "|" + key
	modelCatalogMu.Lock()
	if entry, ok := modelCatalogCache[cacheKey]; ok && time.Now().Before(entry.expires) {
		modelCatalogMu.Unlock()
		return append([]string(nil), entry.ids...)
	}
	modelCatalogMu.Unlock()

	ids := fetchProviderModels(cfg.Provider, base, key)
	if len(ids) == 0 {
		return nil
	}
	modelCatalogMu.Lock()
	modelCatalogCache[cacheKey] = modelCatalogCacheEntry{ids: append([]string(nil), ids...), expires: time.Now().Add(time.Minute)}
	modelCatalogMu.Unlock()
	return ids
}

func fetchProviderModels(provider, base, key string) []string {
	type target struct {
		url     string
		headers map[string]string
	}
	provider = strings.ToLower(strings.TrimSpace(provider))
	var targets []target
	openaiHeaders := map[string]string{}
	if key != "" {
		openaiHeaders["Authorization"] = "Bearer " + key
	}
	if provider == "anthropic" {
		anthHeaders := map[string]string{"anthropic-version": "2023-06-01"}
		if key != "" {
			anthHeaders["x-api-key"] = key
		}
		if strings.HasSuffix(base, "/v1") {
			targets = append(targets, target{url: base + "/models", headers: anthHeaders})
		} else {
			targets = append(targets, target{url: base + "/v1/models", headers: anthHeaders})
		}
		// OpenAI-compatible gateways expose /llm/v1/models while the Anthropic
		// prefix is /llm/anthropic/v1; fall back to the sibling OpenAI path.
		if strings.Contains(base, "/anthropic/v1") {
			openaiBase := strings.Replace(base, "/anthropic/v1", "/v1", 1)
			targets = append(targets, target{url: openaiBase + "/models", headers: openaiHeaders})
		}
	} else {
		targets = append(targets, target{url: base + "/models", headers: openaiHeaders})
		if !strings.HasSuffix(base, "/v1") {
			targets = append(targets, target{url: base + "/v1/models", headers: openaiHeaders})
		}
	}
	client := &http.Client{Timeout: 3 * time.Second}
	for _, t := range targets {
		req, err := http.NewRequest(http.MethodGet, t.url, nil)
		if err != nil {
			continue
		}
		for k, v := range t.headers {
			req.Header.Set(k, v)
		}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		if readErr != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
			continue
		}
		var payload struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if json.Unmarshal(body, &payload) != nil {
			continue
		}
		ids := make([]string, 0, len(payload.Data))
		for _, item := range payload.Data {
			if id := strings.TrimSpace(item.ID); id != "" {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			return ids
		}
	}
	return nil
}

// ModelInfo returns the capabilities and pricing of the current model.
func (rt *Runtime) ModelInfo() ModelInfo {
	return ResolveModelInfo(rt.Config, rt.Config.Provider, rt.Config.Model)
}

// ContextWindow returns the real context window of the current model.
func (rt *Runtime) ContextWindow() int {
	info := rt.ModelInfo()
	if info.ContextWindow <= 0 {
		return defaultContextWindow
	}
	return info.ContextWindow
}

func (rt *Runtime) applyModelMeta() {
	info := rt.ModelInfo()
	if rt.Agent != nil {
		rt.Agent.ContextWindow = info.ContextWindow
		rt.Agent.MaxOutput = info.MaxOutput
		rt.Agent.InputPrice = info.InputPrice
		rt.Agent.OutputPrice = info.OutputPrice
		if rt.Agent.usage != nil {
			rt.Agent.usage.SetPrice(info.InputPrice, info.OutputPrice)
		}
	}
}

// SetModel switches the model while keeping the provider unchanged.
func (rt *Runtime) SetModel(model string) error {
	model = strings.TrimSpace(model)
	if model == "" {
		return errors.New("model name must not be empty")
	}
	old := rt.Config.Model
	rt.Config.Model = model
	if rt.factoryReady() {
		if err := rt.rebuildFactory(); err != nil {
			rt.Config.Model = old
			return err
		}
	}
	rt.applyModelMeta()
	return nil
}

// SetProvider switches the model API provider (optionally switching the model too).
func (rt *Runtime) SetProvider(provider, model string) error {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider != "openai" && provider != "anthropic" {
		return fmt.Errorf("unsupported provider %q (openai / anthropic are supported)", provider)
	}
	oldCfg := rt.Config
	oldFallback := FallbackAPIKey(oldCfg.Provider)
	rt.Config.Provider = provider
	rt.Config.BaseURL = NormalizeProviderURL(provider, rt.Config.BaseURL)
	if strings.TrimSpace(model) != "" {
		rt.Config.Model = strings.TrimSpace(model)
	}
	if envEmpty("MAJORTOM_API_KEY") && rt.Config.APIKey == oldFallback {
		rt.Config.APIKey = FallbackAPIKey(provider)
	}
	if rt.factoryReady() {
		if err := rt.rebuildFactory(); err != nil {
			rt.Config = oldCfg
			return err
		}
	}
	rt.applyModelMeta()
	return nil
}

// SetAPIKey sets the model API key for the current provider and applies it to the next turn.
func (rt *Runtime) SetAPIKey(key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return errors.New("api key must not be empty")
	}
	old := rt.Config.APIKey
	rt.Config.APIKey = key
	if rt.factoryReady() {
		if err := rt.rebuildFactory(); err != nil {
			rt.Config.APIKey = old
			return err
		}
	}
	return nil
}

// SetBaseURL sets the provider endpoint URL and applies it to the next turn.
func (rt *Runtime) SetBaseURL(u string) error {
	u = strings.TrimRight(strings.TrimSpace(u), "/")
	if u == "" {
		return errors.New("base URL must not be empty")
	}
	old := rt.Config.BaseURL
	rt.Config.BaseURL = NormalizeProviderURL(rt.Config.Provider, u)
	if rt.factoryReady() {
		if err := rt.rebuildFactory(); err != nil {
			rt.Config.BaseURL = old
			return err
		}
	}
	return nil
}

// SaveSettings persists the update into config.toml and reloads this runtime's configuration.
func (rt *Runtime) SaveSettings(up appdto.SettingsUpdate) (appdto.SettingsApplyResult, error) {
	return rt.saveSettings(up)
}

// SetReasoningEffort sets the reasoning effort (off/low/medium/high/xhigh).
func (rt *Runtime) SetReasoningEffort(effort string) error {
	effort = strings.ToLower(strings.TrimSpace(effort))
	switch effort {
	case "", "off", "low", "medium", "high", "xhigh":
	default:
		return fmt.Errorf("unknown reasoning effort %q (expected off / low / medium / high / xhigh)", effort)
	}
	old := rt.Config.ReasoningEffort
	rt.Config.ReasoningEffort = effort
	if rt.factoryReady() {
		if err := rt.rebuildFactory(); err != nil {
			rt.Config.ReasoningEffort = old
			return err
		}
	}
	return nil
}

// ModelSummary returns the /model summary of the current model.
func (rt *Runtime) ModelSummary() string {
	info := rt.ModelInfo()
	var b strings.Builder
	fmt.Fprintf(&b, "current model: %s / %s\n", rt.Config.Provider, rt.Config.Model)
	fmt.Fprintf(&b, "context window: %d tokens, max_output: %d, reserve: %d\n", info.ContextWindow, info.MaxOutput, rt.Config.ReserveTokens)
	if info.Reasoning {
		effort := rt.Config.ReasoningEffort
		if effort == "" {
			effort = "off"
		}
		fmt.Fprintf(&b, "reasoning: supported, current reasoning_effort=%s\n", effort)
	}
	if info.InputPrice > 0 || info.OutputPrice > 0 {
		fmt.Fprintf(&b, "pricing: input $%.4g / 1M, output $%.4g / 1M\n", info.InputPrice, info.OutputPrice)
	} else {
		b.WriteString("pricing: not configured (set input_price/output_price in [[models]] of config.toml)\n")
	}
	b.WriteString("usage: /model opens the picker, or /model <model>, /model <provider> <model>; /reasoning [off|low|medium|high|xhigh]")
	return b.String()
}

// ReasoningCommand handles the /reasoning [off|low|medium|high|xhigh] command.
func (rt *Runtime) ReasoningCommand(rest string) string {
	rest = strings.ToLower(strings.TrimSpace(rest))
	info := rt.ModelInfo()
	if rest == "" {
		cur := rt.Config.ReasoningEffort
		if cur == "" {
			cur = "off"
		}
		support := "no"
		if info.Reasoning {
			support = "yes"
		}
		return fmt.Sprintf("current reasoning_effort: %s (model supports reasoning: %s)\nusage: /reasoning off|low|medium|high|xhigh", cur, support)
	}
	if err := rt.SetReasoningEffort(rest); err != nil {
		return "error: " + err.Error()
	}
	if rest == "" || rest == "off" {
		return "Reasoning effort disabled (reasoning_effort=off)."
	}
	return "Reasoning effort switched to: " + rest
}

// ApplyModelMeta syncs the current model metadata to the Agent (called by the entry point / runtime assembly).
func (rt *Runtime) ApplyModelMeta() { rt.applyModelMeta() }
