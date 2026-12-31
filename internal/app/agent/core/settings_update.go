package core

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/xichan96/majortom/internal/appdto"
	"github.com/xichan96/majortom/internal/config"
)

// settingsMerger applies a settings draft onto a config and records which keys changed.
type settingsMerger struct {
	cfg     *config.Config
	changed []string
}

func (m *settingsMerger) mark(key string) { m.changed = append(m.changed, key) }

// applySettingsUpdate merges the non-nil fields of up into cfg and returns the keys that changed.
// It validates the values so a bad draft never reaches config.toml.
func applySettingsUpdate(cfg *config.Config, up appdto.SettingsUpdate) ([]string, error) {
	m := &settingsMerger{cfg: cfg}
	steps := []func(appdto.SettingsUpdate) error{
		m.applyConnection, m.applyAPIKey, m.applyModelAndReasoning,
		m.applyNumericLimits, m.applyCompact, m.applyModels, m.applyModelAliases,
		m.applyApproval, m.applyPermissions, m.applyMCP, m.applyHooks, m.applyToggles, m.applyLanguage,
	}
	for _, step := range steps {
		if err := step(up); err != nil {
			return nil, err
		}
	}
	if cfg.BaseURL != "" {
		cfg.BaseURL = config.NormalizeProviderURL(cfg.Provider, cfg.BaseURL)
	}
	return m.changed, nil
}

func (m *settingsMerger) applyConnection(up appdto.SettingsUpdate) error {
	if up.Provider != nil {
		p := strings.ToLower(strings.TrimSpace(*up.Provider))
		if p != "openai" && p != "anthropic" {
			return fmt.Errorf("unsupported provider %q (openai / anthropic are supported)", *up.Provider)
		}
		if m.cfg.Provider != p {
			m.cfg.Provider = p
			m.mark("provider")
		}
	}
	if up.BaseURL != nil {
		if b := strings.TrimRight(strings.TrimSpace(*up.BaseURL), "/"); m.cfg.BaseURL != b {
			m.cfg.BaseURL = b
			m.mark("base_url")
		}
	}
	return nil
}

func (m *settingsMerger) applyAPIKey(up appdto.SettingsUpdate) error {
	if up.ClearAPIKey {
		if m.cfg.APIKey != "" {
			m.cfg.APIKey = ""
			m.mark("api_key")
		}
		return nil
	}
	if up.APIKey != nil {
		if k := strings.TrimSpace(*up.APIKey); k != "" && k != m.cfg.APIKey {
			m.cfg.APIKey = k
			m.mark("api_key")
		}
	}
	return nil
}

func (m *settingsMerger) applyModelAndReasoning(up appdto.SettingsUpdate) error {
	if up.Model != nil {
		model := strings.TrimSpace(*up.Model)
		if model == "" {
			return fmt.Errorf("model cannot be empty")
		}
		if m.cfg.Model != model {
			m.cfg.Model = model
			m.mark("model")
		}
	}
	if up.ReasoningEffort != nil {
		e := strings.ToLower(strings.TrimSpace(*up.ReasoningEffort))
		switch e {
		case "", "off", "low", "medium", "high", "xhigh":
		default:
			return fmt.Errorf("unsupported reasoning_effort %q (off / low / medium / high / xhigh)", *up.ReasoningEffort)
		}
		if m.cfg.ReasoningEffort != e {
			m.cfg.ReasoningEffort = e
			m.mark("reasoning_effort")
		}
	}
	if up.ShowThinking != nil && m.cfg.ShowThinking != *up.ShowThinking {
		m.cfg.ShowThinking = *up.ShowThinking
		m.mark("show_thinking")
	}
	return nil
}

// intSetting applies an optional int field, rejecting values below min.
func intSetting(m *settingsMerger, key string, v *int, dst *int, min int) error {
	if v == nil {
		return nil
	}
	if *v < min {
		return fmt.Errorf("%s cannot be less than %d (got %d)", key, min, *v)
	}
	if *dst != *v {
		*dst = *v
		m.mark(key)
	}
	return nil
}

