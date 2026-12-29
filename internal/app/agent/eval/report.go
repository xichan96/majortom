package eval

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
)

// RenderText renders a human-readable table and summary.
func RenderText(r *Report) string {
	if r == nil {
		return ""
	}
	var b strings.Builder
	tw := tabwriter.NewWriter(&b, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "SCENARIO\tOUTCOME\tRESULT\tTOOLS\tMODEL\tJUDGE\tCLASS\tDURATION\tFAILURES")
	for _, res := range r.Results {
		outcome := res.Outcome
		status := "PASS"
		if res.Skipped {
			status = "SKIP"
			outcome = "-"
		} else if !res.Passed {
			status = "FAIL"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%d\t%d\t%d\t%dms\t%s\n",
			res.Name, outcome, status,
			res.Metrics.ToolCalls, res.Metrics.MainModelCalls,
			res.Metrics.JudgeCalls, res.Metrics.ClassifierCalls,
			res.Metrics.DurationMS, strings.Join(res.Failures, "; "))
	}
	_ = tw.Flush()
	s := r.Summary
	fmt.Fprintf(&b, "\n%d passed, %d failed, %d skipped (%.0f%%) in %dms [%s]\n",
		s.Passed, s.Failed, s.Skipped, s.PassRate*100, s.DurationMS, r.Mode)
	return b.String()
}

// RenderJSON renders the report as indented JSON.
func RenderJSON(r *Report) (string, error) {
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return "", err
	}
	return string(raw) + "\n", nil
}

// WriteReport writes the JSON report atomically (temp file + rename).
func WriteReport(path string, r *Report) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("empty report path")
	}
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".eval-report-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// LoadReport reads a JSON report from disk.
func LoadReport(path string) (*Report, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var r Report
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("parse report %s: %w", path, err)
	}
	if r.Schema != ReportSchema {
		return nil, fmt.Errorf("report %s schema %d is not supported (want %d)", path, r.Schema, ReportSchema)
	}
	return &r, nil
}

// MetricDelta records a deterministic metric change between baseline and current.
type MetricDelta struct {
	Scenario string `json:"scenario"`
	Metric   string `json:"metric"`
	Baseline int64  `json:"baseline"`
	Current  int64  `json:"current"`
	Delta    int64  `json:"delta"`
}

// Comparison is the result of diffing two reports.
type Comparison struct {
	Regressions  []string
	Fixed        []string
	Added        []string
	Removed      []string
	MetricDeltas []MetricDelta
	Warnings     []string
}

// HasRegression reports whether any scenario flipped from pass to fail.
func (c Comparison) HasRegression() bool { return len(c.Regressions) > 0 }

// Compare diffs a baseline report against the current one. It rejects
// incompatible schema/version/mode combinations instead of producing a
// misleading diff.
func Compare(baseline, current *Report) (Comparison, error) {
	var cmp Comparison
	if baseline == nil || current == nil {
		return cmp, errors.New("missing report for comparison")
	}
	if baseline.Schema != current.Schema || baseline.ScenarioSchemaVersion != current.ScenarioSchemaVersion {
		return cmp, fmt.Errorf("report schema mismatch (baseline %d/%d, current %d/%d)",
			baseline.Schema, baseline.ScenarioSchemaVersion, current.Schema, current.ScenarioSchemaVersion)
	}
	if baseline.Mode != current.Mode {
		return cmp, fmt.Errorf("report mode mismatch (baseline %q, current %q)", baseline.Mode, current.Mode)
	}
	if baseline.RunnerVersion != current.RunnerVersion {
		cmp.Warnings = append(cmp.Warnings, fmt.Sprintf("runner version changed: %s -> %s", baseline.RunnerVersion, current.RunnerVersion))
	}
	if baseline.Model != current.Model {
		cmp.Warnings = append(cmp.Warnings, fmt.Sprintf("model changed: %q -> %q", baseline.Model, current.Model))
	}
	base := make(map[string]Result, len(baseline.Results))
	for _, r := range baseline.Results {
		base[r.Name] = r
	}
	cur := make(map[string]Result, len(current.Results))
	for _, r := range current.Results {
		cur[r.Name] = r
		b, ok := base[r.Name]
		if !ok {
			cmp.Added = append(cmp.Added, r.Name)
			continue
		}
		if r.Skipped || b.Skipped {
			if r.Skipped != b.Skipped {
				cmp.Warnings = append(cmp.Warnings, fmt.Sprintf("%s: skipped state changed", r.Name))
			}
			continue
		}
		if b.Passed && !r.Passed {
			cmp.Regressions = append(cmp.Regressions, r.Name)
		} else if !b.Passed && r.Passed {
			cmp.Fixed = append(cmp.Fixed, r.Name)
		}
		cmp.MetricDeltas = append(cmp.MetricDeltas, metricDeltas(r.Name, b.Metrics, r.Metrics)...)
	}
	for _, r := range baseline.Results {
		if _, ok := cur[r.Name]; !ok {
			cmp.Removed = append(cmp.Removed, r.Name)
		}
	}
	return cmp, nil
}

func metricDeltas(name string, base, cur Metrics) []MetricDelta {
	pairs := []struct {
		metric       string
		baseline, to int
	}{
		{"tool_calls", base.ToolCalls, cur.ToolCalls},
		{"main_model_calls", base.MainModelCalls, cur.MainModelCalls},
		{"judge_calls", base.JudgeCalls, cur.JudgeCalls},
		{"classifier_calls", base.ClassifierCalls, cur.ClassifierCalls},
	}
	var out []MetricDelta
	for _, p := range pairs {
		if p.baseline != p.to {
			out = append(out, MetricDelta{
				Scenario: name, Metric: p.metric,
				Baseline: int64(p.baseline), Current: int64(p.to),
				Delta: int64(p.to - p.baseline),
			})
		}
	}
	return out
}

// RenderComparison renders a comparison summary.
func RenderComparison(cmp Comparison) string {
	var b strings.Builder
	for _, w := range cmp.Warnings {
		fmt.Fprintf(&b, "warning: %s\n", w)
	}
	if len(cmp.Regressions) > 0 {
		fmt.Fprintf(&b, "regressions (%d): %s\n", len(cmp.Regressions), strings.Join(cmp.Regressions, ", "))
	}
	if len(cmp.Fixed) > 0 {
		fmt.Fprintf(&b, "fixed (%d): %s\n", len(cmp.Fixed), strings.Join(cmp.Fixed, ", "))
	}
	if len(cmp.Added) > 0 {
		fmt.Fprintf(&b, "added (%d): %s\n", len(cmp.Added), strings.Join(cmp.Added, ", "))
	}
	if len(cmp.Removed) > 0 {
		fmt.Fprintf(&b, "removed (%d): %s\n", len(cmp.Removed), strings.Join(cmp.Removed, ", "))
	}
	for _, d := range cmp.MetricDeltas {
		fmt.Fprintf(&b, "metric %s/%s: %d -> %d (%+d)\n", d.Scenario, d.Metric, d.Baseline, d.Current, d.Delta)
	}
	if b.Len() == 0 {
		return "baseline: no changes\n"
	}
	return b.String()
}
