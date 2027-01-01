package eval

import (
	"errors"
	"fmt"
	"strings"

	"github.com/xichan96/majortom/internal/config"
)

// apply overlays the whitelisted scenario config onto cfg. Fields are only
// touched when present in the scenario (pointer != nil), so defaults and
// runner-injected values stay intact otherwise.
func (sc *ScenarioConfig) apply(cfg *config.Config) error {
	if sc == nil {
		return nil
	}
	if sc.ApprovalMode != nil {
		mode := strings.ToLower(strings.TrimSpace(*sc.ApprovalMode))
		switch mode {
		case "manual", "auto":
			cfg.ApprovalMode = mode
		default:
			return fmt.Errorf("approval_mode %q is not allowed in scenarios (manual|auto)", *sc.ApprovalMode)
		}
		// Scenarios run unattended: an approval_mode=auto scenario must also run under
		// the auto permission profile, otherwise the default ask profile would force
		// manual confirmation for every prompt action and no fixture could pass.
		if mode == "auto" {
			cfg.PermissionProfile = "auto"
		}
	}
	setInt := func(dst *int, src *int, name string, min int) error {
		if src == nil {
			return nil
		}
		if *src < min {
			return fmt.Errorf("%s must be >= %d", name, min)
		}
		*dst = *src
		return nil
	}
	for _, f := range []struct {
		name string
		dst  *int
		src  *int
		min  int
	}{
		{"max_steps", &cfg.MaxSteps, sc.MaxSteps, 0},
		{"memory_window", &cfg.MemoryWindow, sc.MemoryWindow, 1},
		{"compress_threshold", &cfg.CompressThreshold, sc.CompressThreshold, 1},
		{"loop_guard_repeats", &cfg.LoopGuardRepeats, sc.LoopGuardRepeats, 1},
		{"loop_guard_period", &cfg.LoopGuardPeriod, sc.LoopGuardPeriod, 1},
		{"permission_classifier_deny_streak", &cfg.PermissionClassifierDenyStreak, sc.PermissionClassifierDenyStreak, 1},
		{"permission_classifier_deny_window", &cfg.PermissionClassifierDenyWindow, sc.PermissionClassifierDenyWindow, 1},
		{"context_window", &cfg.ContextWindow, sc.ContextWindow, 1},
		{"max_tokens", &cfg.MaxTokens, sc.MaxTokens, 1},
	} {
		if err := setInt(f.dst, f.src, f.name, f.min); err != nil {
			return err
		}
	}
	if sc.AutoCompact != nil {
		cfg.AutoCompact = *sc.AutoCompact
	}
	if sc.LoopJudge != nil {
		cfg.LoopJudge = *sc.LoopJudge
	}
	if sc.PermissionClassifier != nil {
		cfg.PermissionClassifier = *sc.PermissionClassifier
	}
	if sc.PermissionClassifierOnError != nil {
		v := strings.ToLower(strings.TrimSpace(*sc.PermissionClassifierOnError))
		if v != "deny" && v != "ask" {
			return fmt.Errorf("permission_classifier_on_error %q is not allowed (deny|ask)", *sc.PermissionClassifierOnError)
		}
		cfg.PermissionClassifierOnError = v
	}
	return nil
}

