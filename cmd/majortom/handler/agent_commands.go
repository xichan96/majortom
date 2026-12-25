package handler

import (
	"context"
	"fmt"
	"strings"

	"github.com/xichan96/majortom/internal/app/agent"
)

// commandFunc implements one slash command, returning the text to show the user.
type commandFunc func(rt *agent.Runtime, rest string) string

const helpText = `Commands: /help /skills /roles /role <name> /mode [manual|auto] /permission [profile] /model [model] /provider [name] [model] /reasoning [level] /config /usage /trace /notes /compact /plan /agents /clear /resume /rules /init /trust /cd [dir] /theme /exit
Type @<role> <task> to switch roles; /<skill> <task> to invoke a skill.
/init analyzes the current project and generates/updates the project rules (.mjt/AGENTS.md).
/cd [dir] switches the working directory (no argument shows the current one; relative paths resolve against it).
TUI extras: /model opens a searchable model picker, /theme tokyo|amber|light, interactive search in /resume, ? for shortcuts, ctrl+o to expand tool output.`

var commandHandlers = map[string]commandFunc{
	"help":       cmdHelp,
	"clear":      cmdClear,
	"plan":       cmdPlan,
	"agents":     cmdAgents,
	"subagents":  cmdAgents,
	"skills":     cmdSkills,
	"roles":      cmdRoles,
	"role":       cmdRole,
	"mode":       cmdMode,
	"model":      cmdModel,
	"provider":   cmdProvider,
	"rules":      cmdRules,
	"trust":      cmdTrust,
	"permission": cmdPermission,
	"reasoning":  cmdReasoning,
	"compact":    cmdCompact,
	"theme":      cmdTheme,
	"config":     cmdConfig,
	"usage":      cmdUsage,
	"trace":      cmdTrace,
	"notes":      cmdNotes,
	"policy":     cmdPolicy,
	"tools":      cmdTools,
	"cd":         cmdCD,
	"cwd":        cmdCD,
}

// handleCommand runs a slash command against the session's runtime. handled=false means text is
// not a known command, so the caller falls back to skill expansion.
func handleCommand(rt *agent.Runtime, text string) (bool, string) {
	name, rest := agent.SplitSlashCommand(text)
	fn := commandHandlers[strings.ToLower(name)]
	if fn == nil {
		return false, ""
	}
	return true, fn(rt, rest)
}

func cmdHelp(*agent.Runtime, string) string { return helpText }

func cmdClear(rt *agent.Runtime, _ string) string {
	rt.Agent.ClearHistory()
	if rt.Goal != nil {
		rt.Goal.Clear()
	}
	rt.SetPlanMode(false)
	return "Cleared the current conversation context (notes are kept)."
}

func cmdPlan(rt *agent.Runtime, rest string) string {
	out, _ := rt.PlanCommand(rest)
	return out
}

func cmdAgents(rt *agent.Runtime, rest string) string {
	if rt.Toolbox == nil || rt.Toolbox.Subagents == nil {
		return "(subagents are disabled)"
	}
	if f := strings.Fields(rest); len(f) >= 2 && strings.EqualFold(f[0], "cancel") {
		out, isErr := rt.Toolbox.Subagents.Cancel(f[1])
		if isErr {
			return "error: " + out
		}
		return out
	}
	if trimmed := strings.TrimSpace(rest); trimmed == "" || strings.EqualFold(trimmed, "list") {
		return rt.Toolbox.Subagents.FormatText()
	}
	return "usage: /agents | /agents list | /agents cancel <task_id>"
}

func cmdSkills(rt *agent.Runtime, _ string) string {
	rt.RefreshSkills()
	return agent.FormatSkillList(rt.Skills, rt.SkillDirs())
}

func cmdRoles(rt *agent.Runtime, _ string) string {
	rt.RefreshRoles()
	return agent.FormatRoleList(rt.Roles, rt.ActiveRole)
}

