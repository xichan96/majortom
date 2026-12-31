package core

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/xichan96/majortom/internal/app/agent/adapters/instructions"
	"github.com/xichan96/majortom/internal/app/agent/adapters/skills"
	"github.com/xichan96/majortom/internal/app/agent/role"
	"github.com/xichan96/majortom/internal/appdto"
	"github.com/xichan96/majortom/internal/config"
)

// restartOnlyKeys are the settings keys captured once at startup (audit/telemetry loggers,
// MCP connections, hook runner): a save reports them as "takes effect after a restart".
var restartOnlyKeys = map[string]bool{
	"mcp_servers": true, "hooks": true, "audit_enabled": true, "telemetry_enabled": true,
}

// Version returns the build version from Go build info, or "dev" for a local build.
func Version() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

func (rt *Runtime) configFilePath() string {
	if strings.TrimSpace(rt.ConfigPath) != "" {
		return rt.ConfigPath
	}
	return DefaultConfigPath()
}

func localAuditDisabled(v string) bool {
	return strings.EqualFold(strings.TrimSpace(v), "off") || strings.TrimSpace(v) == "-"
}

// SettingsSnapshot assembles the GET /api/settings view: the effective configuration plus the
// discovery state (roles / skills / rules) shown in the other sections of the settings modal.
func (rt *Runtime) SettingsSnapshot() appdto.SettingsSnapshot {
	cfg := rt.Config
	mode := rt.ApprovalMode()
	payload := appdto.SettingsPayload{
		Provider:                    cfg.Provider,
		BaseURL:                     cfg.BaseURL,
		APIKeySet:                   strings.TrimSpace(cfg.APIKey) != "",
		APIKeyMask:                  maskKey(cfg.APIKey),
		APIKeyEnvFallback:           FallbackAPIKey(cfg.Provider) != "",
		Model:                       cfg.Model,
		ReasoningEffort:             cfg.ReasoningEffort,
		ShowThinking:                cfg.ShowThinking,
		ContextWindow:               cfg.ContextWindow,
		MaxTokens:                   cfg.MaxTokens,
		ReserveTokens:               cfg.ReserveTokens,
		MaxSteps:                    cfg.MaxSteps,
		MemoryWindow:                cfg.MemoryWindow,
		CompressThreshold:           cfg.CompressThreshold,
		AutoCompact:                 cfg.AutoCompact,
		CompactRatio:                cfg.CompactRatio,
		Models:                      append([]config.ModelConfig{}, cfg.Models...),
		ModelAliases:                copyStringMap(cfg.ModelAliases),
		ApprovalMode:                mode,
		PermissionProfile:           cfg.PermissionProfile,
		RolePermissions:             copyStringMap(cfg.RolePermissions),
		WorkspacePermissions:        copyStringMap(cfg.WorkspacePermissions),
		PermissionPresets:           cfg.EffectivePermissionPresets(),
		DefaultPermissionPreset:     cfg.DefaultPermissionPreset,
		PermissionSkipConfirmations: cfg.PermissionSkipConfirmations,
		MCPServers:                  append([]config.MCPServerConfig{}, cfg.MCP...),
		Hooks:                       append([]config.HookConfig{}, cfg.Hooks...),
		AuditEnabled:                !localAuditDisabled(cfg.AuditLog),
		TelemetryEnabled:            !telemetryDisabled(cfg),
		Language:                    languageOf(cfg),
	}
	roles := rt.RefreshRoles()
	sk := rt.RefreshSkills()
	st := rt.RefreshInstructions()
	return appdto.SettingsSnapshot{
		Settings:   payload,
		ConfigPath: rt.configFilePath(),
		Home:       MajortomHome(),
		DataDir:    cfg.DataDir,
		Workspace:  rt.workspaceDir(),
		Version:    Version(),
		Roles:      rt.roleEntries(roles),
		Skills:     skillEntries(sk),
		Rules:      rt.rulesInfo(st),
	}
}

func copyStringMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	maps.Copy(out, m)
	return out
}

// languageOf 返回归一化后的界面语言；未配置或取值无效时回落到默认中文。
func languageOf(cfg config.Config) string {
	if l, ok := config.NormalizeLanguage(cfg.Language); ok {
		return l
	}
	return config.DefaultLanguage
}

func skillEntries(list []skills.Skill) []appdto.SkillEntry {
	out := make([]appdto.SkillEntry, 0, len(list))
	for _, s := range list {
		out = append(out, appdto.SkillEntry{Name: s.Name, Description: s.Description, Path: s.Path})
	}
	return out
}

