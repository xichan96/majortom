package run

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xichan96/majortom/internal/app/agent/eval"
)

func TestParseEvalFlags(t *testing.T) {
	f, err := parseEvalFlags([]string{
		"--dir", "/tmp/scenarios", "--name=loop", "--tag", "guard",
		"--live", "--json", "--report", "r.json", "--baseline", "b.json",
		"--timeout", "45s", "--model", "m1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if f.dir != "/tmp/scenarios" || f.name != "loop" || f.tag != "guard" || !f.live || !f.jsonOut ||
		f.report != "r.json" || f.baseline != "b.json" || f.timeout.String() != "45s" || f.model != "m1" {
		t.Fatalf("unexpected flags: %+v", f)
	}
	if _, err := parseEvalFlags([]string{"--timeout", "nope"}); err == nil {
		t.Fatal("expected error for bad timeout")
	}
	if _, err := parseEvalFlags([]string{"--bogus"}); err == nil {
		t.Fatal("expected error for unknown flag")
	}
	if _, err := parseEvalFlags([]string{"positional"}); err == nil {
		t.Fatal("expected error for positional argument")
	}
}

func TestRunEvalHelp(t *testing.T) {
	var buf bytes.Buffer
	if err := runEval([]string{"--help"}, &buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "majortom eval") || !strings.Contains(buf.String(), "--baseline") {
		t.Fatalf("help output missing content:\n%s", buf.String())
	}
}

func TestRunEvalDeterministicFiltered(t *testing.T) {
	dir := t.TempDir()
	report := filepath.Join(dir, "report.json")
	var buf bytes.Buffer
	if err := runEval([]string{"--name", "loop-guard", "--json", "--report", report}, &buf); err != nil {
		t.Fatalf("runEval: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, `"passed": true`) || !strings.Contains(out, "loop-guard-alternating-bash") {
		t.Fatalf("unexpected JSON output:\n%s", out)
	}
	if _, err := os.Stat(report); err != nil {
		t.Fatalf("report not written: %v", err)
	}
	var text bytes.Buffer
	if err := runEval([]string{"--name", "loop-guard", "--baseline", report}, &text); err != nil {
		t.Fatalf("runEval with baseline (same run): %v", err)
	}
	if !strings.Contains(text.String(), "baseline: no changes") {
		t.Fatalf("expected clean baseline diff, got:\n%s", text.String())
	}
}

func TestRunEvalBaselineRegressionFails(t *testing.T) {
	dir := t.TempDir()
	scenarioDir := filepath.Join(dir, "scenarios")
	if err := os.MkdirAll(scenarioDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// A scenario that intentionally fails: scripted content cannot produce an error outcome.
	sc := `{
		"name": "always-fails",
		"tags": ["test"],
		"steps": [{"content": "hi"}],
		"expect": {"outcome": "error"}
	}`
	if err := os.WriteFile(filepath.Join(scenarioDir, "always-fails.json"), []byte(sc), 0o600); err != nil {
		t.Fatal(err)
	}
	baseline := eval.Report{
		Schema:                eval.ReportSchema,
		ScenarioSchemaVersion: eval.ScenarioSchemaVersion,
		RunnerVersion:         eval.RunnerVersion,
		Mode:                  "scripted",
		Results: []eval.Result{
			{Name: "always-fails", Passed: true, Outcome: eval.OutcomeCompleted},
		},
	}
	raw, err := json.Marshal(baseline)
	if err != nil {
		t.Fatal(err)
	}
	baselinePath := filepath.Join(dir, "baseline.json")
	if err := os.WriteFile(baselinePath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runEval([]string{"--dir", scenarioDir, "--baseline", baselinePath}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected failure for failing scenario / regression")
	}
}
