package core

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	agenttypes "github.com/xichan96/cortex/agent/types"
	agentutils "github.com/xichan96/cortex/agent/utils"
	cortexconfig "github.com/xichan96/cortex/session/config"

	"github.com/xichan96/majortom/internal/app/agent/adapters/audit"
)

// The progress monitor itself (window, judge cadence, warn-then-stop policy,
// snapshot shape and verdict parsing) lives in cortex's agent/utils package.
// The host only supplies the judge model call and turns the monitor's verdict
// into UI notices and turn control.

// progressJudgePollingRules tightens cortex's default "verified wait" rule for
// background shells: an unbounded poll loop that keeps returning the same
// running/no-output state is not progress, even though the wait itself is
// legitimate in principle.
const progressJudgePollingRules = `

Stricter polling rules (these override the verified-wait guidance above when they conflict):
- Polling a background shell or screen with job_output/Bash status commands is NOT progress when consecutive calls keep returning the same unchanged "running"/"no output" state.
- If the recent window is dominated by such unchanged polling calls (including job_output interleaved with repeated screen/status checks), return "warn" for one corrective reminder, and "stop" if the polling continues after that warning.`

// progressJudge returns the judge model call used by the progress monitor, or
// nil when the feature is disabled (loop_judge off or an unattended run). The
// monitor is fail-open: a judge that errors or times out never stops a turn.
func (rt *Runtime) progressJudge() agentutils.ProgressJudge {
	if rt == nil || !rt.Config.LoopJudge || rt.Automated() {
		return nil
	}
	return agentutils.ProgressJudgeFunc(rt.judgeProgress)
}

// judgeProgress asks the lightweight judge model whether the turn is still
// making progress. It returns the raw verdict and reason; the monitor applies
// the warn-then-stop policy.
func (rt *Runtime) judgeProgress(ctx context.Context, snap agentutils.ProgressJudgeSnapshot) (string, string, error) {
	cfg := rt.Config
	judgeModel := strings.TrimSpace(cfg.LoopJudgeModel)
	if judgeModel == "" {
		judgeModel = strings.TrimSpace(cfg.Model)
	}
	if judgeModel == "" {
		return "", "", errors.New("progress judge: no model configured")
	}
	ccfg := lightweightLLMConfig(cfg, judgeModel, agentutils.ProgressJudgeMaxOutputToken)
	llm, err := cortexconfig.CreateLLMProvider(ccfg)
	if err != nil {
		return "", "", err
	}
	payload, err := json.Marshal(snap)
	if err != nil {
		return "", "", err
	}
	jctx, cancel := context.WithTimeout(ctx, agentutils.ProgressJudgeTimeout)
	defer cancel()
	resp, err := llm.ChatWithTools(jctx, []agenttypes.Message{
		{Role: "system", Content: agentutils.ProgressJudgeSystemPrompt + progressJudgePollingRules},
		{Role: "user", Content: string(payload)},
	}, nil)
	if err != nil {
		return "", "", err
	}
	verdict, err := agentutils.ParseProgressJudgeVerdict(resp.Content)
	if err != nil {
		return "", "", err
	}
	return verdict.Verdict, verdict.Reason, nil
}

// maybeJudgeProgress runs one judge round when the monitor says it is due and
// applies the resulting action: a warning is steered into the running turn, a
// stop cancels the turn and records the structured outcome.
func (rt *Runtime) maybeJudgeProgress(ctx context.Context, dedup *toolDedupState) {
	if rt == nil || dedup == nil || !rt.Config.LoopJudge || rt.Automated() {
		return
	}
	if ctx != nil && ctx.Err() != nil {
		return
	}
	if dedup.turnStopReason() != "" {
		return
	}
	judge := rt.progressJudge()
	if judge == nil {
		return
	}
	snap, ok := dedup.beginJudge()
	if !ok {
		return
	}
	verdict, reason, err := judge.Judge(ctx, snap)
	if err != nil {
		dedup.abortJudge()
		return
	}
	action, msg := dedup.finishJudge(verdict, reason)
	switch action {
	case agentutils.ProgressActionWarn:
		rt.emitNotice("Progress monitor: " + msg + " (sent a corrective reminder to the agent)")
		rt.steerActiveTurn(agentutils.ProgressWarningMessage(msg))
	case agentutils.ProgressActionStop:
		rt.emitNotice(msg)
		rt.logAudit(audit.AuditEntry{Event: "guard", Tool: "progress", Decision: "progress_stop", Detail: msg, Error: true})
		rt.cancelActiveTurn()
	}
}

func (rt *Runtime) emitNotice(text string) {
	if rt == nil || rt.Agent == nil {
		return
	}
	rt.Agent.emit(Event{Type: "notice", Content: text})
}

// steerActiveTurn queues a mid-turn corrective message for the next model
// iteration; it is a no-op when no turn is active.
func (rt *Runtime) steerActiveTurn(text string) {
	if rt == nil || strings.TrimSpace(text) == "" {
		return
	}
	sess, err := rt.ensureSession()
	if err != nil || sess == nil {
		return
	}
	_ = sess.TrySteer(cortexInput(text, nil))
}