func (m *settingsMerger) applyNumericLimits(up appdto.SettingsUpdate) error {
	cfg := m.cfg
	for _, f := range []struct {
		key string
		v   *int
		dst *int
		min int
	}{
		{"context_window", up.ContextWindow, &cfg.ContextWindow, 0},
		{"max_tokens", up.MaxTokens, &cfg.MaxTokens, 0},
		{"reserve_tokens", up.ReserveTokens, &cfg.ReserveTokens, 1},
		{"max_steps", up.MaxSteps, &cfg.MaxSteps, 0},
		{"memory_window", up.MemoryWindow, &cfg.MemoryWindow, 1},
		{"compress_threshold", up.CompressThreshold, &cfg.CompressThreshold, 0},
	} {
		if err := intSetting(m, f.key, f.v, f.dst, f.min); err != nil {
			return err
		}
	}
	return nil
}

func (m *settingsMerger) applyCompact(up appdto.SettingsUpdate) error {
	if up.AutoCompact != nil && m.cfg.AutoCompact != *up.AutoCompact {
		m.cfg.AutoCompact = *up.AutoCompact
		m.mark("auto_compact")
	}
	if up.CompactRatio != nil {
		r := *up.CompactRatio
		if r <= 0 || r >= 1 {
			return fmt.Errorf("compact_ratio must be between 0 and 1 (got %v)", r)
		}
		if m.cfg.CompactRatio != r {
			m.cfg.CompactRatio = r
			m.mark("compact_ratio")
		}
	}
	return nil
}

func (m *settingsMerger) applyModels(up appdto.SettingsUpdate) error {
	if up.Models == nil {
		return nil
	}
	models := make([]config.ModelConfig, 0, len(*up.Models))
	for i, mc := range *up.Models {
		mc.Provider = strings.ToLower(strings.TrimSpace(mc.Provider))
		mc.Model = strings.TrimSpace(mc.Model)
		if isEmptyModelRow(mc) {
			continue // empty row from the editor: drop it
		}
		if mc.Model == "" {
			return fmt.Errorf("custom model row %d is missing model", i+1)
		}
		if mc.ContextWindow < 0 || mc.MaxOutput < 0 || mc.InputPrice < 0 || mc.OutputPrice < 0 {
			return fmt.Errorf("custom model row %d cannot contain negative numbers", i+1)
		}
		models = append(models, mc)
	}
	if !slices.Equal(m.cfg.Models, models) {
		m.cfg.Models = models
		m.mark("models")
	}
	return nil
}

func isEmptyModelRow(mc config.ModelConfig) bool {
	return mc.Provider == "" && mc.Model == "" && mc.ContextWindow == 0 && mc.MaxOutput == 0 &&
		!mc.Reasoning && mc.InputPrice == 0 && mc.OutputPrice == 0
}

func (m *settingsMerger) applyModelAliases(up appdto.SettingsUpdate) error {
	if up.ModelAliases == nil {
		return nil
	}
	aliases := map[string]string{}
	for k, v := range *up.ModelAliases {
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if k == "" || v == "" {
			continue
		}
		aliases[k] = v
	}
	if !maps.Equal(m.cfg.ModelAliases, aliases) {
		m.cfg.ModelAliases = aliases
		m.mark("model_aliases")
	}
	return nil
}

