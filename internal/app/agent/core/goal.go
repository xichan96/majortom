package core

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// GoalManager manages the goal/plan state of the current session and persists it to the session file.
type GoalManager struct {
	mu    sync.Mutex
	rt    *Runtime
	state *GoalState
}

func NewGoalManager(rt *Runtime) *GoalManager {
	return &GoalManager{rt: rt}
}

func (g *GoalManager) Snapshot() *GoalState {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.state.Clone()
}

func (g *GoalManager) Load(state *GoalState) {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.state = state.Clone()
	g.mu.Unlock()
}

func (g *GoalManager) Clear() {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.state = nil
	g.mu.Unlock()
	g.saveLocked(nil)
}

func (g *GoalManager) saveLocked(state *GoalState) {
	if g == nil || g.rt == nil || g.rt.Store == nil {
		return
	}
	id := g.rt.ActiveSessionID()
	if id == "" {
		return
	}
	start := time.Now()
	err := SaveSessionGoal(g.rt.Store.Dir, id, state)
	g.rt.observeStorage("session_save_goal", time.Since(start), 0, err != nil)
}

func (g *GoalManager) persistLocked() {
	g.saveLocked(g.state)
}

// UpdatePlan creates or updates the current goal and plan.
func (g *GoalManager) UpdatePlan(args UpdatePlanArgs) (*GoalState, error) {
	if g == nil {
		return nil, fmt.Errorf("goal manager not initialized")
	}
	g.mu.Lock()
	now := time.Now().Format(time.RFC3339)
	var next *GoalState
	if g.state != nil {
		next = g.state.Clone()
	} else {
		next = &GoalState{CreatedAt: now}
	}
	goal := strings.TrimSpace(args.Goal)
	if goal != "" {
		next.Goal = goal
	}
	if strings.TrimSpace(next.Goal) == "" {
		g.mu.Unlock()
		return nil, fmt.Errorf("goal must not be empty")
	}
	if args.Steps != nil {
		steps := make([]PlanStep, 0, len(args.Steps))
		for _, st := range args.Steps {
			title := strings.TrimSpace(st.Title)
			if title == "" {
				continue
			}
			id := strings.TrimSpace(st.ID)
			if id == "" {
				id = fmt.Sprintf("s%d", len(steps)+1)
			}
			status := normalizeStepStatus(st.Status)
			if strings.TrimSpace(st.Status) == "" {
				status = "pending"
			}
			steps = append(steps, PlanStep{ID: id, Title: title, Status: status, Detail: strings.TrimSpace(st.Detail)})
		}
		next.Steps = steps
	}
	if args.Constraints != nil {
		next.Constraints = cleanStrings(args.Constraints)
	}
	if args.Risks != nil {
		next.Risks = cleanStrings(args.Risks)
	}
	if args.Verification != nil {
		next.Verification = cleanStrings(args.Verification)
	}
	if args.BudgetSteps > 0 {
		next.BudgetSteps = args.BudgetSteps
	}
	status := normalizeGoalStatus(args.Status)
	if status == "" {
		allDone := len(next.Steps) > 0
		hasProgress := false
		for _, st := range next.Steps {
			if st.Status == "in_progress" {
				hasProgress = true
			}
			if st.Status != "completed" && st.Status != "cancelled" {
				allDone = false
			}
		}
		switch {
		case allDone:
			status = "completed"
		case hasProgress:
			status = "executing"
		case g.rt != nil && g.rt.PlanMode():
			status = "awaiting_approval"
		default:
			status = "executing"
		}
	}
	next.Status = status
	next.UpdatedAt = now
	g.state = next
	snap := next.Clone()
	g.persistLocked()
	g.mu.Unlock()

	if g.rt != nil {
		g.rt.afterGoalUpdate(snap)
	}
	return snap, nil
}

