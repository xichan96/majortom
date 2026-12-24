// Package appdto 放置跨 domain 共享的领域 DTO 与状态类型。
package appdto

import (
	"fmt"
	"strings"

	"github.com/xichan96/majortom/internal/pkg/util"
)

// PlanStep 是目标计划中的一个步骤。
type PlanStep struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"` // pending / in_progress / completed / blocked / cancelled
	Detail string `json:"detail,omitempty"`
}

// GoalState 是持久化的任务目标、计划与预算状态。
type GoalState struct {
	Goal         string     `json:"goal"`
	Status       string     `json:"status"` // planning / awaiting_approval / executing / blocked / completed / cancelled / paused
	Steps        []PlanStep `json:"steps,omitempty"`
	Constraints  []string   `json:"constraints,omitempty"`
	Risks        []string   `json:"risks,omitempty"`
	Verification []string   `json:"verification,omitempty"`
	BudgetSteps  int        `json:"budget_steps,omitempty"`
	UsedSteps    int        `json:"used_steps,omitempty"`
	CreatedAt    string     `json:"created_at"`
	UpdatedAt    string     `json:"updated_at"`
	ApprovedAt   string     `json:"approved_at,omitempty"`
}

func (g *GoalState) Clone() *GoalState {
	if g == nil {
		return nil
	}
	cp := *g
	cp.Steps = append([]PlanStep(nil), g.Steps...)
	cp.Constraints = append([]string(nil), g.Constraints...)
	cp.Risks = append([]string(nil), g.Risks...)
	cp.Verification = append([]string(nil), g.Verification...)
	return &cp
}

func normalizeGoalStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "planning", "awaiting_approval", "executing", "blocked", "completed", "cancelled", "paused":
		return strings.ToLower(strings.TrimSpace(s))
	}
	return ""
}

func normalizeStepStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "pending", "in_progress", "completed", "blocked", "cancelled":
		return strings.ToLower(strings.TrimSpace(s))
	}
	return "pending"
}

func stepIcon(status string) string {
	switch status {
	case "completed":
		return "✓"
	case "in_progress":
		return "↻"
	case "blocked":
		return "!"
	case "cancelled":
		return "×"
	default:
		return "○"
	}
}

func statusIcon(status string) string {
	switch status {
	case "completed":
		return "✓"
	case "executing":
		return "↻"
	case "awaiting_approval", "planning":
		return "◆"
	case "blocked":
		return "!"
	case "cancelled":
		return "×"
	default:
		return "•"
	}
}

// Progress 返回完成步骤数/总步骤数。
func (g *GoalState) Progress() (done, total int) {
	if g == nil {
		return 0, 0
	}
	for _, st := range g.Steps {
		if st.Status == "completed" {
			done++
		}
	}
	return done, len(g.Steps)
}

// FormatMarkdown 返回人类可读的计划/目标卡片文本。
func (g *GoalState) FormatMarkdown() string {
	if g == nil {
		return "（当前没有计划或目标）"
	}
	var b strings.Builder
	status := g.Status
	if status == "" {
		status = "planning"
	}
	fmt.Fprintf(&b, "%s 目标: %s  [%s]\n", statusIcon(status), g.Goal, status)
	if done, total := g.Progress(); total > 0 {
		fmt.Fprintf(&b, "进度: %d/%d 步", done, total)
		if g.BudgetSteps > 0 {
			fmt.Fprintf(&b, " · 预算: %d/%d 模型步", g.UsedSteps, g.BudgetSteps)
		}
		b.WriteString("\n")
	} else if g.BudgetSteps > 0 {
		fmt.Fprintf(&b, "预算: %d/%d 模型步\n", g.UsedSteps, g.BudgetSteps)
	}
	if len(g.Steps) > 0 {
		b.WriteString("步骤:\n")
		for _, st := range g.Steps {
			fmt.Fprintf(&b, "  %s %s. %s", stepIcon(st.Status), st.ID, st.Title)
			if st.Status != "" {
				fmt.Fprintf(&b, " [%s]", st.Status)
			}
			if strings.TrimSpace(st.Detail) != "" {
				fmt.Fprintf(&b, " — %s", st.Detail)
			}
			b.WriteString("\n")
		}
	}
	if len(g.Constraints) > 0 {
		b.WriteString("约束:\n")
		for _, c := range g.Constraints {
			fmt.Fprintf(&b, "  - %s\n", c)
		}
	}
	if len(g.Risks) > 0 {
		b.WriteString("风险:\n")
		for _, r := range g.Risks {
			fmt.Fprintf(&b, "  - %s\n", r)
		}
	}
	if len(g.Verification) > 0 {
		b.WriteString("验证:\n")
		for _, v := range g.Verification {
			fmt.Fprintf(&b, "  - %s\n", v)
		}
	}
	if status == "awaiting_approval" {
		b.WriteString("等待确认: /plan approve 批准执行 · /plan cancel 取消")
	}
	return strings.TrimRight(b.String(), "\n")
}