func (rt *Runtime) roleEntries(list []role.Role) []appdto.RoleEntry {
	rolesDir := role.RolesDirFor(rt.ConfigPath)
	active := rt.activeRoleName()
	out := make([]appdto.RoleEntry, 0, len(list))
	for _, r := range list {
		out = append(out, appdto.RoleEntry{
			Name:        r.Name,
			Description: r.Description,
			Model:       r.Model,
			Principle:   r.Principle,
			Skills:      append([]string(nil), r.Skills...),
			AllowTools:  append([]string(nil), r.AllowTools...),
			DenyTools:   append([]string(nil), r.DenyTools...),
			Prompt:      r.Prompt,
			Path:        r.Path,
			Builtin:     r.Builtin,
			Active:      strings.EqualFold(r.Name, active),
			Editable:    !r.Builtin && r.Path != "" && strings.HasPrefix(r.Path, rolesDir+string(filepath.Separator)),
		})
	}
	return out
}

func (rt *Runtime) rulesInfo(st instructions.InstructionState) appdto.RulesInfo {
	info := appdto.RulesInfo{
		Trusted:     st.Trusted,
		ProjectRoot: st.ProjectRoot,
		GlobalPath:  instructions.GlobalRulesPath(),
		ProjectPath: rt.InitTarget(),
		Untrusted:   append([]string(nil), st.Untrusted...),
	}
	if raw, err := os.ReadFile(info.GlobalPath); err == nil {
		info.GlobalContent = string(raw)
	}
	if st.Trusted {
		for _, f := range st.Project {
			if sameCleanPath(f.Path, info.ProjectPath) {
				info.ProjectContent = f.Content
				break
			}
		}
	}
	return info
}

func sameCleanPath(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}

// SaveSettings persists the update into config.toml, reloads this runtime's configuration and
// applies what can be applied live. Keys that only take effect after a restart are reported in
// RestartRequired instead of being silently ignored.
func (rt *Runtime) saveSettings(up appdto.SettingsUpdate) (appdto.SettingsApplyResult, error) {
	res := appdto.SettingsApplyResult{ConfigPath: rt.configFilePath()}
	path := res.ConfigPath
	if up.RulesText != nil && len(*up.RulesText) > 64*1024 {
		return res, fmt.Errorf("global rules too long (%d bytes): limit is 64KB", len(*up.RulesText))
	}
	fileCfg, err := config.LoadFileConfigForSave(path, rt.Config)
	if err != nil {
		return res, err
	}
	changed, err := applySettingsUpdate(&fileCfg, up)
	if err != nil {
		return res, err
	}
	if len(changed) > 0 {
		if err := config.SaveConfig(path, fileCfg); err != nil {
			return res, err
		}
		res.Saved = true
	}
	if up.RulesText != nil {
		if err := instructions.SaveGlobalRules(*up.RulesText); err != nil {
			return res, err
		}
		rt.RefreshInstructions()
		res.Saved = true
		res.Applied = append(res.Applied, "rules_text")
	}
	if up.TrustProject != nil {
		if err := rt.SetCurrentProjectTrust(*up.TrustProject); err != nil {
			return res, err
		}
		res.Saved = true
		res.Applied = append(res.Applied, "trust_project")
	}
	if len(changed) > 0 {
		// Only reload when config.toml was actually rewritten: a rules-only save must not
		// replace the runtime config with a file that may not exist yet.
		if err := rt.ReloadConfig(); err != nil {
			return res, err
		}
	}
	for _, k := range changed {
		if restartOnlyKeys[k] {
			res.RestartRequired = append(res.RestartRequired, k)
		} else {
			res.Applied = append(res.Applied, k)
		}
	}
	slices.Sort(res.Applied)
	slices.Sort(res.RestartRequired)
	return res, nil
}

// ReloadConfig re-reads config.toml (with environment overrides) and applies it to this runtime:
// approval mode, permission profile, rules/roles/skills discovery, model metadata, and a factory
// rebuild so provider/model/reasoning/limits take effect from the next turn.
func (rt *Runtime) ReloadConfig() error {
	cfg, err := LoadConfig(rt.configFilePath())
	if err != nil {
		return err
	}
	rt.Config = cfg
	if rt.Policy != nil {
		rt.Policy.SetMode(cfg.ApprovalMode)
	}
	rt.ApplyPermissionProfile()
	rt.RefreshInstructions()
	rt.RefreshRoles()
	rt.RefreshSkills()
	rt.applyModelMeta()
	// Always rebuild: a fresh install has no factory yet, and configuring the LLM through
	// /setup or the settings API must build it so the next turn can run.
	return rt.rebuildFactory()
}

