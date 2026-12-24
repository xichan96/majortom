package handler

import (
	"context"
	"fmt"
	"strings"

	"github.com/xichan96/majortom/internal/app/agent"
)

func (h *Handler) handleCommand(text string) (bool, string) {
	name, rest := agent.SplitSlashCommand(text)
	switch strings.ToLower(name) {
	case "help":
		return true, `Commands: /help /skills /roles /role <name> /mode [manual|auto] /permission [profile] /model [model] /provider [name] [model] /reasoning [level] /config /usage /trace /notes /compact /plan /agents /clear /resume /rules /init /trust /theme /exit
Type @<role> <task> to switch roles; /<skill> <task> to invoke a skill.
/init analyzes the current project and generates/updates the project rules (.mjt/AGENTS.md).
TUI extras: /model opens a searchable model picker, /theme tokyo|amber|light, interactive search in /resume, ? for shortcuts, ctrl+o to expand tool output.`
	case "clear":
		h.rt.Agent.ClearHistory()
		if h.rt.Goal != nil {
			h.rt.Goal.Clear()
		}
		h.rt.SetPlanMode(false)
		return true, "Cleared the current conversation context (notes are kept)."
	case "plan":
		out, _ := h.rt.PlanCommand(rest)
		return true, out
	case "agents", "subagents":
		if h.rt.Toolbox == nil || h.rt.Toolbox.Subagents == nil {
			return true, "(subagents are disabled)"
		}
		if f := strings.Fields(rest); len(f) >= 2 && strings.EqualFold(f[0], "cancel") {
			out, isErr := h.rt.Toolbox.Subagents.Cancel(f[1])
			if isErr {
				return true, "error: " + out
			}
			return true, out
		}
		if strings.EqualFold(strings.TrimSpace(rest), "list") || strings.TrimSpace(rest) == "" {
			return true, h.rt.Toolbox.Subagents.FormatText()
		}
		return true, "usage: /agents | /agents list | /agents cancel <task_id>"
	case "skills":
		h.rt.RefreshSkills()
		return true, agent.FormatSkillList(h.rt.Skills, h.rt.SkillDirs())
	case "roles":
		h.rt.RefreshRoles()
		return true, agent.FormatRoleList(h.rt.Roles, h.rt.ActiveRole)
	case "role":
		if strings.TrimSpace(rest) == "" {
			r, _ := h.rt.ActiveRoleInfo()
			return true, fmt.Sprintf("current role: @%s — %s", h.rt.ActiveRole, r.Description)
		}
		if err := h.rt.SetRole(rest); err != nil {
			return true, "error: " + err.Error()
		}
		return true, "switched to role @" + h.rt.ActiveRole
	case "mode":
		if h.rt.Policy == nil {
			return true, "approval policy is disabled"
		}
		if strings.TrimSpace(rest) == "" {
			return true, "current approval mode: " + string(h.rt.Policy.Mode())
		}
		m := strings.ToLower(strings.TrimSpace(rest))
		if m != "manual" && m != "auto" {
			return true, "unknown approval mode: " + rest
		}
		h.rt.Policy.SetMode(m)
		h.rt.Config.ApprovalMode = m
		return true, "approval mode switched to: " + m
	case "model":
		if strings.TrimSpace(rest) == "" {
			return true, h.rt.ModelSummary()
		}
		fields := strings.Fields(rest)
		var err error
		if len(fields) >= 2 {
			err = h.rt.SetProvider(fields[0], fields[1])
		} else {
			err = h.rt.SetModel(fields[0])
		}
		if err != nil {
			return true, "error: " + err.Error()
		}
		return true, fmt.Sprintf("switched model to: %s / %s", h.rt.Config.Provider, h.rt.Config.Model)
	case "provider":
		if strings.TrimSpace(rest) == "" {
			return true, fmt.Sprintf("current provider: %s (%s)", h.rt.Config.Provider, h.rt.Config.BaseURL)
		}
		fields := strings.Fields(rest)
		model := ""
		if len(fields) >= 2 {
			model = fields[1]
		}
		if err := h.rt.SetProvider(fields[0], model); err != nil {
			return true, "error: " + err.Error()
		}
		return true, fmt.Sprintf("switched provider to: %s, model: %s", h.rt.Config.Provider, h.rt.Config.Model)
	case "rules":
		return true, h.rt.InstructionsSummary()
	case "trust":
		return true, h.rt.TrustCommand(rest)
	case "permission":
		return true, h.rt.PermissionCommand(rest)
	case "reasoning":
		return true, h.rt.ReasoningCommand(rest)
	case "compact":
		if h.rt.CompactNow(context.Background(), rest) {
			return true, "Compacted the conversation history (structured summary)."
		}
		return true, "History is too short or cannot be compacted."
	case "theme":
		return true, "Theme switching only applies in the TUI (/theme tokyo|amber|light)"
	case "config":
		return true, h.rt.ConfigSummary()
	case "usage":
		return true, h.rt.Agent.UsageSummary()
	case "trace":
		return true, h.rt.TraceSummary()
	case "notes":
		notes, err := h.rt.Store.List("")
		if err != nil {
			return true, "error: " + err.Error()
		}
		return true, agent.FormatNoteList(notes)
	case "policy":
		if h.rt.Policy == nil {
			return true, "approval policy is disabled"
		}
		return true, h.rt.Policy.ExportRulesSummary()
	case "tools":
		return true, h.rt.ToolSummary()
	}
	return false, ""
}
