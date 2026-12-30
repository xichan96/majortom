package core

import (
	"unicode/utf8"

	"github.com/xichan96/majortom/internal/app/agent/adapters/hooks"
)

const (
	HooksBeforeTool     = hooks.HookBeforeTool
	HooksAfterTool      = hooks.HookAfterTool
	HooksBeforeApproval = hooks.HookBeforeApproval
	HooksSessionStart   = hooks.HookSessionStart
	HooksSessionEnd     = hooks.HookSessionEnd

	HooksTurnStart            = hooks.HookTurnStart
	HooksTurnEnd              = hooks.HookTurnEnd
	HooksTurnError            = hooks.HookTurnError
	HooksApprovalWaiting      = hooks.HookApprovalWaiting
	HooksPlanAwaitingApproval = hooks.HookPlanAwaitingApproval
	HooksGoalCompleted        = hooks.HookGoalCompleted
	HooksQuestionWaiting      = hooks.HookQuestionWaiting
)

func clipUTF8(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	return string([]rune(s)[:maxRunes]) + "…"
}

func clipRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

func clipMiddle(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	half := max / 2
	return s[:half] + "...\n" + s[len(s)-half:]
}