func (m *settingsMerger) applyApproval(up appdto.SettingsUpdate) error {
	if up.ApprovalMode != nil {
		mode := strings.ToLower(strings.TrimSpace(*up.ApprovalMode))
		if mode != "manual" && mode != "auto" {
			return fmt.Errorf("unsupported approval_mode %q (manual / auto)", *up.ApprovalMode)
		}
		if m.cfg.ApprovalMode != mode {
			m.cfg.ApprovalMode = mode
			m.mark("approval_mode")
		}
	}
	if up.PermissionProfile != nil {
		p := normalizePermissionProfile(*up.PermissionProfile)
		if strings.TrimSpace(*up.PermissionProfile) != "" && p == "" {
			return fmt.Errorf("unsupported permission_profile %q (readonly / ask / auto / full)", *up.PermissionProfile)
		}
		if m.cfg.PermissionProfile != p {
			m.cfg.PermissionProfile = p
			m.mark("permission_profile")
		}
	}
	if up.PermissionSkipConfirmations != nil && m.cfg.PermissionSkipConfirmations != *up.PermissionSkipConfirmations {
		m.cfg.PermissionSkipConfirmations = *up.PermissionSkipConfirmations
		m.mark("permission_skip_confirmations")
	}
	if up.PermissionPresets != nil {
		presets, err := normalizePresetRows(*up.PermissionPresets)
		if err != nil {
			return err
		}
		if !slices.Equal(m.cfg.PermissionPresets, presets) {
			m.cfg.PermissionPresets = presets
			m.mark("permission_presets")
		}
	}
	if up.DefaultPermissionPreset != nil {
		name := strings.ToLower(strings.TrimSpace(*up.DefaultPermissionPreset))
		if name != "" && !knownPresetName(m.cfg, name) {
			return fmt.Errorf("unknown default_permission_preset %q", *up.DefaultPermissionPreset)
		}
		if m.cfg.DefaultPermissionPreset != name {
			m.cfg.DefaultPermissionPreset = name
			m.mark("default_permission_preset")
		}
	}
	return nil
}

// normalizePresetRows trims and validates the preset editor rows; a row with no name and no
// profile is an empty editor row and is dropped.
func normalizePresetRows(in []config.PermissionPreset) ([]config.PermissionPreset, error) {
	out := make([]config.PermissionPreset, 0, len(in))
	seen := map[string]bool{}
	for i, p := range in {
		p.Name = strings.ToLower(strings.TrimSpace(p.Name))
		p.Profile = normalizePermissionProfile(p.Profile)
		p.ApprovalMode = strings.ToLower(strings.TrimSpace(p.ApprovalMode))
		p.Label = strings.TrimSpace(p.Label)
		p.Description = strings.TrimSpace(p.Description)
		if p.Name == "" && p.Profile == "" {
			continue // empty row from the editor: drop it
		}
		if p.Name == "" {
			return nil, fmt.Errorf("permission preset row %d is missing a name", i+1)
		}
		if p.Profile == "" {
			return nil, fmt.Errorf("permission preset %q needs a profile (readonly / ask / auto / full)", p.Name)
		}
		if p.ApprovalMode != "" && p.ApprovalMode != "manual" && p.ApprovalMode != "auto" {
			return nil, fmt.Errorf("permission preset %q has an unsupported approval_mode %q (manual / auto)", p.Name, p.ApprovalMode)
		}
		if seen[p.Name] {
			return nil, fmt.Errorf("duplicate permission preset name %q", p.Name)
		}
		seen[p.Name] = true
		out = append(out, p)
	}
	return out, nil
}

// knownPresetName reports whether the name resolves to a built-in or configured preset.
func knownPresetName(cfg *config.Config, name string) bool {
	for _, p := range cfg.EffectivePermissionPresets() {
		if p.Name == name {
			return true
		}
	}
	return false
}

// permMapSetting normalizes a role/workspace permission map (profile names) and stores it when changed.
func permMapSetting(m *settingsMerger, key string, in *map[string]string, dst *map[string]string) error {
	if in == nil {
		return nil
	}
	out := map[string]string{}
	for k, v := range *in {
		k = strings.TrimSpace(k)
		if k == "" {
			continue // empty row from the editor: drop it
		}
		p := normalizePermissionProfile(v)
		if p == "" {
			return fmt.Errorf("invalid permission profile %q for %s[%s] (readonly / ask / auto / full)", v, key, k)
		}
		out[k] = p
	}
	if !maps.Equal(*dst, out) {
		*dst = out
		m.mark(key)
	}
	return nil
}

func (m *settingsMerger) applyPermissions(up appdto.SettingsUpdate) error {
	for _, f := range []struct {
		key string
		in  *map[string]string
		dst *map[string]string
	}{
		{"role_permissions", up.RolePermissions, &m.cfg.RolePermissions},
		{"workspace_permissions", up.WorkspacePermissions, &m.cfg.WorkspacePermissions},
	} {
		if err := permMapSetting(m, f.key, f.in, f.dst); err != nil {
			return err
		}
	}
	return nil
}

