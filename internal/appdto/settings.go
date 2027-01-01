package appdto

import "github.com/xichan96/majortom/internal/config"

// SettingsPayload is the editable configuration surface of the settings modal
// (the settings object of GET /api/settings). The API key itself never appears here:
// only whether one is configured plus a masked hint.
type SettingsPayload struct {
	Provider             string               `json:"provider"`
	BaseURL              string               `json:"base_url"`
	APIKeySet            bool                 `json:"api_key_set"`
	APIKeyMask           string               `json:"api_key_mask"`
	APIKeyEnvFallback    bool                 `json:"api_key_env_fallback"`
	Model                string               `json:"model"`
	ReasoningEffort      string               `json:"reasoning_effort"`
	ShowThinking         bool                 `json:"show_thinking"`
	ContextWindow        int                  `json:"context_window"`
	MaxTokens            int                  `json:"max_tokens"`
	ReserveTokens        int                  `json:"reserve_tokens"`
	MaxSteps             int                  `json:"max_steps"`
	MemoryWindow         int                  `json:"memory_window"`
	CompressThreshold    int                  `json:"compress_threshold"`
	AutoCompact          bool                 `json:"auto_compact"`
	CompactRatio         float64              `json:"compact_ratio"`
	Models               []config.ModelConfig `json:"models"`
	ModelAliases         map[string]string    `json:"model_aliases"`
	ApprovalMode         string               `json:"approval_mode"`
	PermissionProfile    string               `json:"permission_profile"`
	RolePermissions      map[string]string    `json:"role_permissions"`
	WorkspacePermissions map[string]string    `json:"workspace_permissions"`
	// PermissionPresets is the effective preset table (built-in plus config overrides),
	// shown in the settings modal; DefaultPermissionPreset is the preset a new session
	// starts with, and PermissionSkipConfirmations skips the full-preset confirmation.
	PermissionPresets           []config.PermissionPreset `json:"permission_presets"`
	DefaultPermissionPreset     string                    `json:"default_permission_preset"`
	PermissionSkipConfirmations bool                      `json:"permission_skip_confirmations"`
	MCPServers                  []config.MCPServerConfig  `json:"mcp_servers"`
	Hooks                       []config.HookConfig       `json:"hooks"`
	AuditEnabled                bool                      `json:"audit_enabled"`
	TelemetryEnabled            bool                      `json:"telemetry_enabled"`
	Language                    string                    `json:"language"`
}

// SettingsSnapshot is the GET /api/settings response: the effective config plus the
// discovery state (roles / skills / rules) shown in the other modal sections.
type SettingsSnapshot struct {
	Settings   SettingsPayload `json:"settings"`
	ConfigPath string          `json:"config_path"`
	Home       string          `json:"home"`
	DataDir    string          `json:"data_dir"`
	Workspace  string          `json:"workspace"`
	Version    string          `json:"version"`
	Roles      []RoleEntry     `json:"roles"`
	Skills     []SkillEntry    `json:"skills"`
	Rules      RulesInfo       `json:"rules"`
}

// RoleEntry describes one discovered role for the settings UI.
type RoleEntry struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Model       string   `json:"model,omitempty"`
	Principle   string   `json:"principle,omitempty"`
	Skills      []string `json:"skills,omitempty"`
	AllowTools  []string `json:"allow_tools,omitempty"`
	DenyTools   []string `json:"deny_tools,omitempty"`
	Prompt      string   `json:"prompt,omitempty"`
	Path        string   `json:"path,omitempty"`
	Builtin     bool     `json:"builtin"`
	Active      bool     `json:"active"`
	Editable    bool     `json:"editable"`
}

// SkillEntry describes one discovered skill for the settings UI.
type SkillEntry struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Path        string `json:"path,omitempty"`
}

// RulesInfo is the rules section of the snapshot.
type RulesInfo struct {
	Trusted        bool     `json:"trusted"`
	ProjectRoot    string   `json:"project_root"`
	GlobalPath     string   `json:"global_path"`
	GlobalContent  string   `json:"global_content"`
	ProjectPath    string   `json:"project_path"`
	ProjectContent string   `json:"project_content"`
	Untrusted      []string `json:"untrusted,omitempty"`
}

