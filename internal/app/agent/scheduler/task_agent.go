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
	// Non-interactive approver: a scheduled run has no browser attached, so the WebSocket
	// approver would block until timeout. Only this per-session runtime is affected.
	srt, err := rt.NewIsolatedRuntime(task.Config.SessionID, task.Config.Model, task.Config.PermissionProfile, task.Config.MaxSteps, allowAllApprover{}, true)
	if err != nil {
		return Run{}, err
	}
	defer srt.Close()

	var out strings.Builder
	srt.Agent.OnEvent = func(ev agent.Event) {
		if ev.Type == "assistant" {
			out.WriteString(ev.Content)
		}
	}
	err = srt.Agent.RunTurnWithAttachments(ctx, task.Config.Instruction, nil)
	return Run{Output: out.String()}, err
}
