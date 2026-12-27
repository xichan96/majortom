package scheduler

import (
	"context"
	"errors"
	"strings"

	"github.com/xichan96/majortom/internal/app/agent"
)

func init() {
	register(TypeAgentRun, runAgentTask)
}

// runAgentTask executes one agent.task run in its own per-session runtime
// (docs/adr/0004-scheduled-tasks.md §8).
//
// The runtime is a fresh NewSessionRuntime so the host's Agent.OnEvent callback (a single
// global slot) is never shared with an interactive session, and the approver is replaced
// only on this runtime.
func runAgentTask(ctx context.Context, task *Task, env *runEnv) (Run, error) {
	if env == nil || env.rt == nil {
		return Run{}, errors.New("agent runtime not available")
	}
	rt := env.rt
	sessionID := strings.TrimSpace(task.Config.SessionID)
	if sessionID == "" {
		id, err := agent.NewEmptySession(rt.Store)
		if err != nil {
			return Run{}, err
		}
		sessionID = id
	}
	srt, err := agent.NewSessionRuntime(rt, sessionID)
	if err != nil {
		return Run{}, err
	}
	defer srt.Close()

	if m := strings.TrimSpace(task.Config.Model); m != "" {
		srt.Config.Model = m
	}
	if task.Config.MaxSteps > 0 {
		srt.Config.MaxSteps = task.Config.MaxSteps
	}
	if p := task.Config.PermissionProfile; p != "" {
		if err := srt.SetPermissionProfile(p); err != nil {
			return Run{}, err
		}
	}
	// Non-interactive approver: a scheduled run has no browser attached, so the WebSocket
	// approver would block until timeout. Only this per-session runtime is affected.
	srt.SetApprover(allowAllApprover{})

	var out strings.Builder
	srt.Agent.OnEvent = func(ev agent.Event) {
		if ev.Type == "assistant" {
			out.WriteString(ev.Content)
		}
	}
	err = srt.Agent.RunTurnWithAttachments(ctx, task.Config.Instruction, nil)
	return Run{Output: out.String()}, err
}
