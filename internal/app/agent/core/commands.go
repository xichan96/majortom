package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/xichan96/majortom/internal/app/agent/adapters/instructions"
	"github.com/xichan96/majortom/internal/app/agent/adapters/skills"
	agentpolicy "github.com/xichan96/majortom/internal/app/agent/policy"
	"github.com/xichan96/majortom/internal/app/agent/role"
)

// RefreshSkills rediscovers skills and syncs them to the runtime; it also makes the cortex factory rescan the skill index.
func (rt *Runtime) RefreshSkills() []skills.Skill {
	if rt == nil {
		return nil
	}
	rt.Skills = skills.DiscoverSkills(rt.skillRoots())
	rt.mu.Lock()
	f := rt.factory
	rt.mu.Unlock()
	if f != nil {
		_ = f.ReloadSkills(rt.baseContext())
	}
	return rt.Skills
}

// SkillDirs is defined in runtime.go.

// ExpandSlash tries to expand "/<skill> <task>" or "/skill <skill> <task>" into a skill prompt.
func (rt *Runtime) ExpandSlash(input string) (string, string, bool) {
	name, rest := skills.SplitSlashCommand(input)
	if name == "" {
		return input, "", false
	}
	if strings.EqualFold(name, "skill") {
		skillName, args := splitFirstField(rest)
		if skillName == "" {
			return input, "", false
		}
		sk, ok := skills.FindSkill(rt.Skills, skillName)
		if !ok {
			return input, "", false
		}
		return skills.ExpandSkillPrompt(sk, args), sk.Name, true
	}
	sk, ok := skills.FindSkill(rt.Skills, name)
	if !ok {
		return input, "", false
	}
	return skills.ExpandSkillPrompt(sk, rest), sk.Name, true
}

func splitFirstField(s string) (string, string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", ""
	}
	if idx := strings.IndexAny(s, " \t\n"); idx >= 0 {
		return s[:idx], strings.TrimSpace(s[idx+1:])
	}
	return s, ""
}

// RefreshInstructions rediscovers and loads global/project rules.
func (rt *Runtime) RefreshInstructions() instructions.InstructionState {
	st := instructions.BuildInstructions(rt.ConfigPath, rt.Config, rt.workspaceDir())
	rt.Instructions = st
	return st
}

// RulesPrompt returns the rules text injected into the system prompt (refreshed every turn).
func (rt *Runtime) RulesPrompt() string {
	return rt.RefreshInstructions().Prompt
}

// InstructionsSummary returns the /rules text.
func (rt *Runtime) InstructionsSummary() string {
	return instructions.FormatInstructionSummary(rt.RefreshInstructions())
}

// SetCurrentProjectTrust sets the trust state of the current project and refreshes the rules immediately.
func (rt *Runtime) SetCurrentProjectTrust(trust bool) error {
	if err := instructions.SetProjectTrust(rt.ConfigPath, rt.Config, rt.workspaceDir(), trust); err != nil {
		return err
	}
	rt.RefreshInstructions()
	rt.closeActiveSession()
	return nil
}

// InitTarget returns the project rules file path /init will write to.
func (rt *Runtime) InitTarget() string {
	root := instructions.ProjectRoot(rt.workspaceDir())
	return filepath.Join(root, instructions.ProjectConfigDir, "AGENTS.md")
}

// InitNotice returns the notice shown before /init starts; empty when the project is already trusted.
func (rt *Runtime) InitNotice() string {
	if rt.RefreshInstructions().Trusted {
		return ""
	}
	return "Note: the current project is not trusted yet; the generated rules file is only loaded after /trust on."
}

// InitPrompt returns the prompt that the /init command hands to the model.
func (rt *Runtime) InitPrompt() string {
	st := rt.RefreshInstructions()
	target := rt.InitTarget()
	display := filepath.ToSlash(target)
	if rel, err := filepath.Rel(st.ProjectRoot, target); err == nil && !strings.HasPrefix(rel, "..") {
		display = filepath.ToSlash(rel)
	}
	_, statErr := os.Stat(target)
	var b strings.Builder
	b.WriteString("Please initialize the agent rules file for the current project.\n\n")
	fmt.Fprintf(&b, "project root: %s\ntarget file: %s (%s)\n", filepath.ToSlash(st.ProjectRoot), display, filepath.ToSlash(target))
	if statErr == nil {
		b.WriteString("The target file already exists: read it first, keep what is still accurate, and only add missing or outdated information. Do not rewrite it wholesale or delete existing conventions without reason.\n")
	} else {
		b.WriteString("The target file does not exist yet: create it (create the .mjt/ directory too when it is missing).\n")
	}
	b.WriteString("Keep the rules file inside the project .mjt/ directory; do not create AGENTS.md directly at the project root.\n")
	b.WriteString(`
Steps:
1. Explore the repository with Glob/Grep/Read: README, dependency and build manifests (go.mod, package.json, pyproject.toml, Cargo.toml, Makefile, etc.), directory layout, test/lint/CI config, and existing code conventions.
2. Write the target file with the Write/Edit tools. Keep it concise (aim for under 80 lines), in Markdown, covering:
   - a short project description (one or two sentences)
   - common commands (build, test, run, lint; only list commands that can be verified to exist in the repository)
   - architecture and key directories
   - code style and conventions
   - pitfalls and things to watch out for
3. Do not modify any file other than the target file; do not invent commands, paths, or configuration that do not exist. When done, briefly explain what you created or changed.`)
	return b.String()
}