// SaveRole writes a role file into the user-editable roles directory and refreshes discovery.
// Returns the written file path.
func (rt *Runtime) SaveRole(draft appdto.RoleDraft) (string, error) {
	r := role.Role{
		Name:        strings.TrimPrefix(strings.TrimSpace(draft.Name), "@"),
		Description: strings.TrimSpace(draft.Description),
		Model:       strings.TrimSpace(draft.Model),
		Skills:      cleanList(draft.Skills),
		AllowTools:  cleanList(draft.AllowTools),
		DenyTools:   cleanList(draft.DenyTools),
		Prompt:      strings.TrimSpace(draft.Prompt),
	}
	if strings.TrimSpace(r.Prompt) == "" {
		return "", fmt.Errorf("role prompt cannot be empty")
	}
	path, err := role.SaveRoleFile(rt.ConfigPath, r.Name, role.FormatRoleFile(r))
	if err != nil {
		return "", err
	}
	rt.RefreshRoles()
	if strings.EqualFold(r.Name, rt.activeRoleName()) {
		// The active role's prompt is baked into the cortex session: drop it so the next turn
		// is created with the edited prompt.
		rt.closeActiveSession()
	}
	return path, nil
}

// DeleteRole removes a user-authored role file from the roles directory.
func (rt *Runtime) DeleteRole(name string) error {
	name = strings.TrimPrefix(strings.TrimSpace(name), "@")
	if !role.ValidName(name) {
		return fmt.Errorf("invalid role name %q", name)
	}
	discovered := rt.RefreshRoles()
	r, ok := role.FindRole(discovered, name)
	if !ok {
		return fmt.Errorf("role @%s does not exist", name)
	}
	rolesDir := role.RolesDirFor(rt.ConfigPath)
	if r.Builtin || r.Path == "" || !strings.HasPrefix(r.Path, rolesDir+string(filepath.Separator)) {
		return fmt.Errorf("role @%s is read-only (%s is not under %s) and cannot be deleted from the UI", name, r.Path, rolesDir)
	}
	if err := os.Remove(r.Path); err != nil {
		return fmt.Errorf("failed to delete role file: %w", err)
	}
	rt.RefreshRoles()
	if strings.EqualFold(name, rt.activeRoleName()) {
		rt.closeActiveSession()
	}
	return nil
}

func cleanList(in []string) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		for _, p := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == '，' || r == ' ' || r == ';' }) {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

// TestConnection probes the provider's models endpoint with a connection draft (empty fields fall
// back to the stored config / environment key). It only checks auth and reachability.
func (rt *Runtime) TestConnection(req appdto.ConnectionTestRequest) appdto.ConnectionTestResult {
	cfg := rt.Config
	if p := strings.ToLower(strings.TrimSpace(req.Provider)); p != "" {
		if p != "openai" && p != "anthropic" {
			return appdto.ConnectionTestResult{Message: fmt.Sprintf("unsupported provider %q (openai / anthropic)", req.Provider)}
		}
		cfg.Provider = p
	}
	if b := strings.TrimRight(strings.TrimSpace(req.BaseURL), "/"); b != "" {
		cfg.BaseURL = b
	}
	cfg.BaseURL = config.NormalizeProviderURL(cfg.Provider, cfg.BaseURL)
	if k := strings.TrimSpace(req.APIKey); k != "" {
		cfg.APIKey = k
	}
	if strings.TrimSpace(cfg.APIKey) == "" {
		cfg.APIKey = FallbackAPIKey(cfg.Provider)
	}
	if m := strings.TrimSpace(req.Model); m != "" {
		cfg.Model = m
	}
	ids := fetchProviderModels(cfg.Provider, cfg.BaseURL, cfg.APIKey)
	if len(ids) == 0 {
		return appdto.ConnectionTestResult{Message: fmt.Sprintf("connection failed: could not fetch model list from %s (check base_url and API key)", cfg.BaseURL)}
	}
	return appdto.ConnectionTestResult{OK: true, Models: len(ids), Message: fmt.Sprintf("connection succeeded: %s returned %d models", cfg.BaseURL, len(ids))}
}