// CompactLine 返回 footer 用的一行摘要。
func (g *GoalState) CompactLine() string {
	if g == nil || strings.TrimSpace(g.Goal) == "" {
		return ""
	}
	status := g.Status
	if status == "" {
		status = "planning"
	}
	line := fmt.Sprintf("%s %s [%s", statusIcon(status), util.ClipRunes(g.Goal, 40), status)
	if done, total := g.Progress(); total > 0 {
		line += fmt.Sprintf(" %d/%d", done, total)
	}
	if g.BudgetSteps > 0 {
		line += fmt.Sprintf(" · %d/%d", g.UsedSteps, g.BudgetSteps)
	}
	return line + "]"
}

// UpdatePlanArgs 是 update_plan 工具的参数结构。
type UpdatePlanArgs struct {
	Goal         string     `json:"goal"`
	Status       string     `json:"status"`
	Steps        []PlanStep `json:"steps"`
	Constraints  []string   `json:"constraints"`
	Risks        []string   `json:"risks"`
	Verification []string   `json:"verification"`
	BudgetSteps  int        `json:"budget_steps"`
}

// SubagentInfo 是供 TUI/服务端面板展示的任务快照。
type SubagentInfo struct {
	TaskID         string   `json:"task_id"`
	TaskName       string   `json:"task_name"`
	Agent          string   `json:"agent"`
	Task           string   `json:"task,omitempty"`
	Status         string   `json:"status"`
	Progress       string   `json:"progress,omitempty"`
	Output         string   `json:"output,omitempty"`
	Error          string   `json:"error,omitempty"`
	StartedAtMS    int64    `json:"started_at_ms"`
	UpdatedAtMS    int64    `json:"updated_at_ms"`
	DurationMS     int64    `json:"duration_ms"`
	WorktreePath   string   `json:"worktree_path,omitempty"`
	WorktreeBranch string   `json:"worktree_branch,omitempty"`
	DiffStat       string   `json:"diff_stat,omitempty"`
	ChangedFiles   []string `json:"changed_files,omitempty"`
}

// SubagentEnvelope 是 delegate_to_agent 的结构化返回。
type SubagentEnvelope struct {
	Agent          string   `json:"agent"`
	TaskID         string   `json:"task_id,omitempty"`
	Status         string   `json:"status"`
	Output         string   `json:"output,omitempty"`
	Error          string   `json:"error,omitempty"`
	DurationMS     int64    `json:"duration_ms"`
	TimestampMS    int64    `json:"timestamp_ms"`
	TimedOut       bool     `json:"timed_out,omitempty"`
	WorktreePath   string   `json:"worktree_path,omitempty"`
	WorktreeBranch string   `json:"worktree_branch,omitempty"`
	DiffStat       string   `json:"diff_stat,omitempty"`
	ChangedFiles   []string `json:"changed_files,omitempty"`
}