// TrustCommand handles the /trust [status|on|off] command.
func (rt *Runtime) TrustCommand(rest string) string {
	switch strings.ToLower(strings.TrimSpace(rest)) {
	case "", "status":
		return rt.InstructionsSummary()
	case "on", "yes", "true", "trust":
		if err := rt.SetCurrentProjectTrust(true); err != nil {
			return "failed to set project trust: " + err.Error()
		}
		return "Trusted the current project rules.\n" + rt.InstructionsSummary()
	case "off", "no", "false", "untrust":
		if err := rt.SetCurrentProjectTrust(false); err != nil {
			return "failed to revoke project trust: " + err.Error()
		}
		return "Revoked trust for the current project.\n" + rt.InstructionsSummary()
	default:
		return "usage: /trust [status|on|off]"
	}
}

// RefreshRoles rediscovers roles and keeps the active role prompt in sync.
func (rt *Runtime) RefreshRoles() []role.Role {
	discovered := role.DiscoverRolesFor(rt.ConfigPath, rt.workspaceDir())

	rt.mu.Lock()
	rt.Roles = discovered
	active, matched := "", false
	if rt.ActiveRole != "" {
		if r, ok := role.FindRole(discovered, rt.ActiveRole); ok {
			rt.ActiveRole = r.Name
			active, matched = r.Name, true
		} else {
			// 角色文件已不存在（被删除/改名）：清掉悬空的当前角色，避免界面继续显示 @旧角色。
			rt.ActiveRole = ""
		}
	}
	rt.mu.Unlock()

	if matched {
		if rt.Toolbox != nil {
			rt.Toolbox.AuditRole = active
		}
		rt.RefreshSkills()
	} else if rt.Toolbox != nil {
		rt.Toolbox.AuditRole = ""
	}
	return discovered
}

// SetRole switches the active role (@role).
func (rt *Runtime) SetRole(name string) error {
	name = strings.TrimPrefix(strings.TrimSpace(name), "@")
	if name == "" {
		return errors.New("role name must not be empty")
	}
	if rt == nil {
		return errors.New("runtime not initialized")
	}
	rt.mu.Lock()
	roles := rt.Roles
	rt.mu.Unlock()
	if len(roles) == 0 {
		discovered := role.DiscoverRolesFor(rt.ConfigPath, rt.workspaceDir())
		rt.mu.Lock()
		if len(rt.Roles) == 0 {
			rt.Roles = discovered
		}
		roles = rt.Roles
		rt.mu.Unlock()
	}
	r, ok := role.FindRole(roles, name)
	if !ok {
		names := make([]string, 0, len(roles))
		for _, x := range roles {
			names = append(names, "@"+x.Name)
		}
		return fmt.Errorf("unknown role @%s (available: %s)", name, strings.Join(names, " "))
	}
	if r.Model != "" && rt.Agent != nil {
		if err := rt.SetModel(r.Model); err != nil {
			return fmt.Errorf("failed to switch the model for role @%s: %w", r.Name, err)
		}
	}
	rt.mu.Lock()
	rt.ActiveRole = r.Name
	rt.mu.Unlock()
	if rt.Toolbox != nil {
		rt.Toolbox.AuditRole = r.Name
	}
	rt.ApplyPermissionProfile()
	rt.RefreshSkills()
	if rt.factoryReady() {
		if err := rt.rebuildFactory(); err != nil {
			return err
		}
	}
	return nil
}

