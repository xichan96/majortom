// Package prompt builds the majortom agent system prompt.
//
// The factory-level base prompt only describes generic tool usage and behavior
// guidelines; session-level content such as roles, workspace rules, and Plan
// mode is appended via Session ExtraSystemPrompt.
package prompt

import (
	_ "embed"
	"strings"
)

// All prompt text is embedded from Markdown files in this directory, so no
// prompt prose lives in Go source.
var (
	//go:embed base_system_prompt.md
	baseSystemPrompt string

	//go:embed plan_mode.md
	planModePrompt string

	//go:embed subagent_hint.md
	subagentHint string

	//go:embed role_header.md
	roleHeader string

	//go:embed role_skills.md
	roleSkillsTpl string
)

// Build returns the factory-level base system prompt.
func Build(_ string) string { return strings.TrimSpace(baseSystemPrompt) }

// SessionExtra assembles the session-level appended prompt: role persona, role
// default skills, workspace rules, Plan mode instructions, and current plan state.
func SessionExtra(roleName, rolePrompt string, roleSkills []string, rules string, planMode bool, planContext string) string {
	var b strings.Builder
	if strings.TrimSpace(rolePrompt) != "" {
		if strings.TrimSpace(roleName) != "" {
			b.WriteString(strings.ReplaceAll(roleHeader, "{{ROLE}}", roleName))
		}
		b.WriteString(strings.TrimSpace(rolePrompt))
	}
	if len(roleSkills) > 0 {
		b.WriteString("\n\n")
		b.WriteString(strings.ReplaceAll(roleSkillsTpl, "{{SKILLS}}", strings.Join(roleSkills, ", ")))
	}
	if strings.TrimSpace(rules) != "" {
		b.WriteString("\n\n")
		b.WriteString(strings.TrimSpace(rules))
	}
	if planMode {
		b.WriteString("\n\n")
		b.WriteString(strings.TrimSpace(planModePrompt))
	}
	if strings.TrimSpace(planContext) != "" {
		b.WriteString("\n\n")
		b.WriteString(strings.TrimSpace(planContext))
	}
	return strings.TrimSpace(b.String())
}

// SubagentHint returns the host hint appended to the end of the subagent control
// tool description.
func SubagentHint() string { return strings.TrimSpace(subagentHint) }
