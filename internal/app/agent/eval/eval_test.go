package eval

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBuiltinSuitePasses runs the deterministic built-in suite end to end.
func TestBuiltinSuitePasses(t *testing.T) {
	report, err := Run(context.Background(), Options{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if report.Mode != "scripted" {
		t.Fatalf("mode = %q", report.Mode)
	}
	for _, res := range report.Results {
		if res.Skipped {
			continue
		}
		if !res.Passed {
			t.Errorf("scenario %s failed (outcome=%s err=%q): %s", res.Name, res.Outcome, res.Error, strings.Join(res.Failures, "; "))
		}
	}
	if report.Summary.Failed > 0 {
		t.Fatalf("summary reports failures: %+v", report.Summary)
	}
	if report.Summary.Passed < 11 {
		t.Fatalf("expected at least 11 passing deterministic scenarios, got %d", report.Summary.Passed)
	}
	if report.Summary.Skipped < 1 {
		t.Fatalf("expected live_only scenarios to be skipped, got %+v", report.Summary)
	}
}

func TestLoadScenariosFilters(t *testing.T) {
	all, err := LoadScenarios("", "", "")
	if err != nil {
		t.Fatalf("LoadScenarios: %v", err)
	}
	loop, err := LoadScenarios("", "loop-guard", "")
	if err != nil {
		t.Fatalf("LoadScenarios(name): %v", err)
	}
	if len(loop) != 1 || loop[0].Name != "loop-guard-alternating-bash" {
		t.Fatalf("name filter = %+v", loop)
	}
	tagged, err := LoadScenarios("", "", "guard")
	if err != nil {
		t.Fatalf("LoadScenarios(tag): %v", err)
	}
	if len(tagged) == 0 || len(tagged) >= len(all) {
		t.Fatalf("tag filter count = %d (all=%d)", len(tagged), len(all))
	}
	if _, err := LoadScenarios("", "does-not-exist", ""); err == nil {
		t.Fatal("expected error for unmatched filter")
	}
}

func TestExternalScenarioValidation(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "unknown config key",
			body: `{"name":"x","steps":[{"content":"hi"}],"config":{"hooks":[]},"expect":{"outcome":"completed"}}`,
			want: "unknown",
		},
		{
			name: "permission profile not allowed",
			body: `{"name":"x","steps":[{"content":"hi"}],"config":{"permission_profile":"full"},"expect":{"outcome":"completed"}}`,
			want: "unknown",
		},
		{
			name: "approval mode full not allowed",
			body: `{"name":"x","steps":[{"content":"hi"}],"config":{"approval_mode":"full"},"expect":{"outcome":"completed"}}`,
			want: "not allowed",
		},
		{
			name: "workspace traversal",
			body: `{"name":"x","workspace":{"files":{"../escape.txt":"x"}},"steps":[{"content":"hi"}],"expect":{"outcome":"completed"}}`,
			want: "must not contain",
		},
		{
			name: "expect workspace files traversal",
			body: `{"name":"x","steps":[{"content":"hi"}],"expect":{"workspace_files":{"../escape.txt":{"absent":true}}}}`,
			want: "must not contain",
		},
		{
			name: "missing assertions",
			body: `{"name":"x","steps":[{"content":"hi"}],"expect":{}}`,
			want: "at least one assertion",
		},
		{
			name: "unknown outcome",
			body: `{"name":"x","steps":[{"content":"hi"}],"expect":{"outcome":"nope"}}`,
			want: "unknown expect.outcome",
		},
		{
			name: "live without prompt",
			body: `{"name":"x","live_only":true,"expect":{"outcome":"completed"}}`,
			want: "requires prompt",
		},
		{
			name: "duplicate builtin name",
			body: `{"name":"max-steps-stop","steps":[{"content":"hi"}],"expect":{"outcome":"completed"}}`,
			want: "conflicts",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "case.json"), []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := LoadScenarios(dir, "", "")
			if err == nil {
				t.Fatalf("expected error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

func TestIsolateEnvRestoresEnvironment(t *testing.T) {
	t.Setenv("MAJORTOM_LOOP_JUDGE", "false")
	t.Setenv("MAJORTOM_SOME_OVERRIDE", "x")
	t.Setenv("HOME", t.TempDir())
	beforeHome := os.Getenv("HOME")
	restore := isolateEnv(t.TempDir())
	if got := os.Getenv("MAJORTOM_LOOP_JUDGE"); got != "" {
		t.Fatalf("MAJORTOM_LOOP_JUDGE leaked into eval env: %q", got)
	}
	if got := os.Getenv("MAJORTOM_SOME_OVERRIDE"); got != "" {
		t.Fatalf("MAJORTOM_SOME_OVERRIDE leaked into eval env: %q", got)
	}
	if got := os.Getenv("MAJORTOM_TELEMETRY"); got != "off" {
		t.Fatalf("MAJORTOM_TELEMETRY = %q, want off", got)
	}
	if got := os.Getenv("MAJORTOM_HOME"); got == "" {
		t.Fatal("MAJORTOM_HOME not isolated")
	}
	restore()
	if got := os.Getenv("MAJORTOM_LOOP_JUDGE"); got != "false" {
		t.Fatalf("MAJORTOM_LOOP_JUDGE not restored: %q", got)
	}
	if got := os.Getenv("MAJORTOM_SOME_OVERRIDE"); got != "x" {
		t.Fatalf("MAJORTOM_SOME_OVERRIDE not restored: %q", got)
	}
	if got := os.Getenv("HOME"); got != beforeHome {
		t.Fatalf("HOME not restored: %q", got)
	}
	if _, ok := os.LookupEnv("MAJORTOM_HOME"); ok {
		t.Fatalf("MAJORTOM_HOME should be unset after restore, got %q", os.Getenv("MAJORTOM_HOME"))
	}
}

func TestCompareReports(t *testing.T) {
	base := &Report{
		Schema: ReportSchema, ScenarioSchemaVersion: ScenarioSchemaVersion, RunnerVersion: RunnerVersion, Mode: "scripted",
		Results: []Result{
			{Name: "a", Passed: true, Metrics: Metrics{ToolCalls: 2}},
			{Name: "b", Passed: false, Failures: []string{"x"}},
			{Name: "c", Passed: true, Metrics: Metrics{ToolCalls: 3}},
			{Name: "gone", Passed: true},
		},
	}
	cur := &Report{
		Schema: ReportSchema, ScenarioSchemaVersion: ScenarioSchemaVersion, RunnerVersion: RunnerVersion, Mode: "scripted",
		Results: []Result{
			{Name: "a", Passed: false, Failures: []string{"y"}, Metrics: Metrics{ToolCalls: 4}},
			{Name: "b", Passed: true},
			{Name: "c", Passed: true, Metrics: Metrics{ToolCalls: 3}},
			{Name: "new", Passed: true},
		},
	}
	cmp, err := Compare(base, cur)
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if len(cmp.Regressions) != 1 || cmp.Regressions[0] != "a" {
		t.Fatalf("regressions = %v", cmp.Regressions)
	}
	if len(cmp.Fixed) != 1 || cmp.Fixed[0] != "b" {
		t.Fatalf("fixed = %v", cmp.Fixed)
	}
	if len(cmp.Added) != 1 || cmp.Added[0] != "new" || len(cmp.Removed) != 1 || cmp.Removed[0] != "gone" {
		t.Fatalf("added=%v removed=%v", cmp.Added, cmp.Removed)
	}
	if !cmp.HasRegression() {
		t.Fatal("HasRegression = false")
	}
	if len(cmp.MetricDeltas) != 1 || cmp.MetricDeltas[0].Metric != "tool_calls" || cmp.MetricDeltas[0].Delta != 2 {
		t.Fatalf("metric deltas = %+v", cmp.MetricDeltas)
	}
	text := RenderComparison(cmp)
	if !strings.Contains(text, "regressions") || !strings.Contains(text, "a/tool_calls") {
		t.Fatalf("RenderComparison missing details:\n%s", text)
	}
	// Mode mismatch is rejected.
	other := *cur
	other.Mode = "live"
	if _, err := Compare(base, &other); err == nil {
		t.Fatal("expected mode mismatch error")
	}
}

func TestWriteAndLoadReport(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "report.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	r := &Report{Schema: ReportSchema, ScenarioSchemaVersion: ScenarioSchemaVersion, RunnerVersion: RunnerVersion, Mode: "scripted", Results: []Result{{Name: "a", Passed: true}}}
	if err := WriteReport(path, r); err != nil {
		t.Fatalf("WriteReport: %v", err)
	}
	loaded, err := LoadReport(path)
	if err != nil {
		t.Fatalf("LoadReport: %v", err)
	}
	if len(loaded.Results) != 1 || loaded.Results[0].Name != "a" {
		t.Fatalf("loaded = %+v", loaded)
	}
	// No temp files left behind.
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("leftover temp files: %v", entries)
	}
	text := RenderText(r)
	if !strings.Contains(text, "a") || !strings.Contains(text, "passed") {
		t.Fatalf("RenderText:\n%s", text)
	}
	if js, err := RenderJSON(r); err != nil || !strings.Contains(js, "\"schema\": 1") {
		t.Fatalf("RenderJSON = %q, %v", js, err)
	}
}