func (rt *Runtime) factoryReady() bool {
	if rt == nil {
		return false
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.factory != nil
}

// activeRoleName returns the active role name under the runtime lock.
func (rt *Runtime) activeRoleName() string {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.ActiveRole
}

// ActiveRoleInfo returns the definition of the active role.
func (rt *Runtime) ActiveRoleInfo() (role.Role, bool) {
	rt.mu.Lock()
	roles := rt.Roles
	active := rt.ActiveRole
	rt.mu.Unlock()
	if len(roles) == 0 {
		// Discover outside the lock; concurrent tool calls all reach here on a
		// cold runtime, and only the first result is kept.
		discovered := role.DiscoverRolesFor(rt.ConfigPath, rt.workspaceDir())
		rt.mu.Lock()
		if len(rt.Roles) == 0 {
			rt.Roles = discovered
		}
		roles = rt.Roles
		active = rt.ActiveRole
		rt.mu.Unlock()
	}
	return role.FindRole(roles, active)
}

// SetApprovalMode switches the session's approval mode (manual / auto) without going through
// the chat stream: the web console toggles it directly over the socket. Returns the mode that
// is actually in effect afterwards.
func (rt *Runtime) SetApprovalMode(mode string) (string, error) {
	if rt == nil || rt.Policy == nil {
		return "", errors.New("approval policy is disabled")
	}
	m := string(agentpolicy.NormalizeApprovalMode(mode))
	if !strings.EqualFold(strings.TrimSpace(mode), m) {
		return "", fmt.Errorf("unknown approval mode: %s", mode)
	}
	rt.mu.Lock()
	rt.Config.ApprovalMode = m
	rt.mu.Unlock()
	// Per-session runtimes own their approval mode (Config.ApprovalMode, read by the
	// approval bridge): the shared policy's mode is only the host default, so switching
	// one session does not change another session's decisions.
	if !rt.borrowed {
		rt.Policy.SetMode(m)
	}
	return m, nil
}

// ApprovalMode returns the approval mode in effect for this runtime.
func (rt *Runtime) ApprovalMode() string {
	if rt == nil {
		return string(agentpolicy.ApprovalManual)
	}
	rt.mu.Lock()
	cfgMode := rt.Config.ApprovalMode
	rt.mu.Unlock()
	if strings.TrimSpace(cfgMode) != "" {
		return string(agentpolicy.NormalizeApprovalMode(cfgMode))
	}
	if rt.Policy != nil {
		return string(rt.Policy.Mode())
	}
	return string(agentpolicy.ApprovalManual)
}

// ConfigSummary returns the current config with secrets masked.
func (rt *Runtime) ConfigSummary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "provider: %s\n", rt.Config.Provider)
	fmt.Fprintf(&b, "base_url: %s\n", rt.Config.BaseURL)
	fmt.Fprintf(&b, "model:    %s\n", rt.Config.Model)
	fmt.Fprintf(&b, "api_key:  %s\n", maskKey(rt.Config.APIKey))
	fmt.Fprintf(&b, "max_steps: %s\n", formatMaxSteps(rt.Config.MaxSteps))
	fmt.Fprintf(&b, "memory_window: %d\n", rt.Config.MemoryWindow)
	fmt.Fprintf(&b, "auto_compact: %t\n", rt.Config.AutoCompact)
	fmt.Fprintf(&b, "compact_ratio: %.2f\n", rt.Config.CompactRatio)
	fmt.Fprintf(&b, "loop_judge: %t\n", rt.Config.LoopJudge)
	if m := strings.TrimSpace(rt.Config.LoopJudgeModel); m != "" {
		fmt.Fprintf(&b, "loop_judge_model: %s\n", m)
	}
	fmt.Fprintf(&b, "permission_classifier: %t\n", rt.Config.PermissionClassifier)
	if m := strings.TrimSpace(rt.Config.PermissionClassifierModel); m != "" {
		fmt.Fprintf(&b, "permission_classifier_model: %s\n", m)
	}
	fmt.Fprintf(&b, "permission_classifier_on_error: %s\n", rt.Config.PermissionClassifierOnError)
	fmt.Fprintf(&b, "permission_classifier_ask_blocks: %t\n", rt.Config.PermissionClassifierAskBlocks)
	fmt.Fprintf(&b, "permission_classifier_deny_streak: %d\n", rt.Config.PermissionClassifierDenyStreak)
	fmt.Fprintf(&b, "permission_classifier_deny_window: %d\n", rt.Config.PermissionClassifierDenyWindow)
	fmt.Fprintf(&b, "bash_timeout_seconds: %d\n", rt.Config.BashTimeoutSeconds)
	fmt.Fprintf(&b, "bash_max_timeout_seconds: %d\n", rt.Config.BashMaxTimeoutSeconds)
	fmt.Fprintf(&b, "loop_guard_repeats: %d\n", rt.Config.LoopGuardRepeats)
	fmt.Fprintf(&b, "loop_guard_period: %d\n", rt.Config.LoopGuardPeriod)
	fmt.Fprintf(&b, "loop_guard_hard_stop: %t\n", rt.Config.LoopGuardHardStop)
	fmt.Fprintf(&b, "repeat_reminder_thresholds: %v\n", rt.Config.RepeatReminderThresholds)
	fmt.Fprintf(&b, "background_task_enabled: %t\n", rt.Config.BackgroundTaskEnabled)
	fmt.Fprintf(&b, "background_task_max_concurrent: %d\n", rt.Config.BackgroundTaskMaxConcurrent)
	fmt.Fprintf(&b, "background_task_max_concurrent_global: %d\n", rt.Config.BackgroundTaskMaxConcurrentGlobal)
	fmt.Fprintf(&b, "background_task_default_timeout_seconds: %d\n", rt.Config.BackgroundTaskDefaultTimeoutSeconds)
	fmt.Fprintf(&b, "background_shell_timeout_seconds: %d\n", rt.Config.BackgroundShellTimeoutSeconds)
	fmt.Fprintf(&b, "background_shell_max_timeout_seconds: %d\n", rt.Config.BackgroundShellMaxTimeoutSeconds)
	fmt.Fprintf(&b, "background_task_max_steps: %d\n", rt.Config.BackgroundTaskMaxSteps)
	fmt.Fprintf(&b, "background_task_queue: %t\n", rt.Config.BackgroundTaskQueue)
	fmt.Fprintf(&b, "background_task_max_retries: %d\n", rt.Config.BackgroundTaskMaxRetries)
	fmt.Fprintf(&b, "background_task_worktree: %t\n", rt.Config.BackgroundTaskWorktree)
	fmt.Fprintf(&b, "background_notify_enabled: %t\n", rt.Config.BackgroundNotifyEnabled)
	info := rt.ModelInfo()
	fmt.Fprintf(&b, "context_window: %d (source=%s, reserve=%d)\n", info.ContextWindow, info.Source, rt.Config.ReserveTokens)
	fmt.Fprintf(&b, "max_tokens: %d (source=%s)\n", info.MaxOutput, info.Source)
	if rt.Config.ReasoningEffort != "" {
		fmt.Fprintf(&b, "reasoning_effort: %s\n", rt.Config.ReasoningEffort)
	}
	if rt.Config.PermissionProfile != "" {
		fmt.Fprintf(&b, "permission_profile: %s\n", rt.Config.PermissionProfile)
	}
	if rt.Policy != nil {
		fmt.Fprintf(&b, "approval_mode: %s\n", rt.ApprovalMode())
		if p := rt.Policy.RulesPath(); p != "" {
			fmt.Fprintf(&b, "approval_rules: %s\n", p)
		}
	}
	fmt.Fprintf(&b, "config:   %s\n", rt.ConfigPath)
	fmt.Fprintf(&b, "home:     %s\n", MajortomHome())
	fmt.Fprintf(&b, "data_dir: %s\n", rt.Config.DataDir)
	return strings.TrimRight(b.String(), "\n")
}