func cleanStrings(in []string) []string {
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func (g *GoalManager) SetStatus(status string) *GoalState {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state == nil {
		return nil
	}
	if st := normalizeGoalStatus(status); st != "" {
		g.state.Status = st
		if st == "executing" && g.state.ApprovedAt == "" {
			g.state.ApprovedAt = time.Now().Format(time.RFC3339)
		}
		g.state.UpdatedAt = time.Now().Format(time.RFC3339)
		g.persistLocked()
	}
	return g.state.Clone()
}

// Approve approves the plan and enters executing; recovering from blocked resets the used step budget.
func (g *GoalManager) Approve(resetBudget bool) *GoalState {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state == nil {
		return nil
	}
	g.state.Status = "executing"
	if resetBudget {
		g.state.UsedSteps = 0
	}
	g.state.ApprovedAt = time.Now().Format(time.RFC3339)
	g.state.UpdatedAt = time.Now().Format(time.RFC3339)
	g.persistLocked()
	return g.state.Clone()
}

// BeginStep records one model step; over budget it returns allowed=false and marks the goal blocked.
func (g *GoalManager) BeginStep() (used, budget int, allowed bool) {
	if g == nil {
		return 0, 0, true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state == nil {
		return 0, 0, true
	}
	if g.state.Status == "completed" || g.state.Status == "cancelled" {
		return g.state.UsedSteps, g.state.BudgetSteps, true
	}
	budget = g.state.BudgetSteps
	if budget > 0 && g.state.UsedSteps >= budget {
		g.state.Status = "blocked"
		g.state.UpdatedAt = time.Now().Format(time.RFC3339)
		g.persistLocked()
		return g.state.UsedSteps, budget, false
	}
	g.state.UsedSteps++
	g.state.UpdatedAt = time.Now().Format(time.RFC3339)
	g.persistLocked()
	return g.state.UsedSteps, budget, true
}

// RenderPlanContext renders the goal state text injected into the system prompt.
func (g *GoalManager) RenderPlanContext() string {
	st := g.Snapshot()
	if st == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("# Current goal and plan state\n")
	b.WriteString(st.FormatMarkdown())
	b.WriteString("\nKeep updating step status (pending/in_progress/completed/blocked/cancelled) and the goal status with the update_plan tool.")
	return b.String()
}

// PlanMode reports whether Plan mode is active.
func (rt *Runtime) PlanMode() bool {
	if rt == nil {
		return false
	}
	return rt.planMode
}

// SetPlanMode toggles Plan mode and syncs it to host state; the next turn recreates the cortex session
// so the new tool allowlist and prompt take effect.
func (rt *Runtime) SetPlanMode(on bool) {
	if rt == nil {
		return
	}
	rt.planMode = on
	if rt.Toolbox != nil {
		rt.Toolbox.PlanMode = on
	}
	rt.closeActiveSession()
}

// PlanCommand handles /plan [status|show|on|off|approve|cancel].
func (rt *Runtime) PlanCommand(rest string) (output string, continuePrompt string) {
	sub := ""
	fields := strings.Fields(strings.TrimSpace(rest))
	if len(fields) > 0 {
		sub = strings.ToLower(fields[0])
	}
	var goal *GoalState
	if rt.Goal != nil {
		goal = rt.Goal.Snapshot()
	}
	switch sub {
	case "", "status":
		mode := "off"
		if rt.PlanMode() {
			mode = "on"
		}
		if goal == nil {
			return fmt.Sprintf("Plan mode: %s\nNo goal or plan yet.\nusage: /plan on|off|show|approve|cancel", mode), ""
		}
		return fmt.Sprintf("Plan mode: %s\n%s", mode, goal.FormatMarkdown()), ""
	case "show":
		if goal == nil {
			return "(no plan or goal yet)", ""
		}
		return goal.FormatMarkdown(), ""
	case "on":
		rt.SetPlanMode(true)
		return "Plan mode is on: investigate read-only and produce a plan with update_plan; mutating tools will not run until approved. Use /plan approve to approve execution.", ""
	case "off":
		rt.SetPlanMode(false)
		return "Plan mode is off.", ""
	case "approve":
		if goal == nil {
			return "There is no plan to approve.", ""
		}
		if goal.Status != "awaiting_approval" && goal.Status != "planning" && goal.Status != "paused" && goal.Status != "blocked" {
			return fmt.Sprintf("The current plan status is %s; no approval needed.", goal.Status), ""
		}
		resetBudget := goal.Status == "blocked"
		rt.SetPlanMode(false)
		updated := rt.Goal.Approve(resetBudget)
		prompt := "The plan has been approved, start executing."
		if updated != nil {
			prompt += "\n\n" + updated.FormatMarkdown() + "\n\nKeep step status updated with update_plan while executing, and set the status to completed when done."
		}
		return "Plan approved, starting execution.\n" + goal.FormatMarkdown(), prompt
	case "cancel":
		if goal == nil {
			rt.SetPlanMode(false)
			return "Plan mode cancelled.", ""
		}
		rt.SetPlanMode(false)
		rt.Goal.SetStatus("cancelled")
		return "Plan cancelled.", ""
	default:
		return "usage: /plan [status|show|on|off|approve|cancel]", ""
	}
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