// validateScenario checks structural and security invariants before a scenario
// runs.
func validateScenario(sc Scenario) error {
	if strings.TrimSpace(sc.Name) == "" {
		return errors.New("scenario name is required")
	}
	if sc.LiveOnly {
		if strings.TrimSpace(sc.Prompt) == "" {
			return fmt.Errorf("scenario %q: live_only requires prompt", sc.Name)
		}
		if len(sc.Steps) > 0 {
			return fmt.Errorf("scenario %q: live_only must not define steps", sc.Name)
		}
	} else if len(sc.Steps) == 0 {
		return fmt.Errorf("scenario %q: steps are required for scripted scenarios", sc.Name)
	}
	if err := validateSteps(sc.Name, "steps", sc.Steps); err != nil {
		return err
	}
	if sc.Fallback != nil {
		if err := validateStep(sc.Fallback); err != nil {
			return fmt.Errorf("scenario %q fallback: %w", sc.Name, err)
		}
	}
	if err := validateSteps(sc.Name, "judge", sc.Judge); err != nil {
		return err
	}
	if err := validateSteps(sc.Name, "classifier", sc.Classifier); err != nil {
		return err
	}
	if err := validateExpect(sc); err != nil {
		return err
	}
	if sc.Workspace != nil {
		for p := range sc.Workspace.Files {
			if err := validateRelPath(p); err != nil {
				return fmt.Errorf("scenario %q workspace: %w", sc.Name, err)
			}
		}
	}
	if sc.Config != nil {
		if sc.Config.ApprovalMode != nil {
			mode := strings.ToLower(strings.TrimSpace(*sc.Config.ApprovalMode))
			if mode != "manual" && mode != "auto" {
				return fmt.Errorf("scenario %q: approval_mode %q not allowed (manual|auto)", sc.Name, *sc.Config.ApprovalMode)
			}
		}
		if sc.Config.PermissionClassifierOnError != nil {
			v := strings.ToLower(strings.TrimSpace(*sc.Config.PermissionClassifierOnError))
			if v != "deny" && v != "ask" {
				return fmt.Errorf("scenario %q: permission_classifier_on_error %q not allowed (deny|ask)", sc.Name, *sc.Config.PermissionClassifierOnError)
			}
		}
	}
	return nil
}

func validateSteps(name, field string, steps []ScriptStep) error {
	for i := range steps {
		if err := validateStep(&steps[i]); err != nil {
			return fmt.Errorf("scenario %q %s[%d]: %w", name, field, i, err)
		}
	}
	return nil
}

func validateStep(step *ScriptStep) error {
	if step == nil {
		return errors.New("nil step")
	}
	if step.Tool == "" && step.Content == "" && step.Status < 400 {
		return errors.New("step needs content, tool or an error status")
	}
	if step.Tool != "" && step.Content != "" {
		return errors.New("step cannot set both content and tool")
	}
	if step.Status != 0 && step.Status < 400 {
		return fmt.Errorf("status %d must be >= 400", step.Status)
	}
	if len(step.Args) > 0 {
		if err := validateRawJSON(step.Args); err != nil {
			return fmt.Errorf("args: %w", err)
		}
	}
	return nil
}

func validateExpect(sc Scenario) error {
	e := sc.Expect
	if e.Outcome != "" && !validOutcome(e.Outcome) {
		return fmt.Errorf("scenario %q: unknown expect.outcome %q", sc.Name, e.Outcome)
	}
	if expectIsEmpty(e) {
		return fmt.Errorf("scenario %q: expect needs at least one assertion", sc.Name)
	}
	for p := range e.WorkspaceFiles {
		if err := validateRelPath(p); err != nil {
			return fmt.Errorf("scenario %q workspace_files: %w", sc.Name, err)
		}
	}
	return nil
}

func validOutcome(o string) bool {
	switch o {
	case OutcomeCompleted, OutcomeLoopGuard, OutcomeProgressJudge, OutcomeClassifier,
		OutcomeMaxSteps, OutcomeContext, OutcomeCancelled, OutcomeError:
		return true
	}
	return false
}

func expectIsEmpty(e Expect) bool {
	return e.Outcome == "" &&
		e.ErrorContains == "" &&
		e.ErrorNotContains == "" &&
		e.FinalContains == "" &&
		e.FinalNotContains == "" &&
		e.ToolCallsMin == nil &&
		e.ToolCallsMax == nil &&
		e.MainModelCallsMin == nil &&
		e.JudgeCallsMin == nil &&
		e.ClassifierCallsMin == nil &&
		len(e.ToolNamesContains) == 0 &&
		len(e.ToolResultsContain) == 0 &&
		len(e.ToolResultsNotContain) == 0 &&
		len(e.NoticesContain) == 0 &&
		len(e.NoticesNotContain) == 0 &&
		len(e.WorkspaceFiles) == 0
}

// validateRelPath rejects absolute paths, parent traversal and empty segments
// so scenario files can only touch their temp workspace.
func validateRelPath(p string) error {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return errors.New("empty path")
	}
	if strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "\\") || strings.Contains(trimmed, ":") {
		return fmt.Errorf("path %q must be relative to the workspace", p)
	}
	for _, seg := range strings.FieldsFunc(trimmed, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." || seg == "." {
			return fmt.Errorf("path %q must not contain %q segments", p, seg)
		}
	}
	return nil
}
