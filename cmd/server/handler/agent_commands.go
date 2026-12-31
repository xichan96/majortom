package handler

import (
	"context"
	_ "embed"
	"fmt"
	"strings"

	"github.com/xichan96/majortom/internal/app/agent"
)

// commandFunc implements one slash command, returning the text to show the user.
type commandFunc func(rt *agent.Runtime, rest string) string

//go:embed help_text.txt
var helpText string
var commandHandlers = map[string]commandFunc{
	"help":       cmdHelp,
	"clear":      cmdClear,
	"plan":       cmdPlan,
	"agents":     cmdAgents,
	"subagents":  cmdAgents,
	"tasks":      cmdTasks,
	"skills":     cmdSkills,
	"extensions": cmdExtensions,
	"roles":      cmdRoles,
	"role":       cmdRole,
	"mode":       cmdMode,
	"model":      cmdModel,
	"provider":   cmdProvider,
	"key":        cmdKey,
	"baseurl":    cmdBaseURL,
	"rules":      cmdRules,
	"trust":      cmdTrust,
	"permission": cmdPermission,
	"reasoning":  cmdReasoning,
	"compact":    cmdCompact,
	"summary":    cmdSummary,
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

func cmdExtensions(rt *agent.Runtime, _ string) string { return rt.ExtensionsSummary() }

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

func cmdTasks(rt *agent.Runtime, rest string) string {
	if f := strings.Fields(rest); len(f) >= 2 && strings.EqualFold(f[0], "cancel") {
		sessionID := rt.ActiveSessionID()
		rec, err := rt.CancelBackgroundTask(sessionID, f[1])
		if err == nil {
			return fmt.Sprintf("background task %s: %s", rec.ID, rec.Status)
		}
		if shellErr := rt.CancelBackgroundShell(sessionID, f[1]); shellErr == nil {
			return fmt.Sprintf("background shell %s: killed", f[1])
		}
		return "error: " + err.Error()
	}
	if trimmed := strings.TrimSpace(rest); trimmed != "" && !strings.EqualFold(trimmed, "list") {
		return "usage: /tasks | /tasks list | /tasks cancel <task_id>"
	}
	return rt.FormatBackgroundTasks(rt.ActiveSessionID())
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
		return "current approval mode: " + rt.ApprovalMode()
	}
	m := strings.ToLower(strings.TrimSpace(rest))
	if m != "manual" && m != "auto" {
		return "unknown approval mode: " + rest
	}
	if _, err := rt.SetApprovalMode(m); err != nil {
		return "error: " + err.Error()
	}
	return "approval mode switched to: " + rt.ApprovalMode()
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

func cmdKey(rt *agent.Runtime, rest string) string {
	if strings.TrimSpace(rest) == "" {
		return rt.ConfigSummary()
	}
	if err := rt.SetAPIKey(rest); err != nil {
		return "error: " + err.Error()
	}
	return "api key updated: " + rt.ConfigSummary()
}

func cmdBaseURL(rt *agent.Runtime, rest string) string {
	if strings.TrimSpace(rest) == "" {
		return "current base URL: " + rt.Config.BaseURL
	}
	if err := rt.SetBaseURL(rest); err != nil {
		return "error: " + err.Error()
	}
	return "base URL updated: " + rt.Config.BaseURL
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

// cmdSummary shows or drops the compaction summary. /summary clear is the
// recovery path when a summary went wrong: it keeps the stored messages so the
// session stays usable instead of being restarted from scratch.
func cmdSummary(rt *agent.Runtime, rest string) string {
	switch strings.ToLower(strings.TrimSpace(rest)) {
	case "clear", "reset", "drop":
		if rt.ClearSummaryNow(context.Background()) {
			return "Compaction summary cleared (conversation history kept)."
		}
		return "Could not clear the compaction summary."
	}
	sum, ok := rt.SummaryNow(context.Background())
	if !ok {
		return "Could not read the compaction summary."
	}
	if strings.TrimSpace(sum) == "" {
		return "(no compaction summary)"
	}
	return "Current compaction summary:\n" + sum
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