func maskKey(k string) string {
	if k == "" {
		return "(not configured)"
	}
	if len(k) <= 8 {
		return "****"
	}
	return k[:4] + "…" + fmt.Sprintf("(%d chars)", len(k))
}

// ToolSummary returns the tool list description visible to the active role.
func (rt *Runtime) ToolSummary() string {
	desc := map[string]string{}
	if rt.factoryReady() {
		rt.mu.Lock()
		f := rt.factory
		rt.mu.Unlock()
		for _, t := range f.GetTools() {
			desc[t.Name()] = t.Description()
		}
	}
	for _, t := range rt.sessionTools(rt.ActiveSessionID()) {
		desc[t.Name()] = t.Description()
	}
	policy := rt.currentToolPolicy()
	allowed := map[string]bool{}
	for _, n := range policy.Allowed {
		allowed[n] = true
	}
	denied := map[string]bool{}
	for _, n := range policy.Denied {
		denied[n] = true
	}
	var b strings.Builder
	names := rt.knownToolNames()
	for _, name := range names {
		if len(policy.Allowed) > 0 && !allowed[name] {
			continue
		}
		if denied[name] {
			continue
		}
		d := desc[name]
		if strings.TrimSpace(d) == "" {
			fmt.Fprintf(&b, "  %s\n", name)
			continue
		}
		first := strings.SplitN(strings.TrimSpace(d), "\n", 2)[0]
		fmt.Fprintf(&b, "  %s — %s\n", name, clipUTF8(first, 120))
	}
	if b.Len() == 0 {
		return "(no tools available)"
	}
	return strings.TrimRight(b.String(), "\n")
}

// formatMaxSteps reports the per-turn model-call budget; <= 0 means unlimited.
func formatMaxSteps(n int) string {
	if n <= 0 {
		return "unlimited (0)"
	}
	return strconv.Itoa(n)
}