func cmdRole(rt *agent.Runtime, rest string) string {
	if strings.TrimSpace(rest) == "" {
		r, _ := rt.ActiveRoleInfo()
		return fmt.Sprintf("current role: @%s — %s", rt.ActiveRole, r.Description)
	}
	if err := rt.SetRole(rest); err != nil {
		return "error: " + err.Error()
	}
	return "switched to role @" + rt.ActiveRole
}

func cmdMode(rt *agent.Runtime, rest string) string {
	if rt.Policy == nil {
		return "approval policy is disabled"
	}
	if strings.TrimSpace(rest) == "" {
		return "current approval mode: " + string(rt.Policy.Mode())
	}
	m := strings.ToLower(strings.TrimSpace(rest))
	if m != "manual" && m != "auto" {
		return "unknown approval mode: " + rest
	}
	rt.Policy.SetMode(m)
	rt.Config.ApprovalMode = m
	return "approval mode switched to: " + m
}

func cmdModel(rt *agent.Runtime, rest string) string {
	if strings.TrimSpace(rest) == "" {
		return rt.ModelSummary()
	}
	fields := strings.Fields(rest)
	var err error
	if len(fields) >= 2 {
		err = rt.SetProvider(fields[0], fields[1])
	} else {
		err = rt.SetModel(fields[0])
	}
	if err != nil {
		return "error: " + err.Error()
	}
	return fmt.Sprintf("switched model to: %s / %s", rt.Config.Provider, rt.Config.Model)
}

func cmdProvider(rt *agent.Runtime, rest string) string {
	if strings.TrimSpace(rest) == "" {
		return fmt.Sprintf("current provider: %s (%s)", rt.Config.Provider, rt.Config.BaseURL)
	}
	fields := strings.Fields(rest)
	model := ""
	if len(fields) >= 2 {
		model = fields[1]
	}
	if err := rt.SetProvider(fields[0], model); err != nil {
		return "error: " + err.Error()
	}
	return fmt.Sprintf("switched provider to: %s, model: %s", rt.Config.Provider, rt.Config.Model)
}

func cmdRules(rt *agent.Runtime, _ string) string { return rt.InstructionsSummary() }

func cmdTrust(rt *agent.Runtime, rest string) string { return rt.TrustCommand(rest) }

func cmdPermission(rt *agent.Runtime, rest string) string { return rt.PermissionCommand(rest) }

func cmdReasoning(rt *agent.Runtime, rest string) string { return rt.ReasoningCommand(rest) }

func cmdCompact(rt *agent.Runtime, rest string) string {
	if rt.CompactNow(context.Background(), rest) {
		return "Compacted the conversation history (structured summary)."
	}
	return "History is too short or cannot be compacted."
}

func cmdTheme(*agent.Runtime, string) string {
	return "Theme switching only applies in the TUI (/theme tokyo|amber|light)"
}

func cmdConfig(rt *agent.Runtime, _ string) string { return rt.ConfigSummary() }

func cmdUsage(rt *agent.Runtime, _ string) string { return rt.Agent.UsageSummary() }

func cmdTrace(rt *agent.Runtime, _ string) string { return rt.TraceSummary() }

func cmdNotes(rt *agent.Runtime, _ string) string {
	notes, err := rt.Store.List("")
	if err != nil {
		return "error: " + err.Error()
	}
	return agent.FormatNoteList(notes)
}

func cmdPolicy(rt *agent.Runtime, _ string) string {
	if rt.Policy == nil {
		return "approval policy is disabled"
	}
	return rt.Policy.ExportRulesSummary()
}

func cmdTools(rt *agent.Runtime, _ string) string { return rt.ToolSummary() }

// cmdCD handles /cd [dir] and /cwd [dir]: without an argument it shows the current working
// directory; otherwise it switches the session's working directory.
func cmdCD(rt *agent.Runtime, rest string) string {
	if strings.TrimSpace(rest) == "" {
		return "working directory: " + rt.WorkspaceDir()
	}
	abs, err := rt.SetWorkspace(rest)
	if err != nil {
		return "error: " + err.Error()
	}
	return "working directory switched to: " + abs
}
