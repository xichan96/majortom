package eval

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/xichan96/majortom/internal/app/agent/core"
	"github.com/xichan96/majortom/internal/config"
)

// Options configures an eval run.
type Options struct {
	// Dir optionally adds external scenarios from this directory.
	Dir string
	// Name filters scenarios by name substring.
	Name string
	// Tag filters scenarios by tag.
	Tag string
	// Live enables live_only scenarios and uses LiveConfig for the provider.
	Live bool
	// Timeout overrides the per-scenario timeout (default 30s scripted, 5m live).
	Timeout time.Duration
	// LiveConfig supplies provider/model/API key for live runs.
	LiveConfig *config.Config
}

const (
	defaultScriptedTimeout = 30 * time.Second
	defaultLiveTimeout     = 5 * time.Minute
)

// Run loads and executes the selected scenarios, returning a report. The
// caller prints it; Run does not treat failed scenarios as a Go error.
func Run(ctx context.Context, opts Options) (*Report, error) {
	scenarios, err := LoadScenarios(opts.Dir, opts.Name, opts.Tag)
	if err != nil {
		return nil, err
	}
	if opts.Live && opts.LiveConfig == nil {
		return nil, errors.New("live eval requires a provider config")
	}
	home, err := os.MkdirTemp("", "mjt-eval-home-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(home)
	restore := isolateEnv(home)
	defer restore()

	mode := "scripted"
	if opts.Live {
		mode = "live"
	}
	report := &Report{
		Schema:                ReportSchema,
		ScenarioSchemaVersion: ScenarioSchemaVersion,
		RunnerVersion:         RunnerVersion,
		GeneratedAt:           time.Now().UTC().Format(time.RFC3339),
		Mode:                  mode,
	}
	if opts.Live && opts.LiveConfig != nil {
		report.Model = opts.LiveConfig.Model
	}
	started := time.Now()
	for _, sc := range scenarios {
		if sc.LiveOnly && !opts.Live {
			report.Results = append(report.Results, Result{
				Name: sc.Name, Description: sc.Description, Tags: sc.Tags, Skipped: true,
			})
			continue
		}
		report.Results = append(report.Results, RunScenario(ctx, sc, opts))
	}
	report.Summary = summarize(report.Results, time.Since(started))
	return report, nil
}

// RunScenario executes a single scenario and evaluates its assertions.
func RunScenario(ctx context.Context, sc Scenario, opts Options) Result {
	res := Result{Name: sc.Name, Description: sc.Description, Tags: sc.Tags}
	start := time.Now()
	root, err := os.MkdirTemp("", "mjt-eval-*")
	if err != nil {
		res.Failures = []string{"temp dir: " + err.Error()}
		return res
	}
	defer os.RemoveAll(root)
	ws := filepath.Join(root, "workspace")
	dataDir := filepath.Join(root, "data")
	if err := os.MkdirAll(ws, 0o700); err != nil {
		res.Failures = []string{"workspace dir: " + err.Error()}
		return res
	}
	if err := seedWorkspace(ws, sc.Workspace); err != nil {
		res.Failures = []string{"seed workspace: " + err.Error()}
		return res
	}
	fake := newFakeLLM(sc, ws)
	defer fake.close()

	cfg, err := buildConfig(sc, opts, fake.baseURL(), dataDir)
	if err != nil {
		res.Failures = []string{"config: " + err.Error()}
		return res
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		if opts.Live {
			timeout = defaultLiveTimeout
		} else {
			timeout = defaultScriptedTimeout
		}
	}
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	rt, err := core.NewRuntime(core.Options{
		Config:     cfg,
		ConfigPath: filepath.Join(dataDir, "config.toml"),
		Workspace:  ws,
		Out:        io.Discard,
	})
	if err != nil {
		res.Failures = []string{"runtime: " + err.Error()}
		return res
	}
	defer rt.Close()

	var ev collected
	rt.Agent.OnEvent = ev.observe
	prompt := strings.TrimSpace(sc.Prompt)
	if prompt == "" {
		prompt = "eval scenario: " + sc.Name
	}
	runErr := rt.Agent.RunTurn(tctx, prompt)
	ev.finish(rt.Agent)

	view := ev.snapshot()
	res.Metrics = Metrics{
		DurationMS:     time.Since(start).Milliseconds(),
		ToolCalls:      view.toolCalls,
		NoticeCount:    len(view.notices),
		SteerCount:     countSteers(view.notices),
		AssistantChars: len(view.assistant),
	}
	if !opts.Live {
		main, judge, classifier := fake.counts()
		res.Metrics.MainModelCalls = main
		res.Metrics.JudgeCalls = judge
		res.Metrics.ClassifierCalls = classifier
	}
	if runErr != nil {
		res.Error = runErr.Error()
	}
	res.Outcome = string(view.result.Outcome)
	res.Failures = append(evaluate(sc, view, ws, runErr), evaluateMetrics(sc.Expect, res.Metrics)...)
	res.Passed = len(res.Failures) == 0
	return res
}

func evaluateMetrics(e Expect, m Metrics) []string {
	var failures []string
	if e.MainModelCallsMin != nil && m.MainModelCalls < *e.MainModelCallsMin {
		failures = append(failures, fmt.Sprintf("main_model_calls = %d, want >= %d", m.MainModelCalls, *e.MainModelCallsMin))
	}
	if e.JudgeCallsMin != nil && m.JudgeCalls < *e.JudgeCallsMin {
		failures = append(failures, fmt.Sprintf("judge_calls = %d, want >= %d", m.JudgeCalls, *e.JudgeCallsMin))
	}
	if e.ClassifierCallsMin != nil && m.ClassifierCalls < *e.ClassifierCallsMin {
		failures = append(failures, fmt.Sprintf("classifier_calls = %d, want >= %d", m.ClassifierCalls, *e.ClassifierCallsMin))
	}
	return failures
}

func buildConfig(sc Scenario, opts Options, fakeBaseURL, dataDir string) (config.Config, error) {
	var cfg config.Config
	if opts.Live && opts.LiveConfig != nil {
		cfg = *opts.LiveConfig
		cfg.Hooks = nil
		cfg.MCP = nil
		cfg.PermissionProfile = ""
	} else {
		// LoadFileConfig returns the built-in defaults when the file is absent;
		// using the temp data-dir path keeps MAJORTOM_* env overrides out.
		var err error
		cfg, err = config.LoadFileConfig(filepath.Join(dataDir, "missing-config.toml"))
		if err != nil {
			return cfg, err
		}
		cfg.Provider = "openai"
		cfg.BaseURL = fakeBaseURL
		cfg.APIKey = "eval"
		cfg.Model = fakeMainModel
		cfg.LoopJudgeModel = fakeJudgeModel
		cfg.PermissionClassifierModel = fakeClassifierModel
	}
	if err := sc.Config.apply(&cfg); err != nil {
		return cfg, err
	}
	cfg.DataDir = dataDir
	cfg.Telemetry = "off"
	return cfg, nil
}

func seedWorkspace(ws string, spec *WorkspaceSpec) error {
	if spec == nil {
		return nil
	}
	for rel, content := range spec.Files {
		if err := validateRelPath(rel); err != nil {
			return err
		}
		path := filepath.Join(ws, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// collected accumulates Agent events. Observe may be called from tool
// goroutines while the input loop emits concurrently, so all access is locked.
type collected struct {
	mu                sync.Mutex
	assistantDeltas   strings.Builder
	assistantSegments strings.Builder
	toolCalls         int
	toolNames         []string
	toolResults       []string
	notices           []string
	result            core.TurnResult
}

type collectedView struct {
	assistant   string
	toolCalls   int
	toolNames   []string
	toolResults []string
	notices     []string
	result      core.TurnResult
}

func (c *collected) observe(ev core.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch ev.Type {
	case "assistant_delta":
		c.assistantDeltas.WriteString(ev.Content)
	case "assistant":
		c.assistantSegments.WriteString(ev.Content)
	case "tool_call":
		c.toolCalls++
		c.toolNames = append(c.toolNames, ev.ToolName)
	case "tool_result":
		c.toolResults = append(c.toolResults, ev.Content)
	case "notice":
		c.notices = append(c.notices, ev.Content)
	}
}

func (c *collected) finish(ag *core.Agent) {
	if ag == nil {
		return
	}
	res := ag.LastTurnResult()
	c.mu.Lock()
	c.result = res
	c.mu.Unlock()
}

func (c *collected) snapshot() collectedView {
	c.mu.Lock()
	defer c.mu.Unlock()
	final := c.assistantDeltas.String()
	if strings.TrimSpace(final) == "" {
		final = c.assistantSegments.String()
	}
	return collectedView{
		assistant:   final,
		toolCalls:   c.toolCalls,
		toolNames:   append([]string(nil), c.toolNames...),
		toolResults: append([]string(nil), c.toolResults...),
		notices:     append([]string(nil), c.notices...),
		result:      c.result,
	}
}

func countSteers(notices []string) int {
	n := 0
	for _, notice := range notices {
		if strings.Contains(notice, "[loop-guard]") || strings.Contains(notice, "[progress-monitor]") || strings.Contains(notice, "[guard]") {
			n++
		}
	}
	return n
}

func summarize(results []Result, elapsed time.Duration) Summary {
	s := Summary{Total: len(results), DurationMS: elapsed.Milliseconds(), ByTag: map[string]TagSummary{}}
	for _, r := range results {
		if r.Skipped {
			s.Skipped++
			continue
		}
		if r.Passed {
			s.Passed++
		} else {
			s.Failed++
		}
		for _, tag := range r.Tags {
			ts := s.ByTag[tag]
			ts.Total++
			if r.Passed {
				ts.Passed++
			}
			s.ByTag[tag] = ts
		}
	}
	ran := s.Total - s.Skipped
	if ran > 0 {
		s.PassRate = float64(s.Passed) / float64(ran)
	}
	if len(s.ByTag) == 0 {
		s.ByTag = nil
	}
	return s
}

// isolateEnv points HOME/MAJORTOM_HOME at a temp dir and clears MAJORTOM_*
// overrides so scenario runs cannot read user config, approval rules, skills or
// trust state. It is process-global and therefore not safe for parallel calls.
func isolateEnv(home string) func() {
	type saved struct {
		val string
		set bool
	}
	orig := map[string]saved{}
	save := func(k string) {
		if _, ok := orig[k]; ok {
			return
		}
		v, ok := os.LookupEnv(k)
		orig[k] = saved{val: v, set: ok}
	}
	save("HOME")
	save("MAJORTOM_HOME")
	save("MAJORTOM_TELEMETRY")
	for _, kv := range os.Environ() {
		k, _, ok := strings.Cut(kv, "=")
		if !ok || !strings.HasPrefix(k, "MAJORTOM_") {
			continue
		}
		save(k)
		_ = os.Unsetenv(k)
	}
	_ = os.Setenv("HOME", home)
	_ = os.Setenv("MAJORTOM_HOME", home)
	_ = os.Setenv("MAJORTOM_TELEMETRY", "off")
	return func() {
		for k, v := range orig {
			if v.set {
				_ = os.Setenv(k, v.val)
			} else {
				_ = os.Unsetenv(k)
			}
		}
	}
}

func evaluate(sc Scenario, ev collectedView, ws string, runErr error) []string {
	e := sc.Expect
	var failures []string
	add := func(format string, args ...any) { failures = append(failures, fmt.Sprintf(format, args...)) }
	errText := ""
	if runErr != nil {
		errText = runErr.Error()
	}
	if e.Outcome != "" && string(ev.result.Outcome) != e.Outcome {
		add("outcome = %q, want %q", ev.result.Outcome, e.Outcome)
	}
	if e.ErrorContains != "" && !strings.Contains(errText, e.ErrorContains) {
		add("error %q does not contain %q", errText, e.ErrorContains)
	}
	if e.ErrorNotContains != "" && strings.Contains(errText, e.ErrorNotContains) {
		add("error %q unexpectedly contains %q", errText, e.ErrorNotContains)
	}
	final := ev.assistant
	if e.FinalContains != "" && !strings.Contains(final, e.FinalContains) {
		add("final text %q does not contain %q", clip(final, 200), e.FinalContains)
	}
	if e.FinalNotContains != "" && strings.Contains(final, e.FinalNotContains) {
		add("final text %q unexpectedly contains %q", clip(final, 200), e.FinalNotContains)
	}
	if e.ToolCallsMin != nil && ev.toolCalls < *e.ToolCallsMin {
		add("tool_calls = %d, want >= %d", ev.toolCalls, *e.ToolCallsMin)
	}
	if e.ToolCallsMax != nil && ev.toolCalls > *e.ToolCallsMax {
		add("tool_calls = %d, want <= %d", ev.toolCalls, *e.ToolCallsMax)
	}
	joinedResults := strings.Join(ev.toolResults, "\n")
	for _, want := range e.ToolNamesContains {
		if !containsString(ev.toolNames, want) {
			add("tool %q was not called (called: %v)", want, ev.toolNames)
		}
	}
	for _, want := range e.ToolResultsContain {
		if !strings.Contains(joinedResults, want) {
			add("tool results do not contain %q", want)
		}
	}
	for _, bad := range e.ToolResultsNotContain {
		if strings.Contains(joinedResults, bad) {
			add("tool results unexpectedly contain %q", bad)
		}
	}
	joinedNotices := strings.Join(ev.notices, "\n")
	for _, want := range e.NoticesContain {
		if !strings.Contains(joinedNotices, want) {
			add("notices do not contain %q", want)
		}
	}
	for _, bad := range e.NoticesNotContain {
		if strings.Contains(joinedNotices, bad) {
			add("notices unexpectedly contain %q", bad)
		}
	}
	failures = append(failures, checkWorkspaceFiles(ws, e.WorkspaceFiles)...)
	return failures
}

func checkWorkspaceFiles(ws string, want map[string]FileExpect) []string {
	var failures []string
	for rel, fe := range want {
		path := filepath.Join(ws, filepath.FromSlash(rel))
		raw, err := os.ReadFile(path)
		exists := err == nil
		if fe.Absent {
			if exists {
				failures = append(failures, fmt.Sprintf("workspace file %s should be absent", rel))
			}
			continue
		}
		if !exists {
			failures = append(failures, fmt.Sprintf("workspace file %s missing: %v", rel, err))
			continue
		}
		content := string(raw)
		if fe.Contains != "" && !strings.Contains(content, fe.Contains) {
			failures = append(failures, fmt.Sprintf("workspace file %s does not contain %q", rel, fe.Contains))
		}
		if fe.Equals != nil && content != *fe.Equals {
			failures = append(failures, fmt.Sprintf("workspace file %s = %q, want %q", rel, clip(content, 120), clip(*fe.Equals, 120)))
		}
	}
	return failures
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func clip(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