func (m *settingsMerger) applyMCP(up appdto.SettingsUpdate) error {
	if up.MCPServers == nil {
		return nil
	}
	servers := make([]config.MCPServerConfig, 0, len(*up.MCPServers))
	for i, s := range *up.MCPServers {
		s.Name = strings.TrimSpace(s.Name)
		s.Command = strings.TrimSpace(s.Command)
		if s.Name == "" && s.Command == "" {
			continue
		}
		if s.Name == "" || s.Command == "" {
			return fmt.Errorf("MCP server row %d requires both name and command", i+1)
		}
		servers = append(servers, s)
	}
	if !sameMCPServers(m.cfg.MCP, servers) {
		m.cfg.MCP = servers
		m.mark("mcp_servers")
	}
	return nil
}

func (m *settingsMerger) applyHooks(up appdto.SettingsUpdate) error {
	if up.Hooks == nil {
		return nil
	}
	hooks := make([]config.HookConfig, 0, len(*up.Hooks))
	for i, h := range *up.Hooks {
		norm, keep, err := normalizeHook(i, h)
		if err != nil {
			return err
		}
		if keep {
			hooks = append(hooks, norm)
		}
	}
	if !slices.Equal(m.cfg.Hooks, hooks) {
		m.cfg.Hooks = hooks
		m.mark("hooks")
	}
	return nil
}

// normalizeHook trims and validates one hook row; keep is false for an empty editor row.
func normalizeHook(i int, h config.HookConfig) (config.HookConfig, bool, error) {
	h.Name = strings.TrimSpace(h.Name)
	h.Event = strings.ToLower(strings.TrimSpace(h.Event))
	h.Command = strings.TrimSpace(h.Command)
	if h.Name == "" && h.Event == "" && h.Command == "" {
		return h, false, nil
	}
	switch h.Event {
	case "before_tool", "after_tool", "before_approval", "session_start", "session_end",
		"turn_start", "turn_end", "turn_error", "approval_waiting",
		"plan_awaiting_approval", "goal_completed", "question_waiting":
	default:
		return h, false, fmt.Errorf("invalid event %q on hook row %d (before_tool / after_tool / before_approval / session_start / session_end / turn_start / turn_end / turn_error / approval_waiting / plan_awaiting_approval / goal_completed / question_waiting)", h.Event, i+1)
	}
	if h.Command == "" {
		return h, false, fmt.Errorf("hook row %d is missing command", i+1)
	}
	if h.TimeoutSeconds < 0 {
		return h, false, fmt.Errorf("timeout_seconds on hook row %d cannot be negative", i+1)
	}
	if h.Name == "" {
		h.Name = h.Event
	}
	return h, true, nil
}

// applyLanguage 校验并写入界面语言（zh / en）。空值表示恢复默认中文。
func (m *settingsMerger) applyLanguage(up appdto.SettingsUpdate) error {
	if up.Language == nil {
		return nil
	}
	lang, ok := config.NormalizeLanguage(*up.Language)
	if !ok {
		return fmt.Errorf("unsupported language %q (zh / en are supported)", *up.Language)
	}
	if m.cfg.Language != lang {
		m.cfg.Language = lang
		m.mark("language")
	}
	return nil
}

func (m *settingsMerger) applyToggles(up appdto.SettingsUpdate) error {
	if up.AuditEnabled != nil && localAuditDisabled(m.cfg.AuditLog) == *up.AuditEnabled {
		m.cfg.AuditLog = ""
		if !*up.AuditEnabled {
			m.cfg.AuditLog = "off"
		}
		m.mark("audit_enabled")
	}
	if up.TelemetryEnabled != nil && telemetryDisabled(*m.cfg) == *up.TelemetryEnabled {
		m.cfg.Telemetry = "on"
		if !*up.TelemetryEnabled {
			m.cfg.Telemetry = "off"
		}
		m.mark("telemetry_enabled")
	}
	return nil
}

// sameMCPServers compares two MCP server lists (MCPServerConfig holds a slice, so it is not comparable).
func sameMCPServers(a, b []config.MCPServerConfig) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name || a[i].Command != b[i].Command || !slices.Equal(a[i].Args, b[i].Args) {
			return false
		}
	}
	return true
}