// SettingsUpdate is the PUT /api/settings body. Every field is optional: an omitted or
// null field keeps the value currently stored in config.toml.
type SettingsUpdate struct {
	Provider          *string               `json:"provider"`
	BaseURL           *string               `json:"base_url"`
	APIKey            *string               `json:"api_key"` // non-empty replaces the stored key
	ClearAPIKey       bool                  `json:"clear_api_key"`
	Model             *string               `json:"model"`
	ReasoningEffort   *string               `json:"reasoning_effort"`
	ShowThinking      *bool                 `json:"show_thinking"`
	ContextWindow     *int                  `json:"context_window"`
	MaxTokens         *int                  `json:"max_tokens"`
	ReserveTokens     *int                  `json:"reserve_tokens"`
	MaxSteps          *int                  `json:"max_steps"`
	MemoryWindow      *int                  `json:"memory_window"`
	CompressThreshold *int                  `json:"compress_threshold"`
	AutoCompact       *bool                 `json:"auto_compact"`
	CompactRatio      *float64              `json:"compact_ratio"`
	Models            *[]config.ModelConfig `json:"models"`
	ModelAliases      *map[string]string    `json:"model_aliases"`
	ApprovalMode      *string               `json:"approval_mode"`
	PermissionProfile *string               `json:"permission_profile"`
	// PermissionSkipConfirmations skips the confirmation a preset marked
	// requires_confirmation (the built-in full preset) would otherwise demand.
	PermissionSkipConfirmations *bool              `json:"permission_skip_confirmations"`
	RolePermissions             *map[string]string `json:"role_permissions"`
	WorkspacePermissions        *map[string]string `json:"workspace_permissions"`
	// PermissionPresets replaces the named preset table (built-in names override the
	// built-in entry, other names are appended); empty clears the overrides.
	PermissionPresets *[]config.PermissionPreset `json:"permission_presets"`
	// DefaultPermissionPreset is the preset a session starts with; empty follows the
	// permission_profile + approval_mode pair.
	DefaultPermissionPreset *string                   `json:"default_permission_preset"`
	MCPServers              *[]config.MCPServerConfig `json:"mcp_servers"`
	Hooks                   *[]config.HookConfig      `json:"hooks"`
	AuditEnabled            *bool                     `json:"audit_enabled"`
	TelemetryEnabled        *bool                     `json:"telemetry_enabled"`
	Language                *string                   `json:"language"`
	// TrustProject toggles trust for the current project (same effect as /trust on|off).
	TrustProject *bool `json:"trust_project"`
	// RulesText replaces the global rules file (~/.majortom/AGENTS.md) when set.
	RulesText *string `json:"rules_text"`
}

// SettingsApplyResult reports what a save changed and which keys need a restart.
type SettingsApplyResult struct {
	Saved           bool     `json:"saved"`
	Applied         []string `json:"applied,omitempty"`
	RestartRequired []string `json:"restart_required,omitempty"`
	ConfigPath      string   `json:"config_path"`
}

// SettingsSaveResponse is the PUT /api/settings response: the apply result plus a fresh
// snapshot so the modal can refresh without a second round trip.
type SettingsSaveResponse struct {
	SettingsApplyResult
	Snapshot SettingsSnapshot `json:"snapshot"`
}

// RoleDraft is the POST /api/settings/roles body: one role's editable fields.
type RoleDraft struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Model       string   `json:"model"`
	Principle   string   `json:"principle"`
	Skills      []string `json:"skills"`
	AllowTools  []string `json:"allow_tools"`
	DenyTools   []string `json:"deny_tools"`
	Prompt      string   `json:"prompt"`
}

// ConnectionTestRequest is the POST /api/settings/test body: the connection fields of the
// modal draft, so a connection can be tested before saving.
type ConnectionTestRequest struct {
	Provider string `json:"provider"`
	BaseURL  string `json:"base_url"`
	APIKey   string `json:"api_key"` // empty = use the stored / environment key
	Model    string `json:"model"`
}

// ConnectionTestResult is the POST /api/settings/test response.
type ConnectionTestResult struct {
	OK      bool   `json:"ok"`
	Models  int    `json:"models"`
	Message string `json:"message"`
}
