package telemetry

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
)

// ReadEvents reads all JSONL trace events from path.
func ReadEvents(path string) ([]Event, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	var out []Event
	line := 0
	for sc.Scan() {
		line++
		raw := strings.TrimSpace(sc.Text())
		if raw == "" {
			continue
		}
		var ev Event
		if err := json.Unmarshal([]byte(raw), &ev); err != nil {
			// Skip malformed trailing lines rather than failing the whole report.
			continue
		}
		out = append(out, ev)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// ToolReport aggregates one tool's latency across selected turns.
type ToolReport struct {
	Name       string
	Calls      int
	Errors     int
	AvgTotalUS int64
	P50ExecUS  int64
	P95ExecUS  int64
	MaxExecUS  int64
	AvgPreUS   int64
}

// Report is the aggregated view printed by `majortom trace`.
type Report struct {
	Path      string
	Filter    string
	Turns     int
	Wall      Agg
	LLM       Agg
	LLMTTFT   Agg
	ToolTotal Agg
	ToolExec  Agg
	ApprovalW Agg

	ToolCalls          int
	ToolErrors         int
	ToolMaxConcurrent  int
	ToolExecTotalUS    int64
	ToolPreExecTotalUS int64
	ToolTotalUS        int64
	LLMTotalUS         int64
	HostOverheadUS     int64
	ApprovalCount      int
	ApprovalUS         int64
	PolicyCount        int
	PolicyUS           int64
	StorageOps         int
	StorageUS          int64
	StorageMaxUS       int64
	EventCount         int
	EventUS            int64
	UIEmitUS           int64
	SessionLogUS       int64
	AuditUS            int64
	HookUS             int64
	MCPUS              int64
	CompactionCount    int
	PromptTokens       int
	CompletionTokens   int
	CachedTokens       int
	Tools              []ToolReport
	Last               *TurnSummary
}

// Agg is a compact avg/p50/p95 distribution in microseconds.
type Agg struct {
	AvgUS int64
	P50US int64
	P95US int64
	MaxUS int64
}

func makeAgg(vals []int64) Agg {
	if len(vals) == 0 {
		return Agg{}
	}
	sorted := append([]int64(nil), vals...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	var sum int64
	for _, v := range sorted {
		sum += v
	}
	return Agg{
		AvgUS: sum / int64(len(sorted)),
		P50US: percentile(sorted, 50),
		P95US: percentile(sorted, 95),
		MaxUS: sorted[len(sorted)-1],
	}
}

func percentile(sorted []int64, p int) int64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := (p*len(sorted) + 99) / 100
	if idx < 1 {
		idx = 1
	}
	if idx > len(sorted) {
		idx = len(sorted)
	}
	return sorted[idx-1]
}

// Aggregate builds a report over the last N turns (filtered by session when
// non-empty). lastN <= 0 means all turns in the file.
func Aggregate(events []Event, session string, lastN int) *Report {
	rep := &Report{Filter: session}
	var turns []*TurnSummary
	for i := range events {
		ev := &events[i]
		if ev.Kind != KindTurn || ev.Summary == nil {
			continue
		}
		if session != "" && ev.Session != session {
			continue
		}
		turns = append(turns, ev.Summary)
	}
	if lastN > 0 && len(turns) > lastN {
		turns = turns[len(turns)-lastN:]
	}
	if len(turns) == 0 {
		return rep
	}
	rep.Turns = len(turns)
	rep.Last = turns[len(turns)-1]

	// Index selected turn keys for per-event latency distributions.
	type turnKey struct {
		session string
		turn    int64
	}
	selected := make(map[turnKey]bool, len(turns))
	var wallVals, llmVals, ttftVals, toolTotalVals, toolExecVals, approvalVals []int64
	var toolTotals []int64
	execByTool := map[string][]int64{}
	totalByTool := map[string][]int64{}
	preByTool := map[string]int64{}
	errorsByTool := map[string]int{}
	callsByTool := map[string]int{}

	for _, s := range turns {
		selected[turnKey{s.Session, s.Turn}] = true
		wallVals = append(wallVals, s.WallUS)
		if s.LLMUS > 0 || s.Iterations > 0 {
			llmVals = append(llmVals, s.LLMUS)
		}
		if s.LLMFirstCallUS > 0 {
			ttftVals = append(ttftVals, s.LLMFirstCallUS)
		}
		rep.ToolCalls += s.ToolCalls
		rep.ToolErrors += s.ToolErrors
		if s.ToolMaxConcurrent > rep.ToolMaxConcurrent {
			rep.ToolMaxConcurrent = s.ToolMaxConcurrent
		}
		rep.ToolExecTotalUS += s.ToolExecUS
		rep.ToolPreExecTotalUS += s.ToolPreExecUS
		rep.ToolTotalUS += s.ToolTotalUS
		rep.LLMTotalUS += s.LLMUS
		rep.HostOverheadUS += s.HostOverheadUS
		rep.ApprovalCount += s.ApprovalCount
		rep.ApprovalUS += s.ApprovalUS
		rep.PolicyCount += s.PolicyCount
		rep.PolicyUS += s.PolicyUS
		rep.StorageOps += s.StorageOps
		rep.StorageUS += s.StorageUS
		if s.StorageMaxUS > rep.StorageMaxUS {
			rep.StorageMaxUS = s.StorageMaxUS
		}
		rep.EventCount += s.EventCount
		rep.EventUS += s.EventUS
		rep.UIEmitUS += s.UIEmitUS
		rep.SessionLogUS += s.SessionLogUS
		rep.AuditUS += s.AuditUS
		rep.HookUS += s.HookUS
		rep.MCPUS += s.MCPUS
		rep.CompactionCount += s.CompactionCount
		rep.PromptTokens += s.PromptTokens
		rep.CompletionTokens += s.CompletionTokens
		rep.CachedTokens += s.CachedTokens
		for name, st := range s.Tools {
			callsByTool[name] += st.Calls
			errorsByTool[name] += st.Errors
			preByTool[name] += st.PreExecUS
			if st.Calls > 0 {
				totalByTool[name] = append(totalByTool[name], st.TotalUS/int64(st.Calls))
			}
		}
	}
	rep.Wall = makeAgg(wallVals)
	rep.LLM = makeAgg(llmVals)
	rep.LLMTTFT = makeAgg(ttftVals)
	rep.ToolTotal = makeAgg(toolTotals)

	// Individual tool spans give p50/p95.
	for i := range events {
		ev := &events[i]
		if !selected[turnKey{ev.Session, ev.Turn}] {
			continue
		}
		switch ev.Kind {
		case KindToolExec:
			toolExecVals = append(toolExecVals, ev.DurUS)
			execByTool[ev.Name] = append(execByTool[ev.Name], ev.DurUS)
		case KindTool:
			toolTotalVals = append(toolTotalVals, ev.DurUS)
		case KindApproval:
			approvalVals = append(approvalVals, ev.DurUS)
		}
	}
	rep.ToolExec = makeAgg(toolExecVals)
	rep.ToolTotal = makeAgg(toolTotalVals)
	if len(toolTotalVals) == 0 {
		var derived []int64
		for _, s := range turns {
			for _, st := range s.Tools {
				if st.Calls > 0 {
					derived = append(derived, st.TotalUS/int64(st.Calls))
				}
			}
		}
		rep.ToolTotal = makeAgg(derived)
	}
	rep.ApprovalW = makeAgg(approvalVals)

	for name, calls := range callsByTool {
		ex := makeAgg(execByTool[name])
		tot := makeAgg(totalByTool[name])
		avgPre := int64(0)
		if calls > 0 {
			avgPre = preByTool[name] / int64(calls)
		}
		rep.Tools = append(rep.Tools, ToolReport{
			Name:       name,
			Calls:      calls,
			Errors:     errorsByTool[name],
			AvgTotalUS: tot.AvgUS,
			P50ExecUS:  ex.P50US,
			P95ExecUS:  ex.P95US,
			MaxExecUS:  ex.MaxUS,
			AvgPreUS:   avgPre,
		})
	}
	sort.Slice(rep.Tools, func(i, j int) bool {
		if rep.Tools[i].Calls != rep.Tools[j].Calls {
			return rep.Tools[i].Calls > rep.Tools[j].Calls
		}
		return rep.Tools[i].Name < rep.Tools[j].Name
	})
	return rep
}

func us(us int64) string {
	if us < 0 {
		return "-"
	}
	if us == 0 {
		return "0"
	}
	if us < 1000 {
		return fmt.Sprintf("%dµs", us)
	}
	if us < 1_000_000 {
		return fmt.Sprintf("%.1fms", float64(us)/1000)
	}
	return fmt.Sprintf("%.2fs", float64(us)/1_000_000)
}

func pct(part, total int64) string {
	if total <= 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", float64(part)*100/float64(total))
}

// FormatSummary renders a single-turn summary in a compact form.
func FormatSummary(s *TurnSummary) string {
	if s == nil {
		return "no trace records yet"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Turn #%d session=%s model=%s status=%s wall=%s\n",
		s.Turn, s.Session, s.Model, s.Status, us(s.WallUS))
	fmt.Fprintf(&b, "  LLM: iterations=%d total=%s (%s) first-token=%s tokens=%d/%d cache=%d\n",
		s.Iterations, us(s.LLMUS), pct(s.LLMUS, s.WallUS), us(s.LLMFirstCallUS),
		s.PromptTokens, s.CompletionTokens, s.CachedTokens)
	fmt.Fprintf(&b, "  Tools: calls=%d errors=%d total=%s exec=%s pre=%s max_concurrent=%d\n",
		s.ToolCalls, s.ToolErrors, us(s.ToolTotalUS), us(s.ToolExecUS), us(s.ToolPreExecUS), s.ToolMaxConcurrent)
	if s.ApprovalCount > 0 {
		fmt.Fprintf(&b, "  Approval: count=%d total=%s | Policy: count=%d total=%s\n",
			s.ApprovalCount, us(s.ApprovalUS), s.PolicyCount, us(s.PolicyUS))
	}
	fmt.Fprintf(&b, "  Host: overhead=%s session_log=%s audit=%s hook=%s event=%s ui=%s storage=%s(%d ops, max %s)\n",
		us(s.HostOverheadUS), us(s.SessionLogUS), us(s.AuditUS), us(s.HookUS), us(s.EventUS), us(s.UIEmitUS),
		us(s.StorageUS), s.StorageOps, us(s.StorageMaxUS))
	for name, st := range s.Tools {
		fmt.Fprintf(&b, "  - %-14s calls=%d errors=%d total=%s exec=%s pre=%s max=%s\n",
			name, st.Calls, st.Errors, us(st.TotalUS), us(st.ExecUS), us(st.PreExecUS), us(st.MaxUS))
	}
	return strings.TrimRight(b.String(), "\n")
}

// Format renders the report as a human-readable table.
func (r *Report) Format() string {
	var b strings.Builder
	if r == nil || r.Turns == 0 {
		return "no trace records yet (any completed turn is recorded automatically to ~/.majortom/traces/toolchain.jsonl)"
	}
	fmt.Fprintf(&b, "Tool-chain profile (%d turns", r.Turns)
	if r.Filter != "" {
		fmt.Fprintf(&b, ", session %s", r.Filter)
	}
	fmt.Fprintf(&b, ")\n")
	if r.Last != nil {
		fmt.Fprintf(&b, "latest turn: #%d session=%s model=%s status=%s wall=%s tokens=%d/%d(cache %d)\n",
			r.Last.Turn, r.Last.Session, r.Last.Model, r.Last.Status, us(r.Last.WallUS),
			r.Last.PromptTokens, r.Last.CompletionTokens, r.Last.CachedTokens)
	}
	fmt.Fprintf(&b, "\n[wall time breakdown]\n")
	fmt.Fprintf(&b, "  wall      avg=%s p50=%s p95=%s\n", us(r.Wall.AvgUS), us(r.Wall.P50US), us(r.Wall.P95US))
	fmt.Fprintf(&b, "  LLM       total=%s (%s)  first-token avg=%s p50=%s p95=%s\n",
		us(r.LLMTotalUS), pct(r.LLMTotalUS, r.Wall.AvgUS*int64(r.Turns)),
		us(r.LLMTTFT.AvgUS), us(r.LLMTTFT.P50US), us(r.LLMTTFT.P95US))
	fmt.Fprintf(&b, "  tools     total=%s (exec=%s pre=%s) max_concurrent=%d\n",
		us(r.ToolTotalUS), us(r.ToolExecTotalUS), us(r.ToolPreExecTotalUS), r.ToolMaxConcurrent)
	overhead := r.HostOverheadUS
	if overhead == 0 {
		overhead = r.Wall.AvgUS*int64(r.Turns) - r.LLMTotalUS - r.ToolExecTotalUS
	}
	if overhead < 0 {
		overhead = 0
	}
	fmt.Fprintf(&b, "  host      overhead=%s (~%s) session_log=%s audit=%s hook=%s event=%s ui=%s\n",
		us(overhead), pct(overhead, r.Wall.AvgUS*int64(r.Turns)),
		us(r.SessionLogUS), us(r.AuditUS), us(r.HookUS), us(r.EventUS), us(r.UIEmitUS))

	fmt.Fprintf(&b, "\n[tool calls]\n")
	fmt.Fprintf(&b, "  calls=%d errors=%d end-to-end avg=%s p50=%s p95=%s | exec avg=%s p50=%s p95=%s\n",
		r.ToolCalls, r.ToolErrors,
		us(r.ToolTotal.AvgUS), us(r.ToolTotal.P50US), us(r.ToolTotal.P95US),
		us(r.ToolExec.AvgUS), us(r.ToolExec.P50US), us(r.ToolExec.P95US))
	if len(r.Tools) > 0 {
		fmt.Fprintf(&b, "  %-14s %6s %6s %10s %10s %10s %10s %10s\n",
			"tool", "calls", "errors", "avg_total", "exec_p50", "exec_p95", "exec_max", "avg_pre")
		for _, t := range r.Tools {
			fmt.Fprintf(&b, "  %-14s %6d %6d %10s %10s %10s %10s %10s\n",
				t.Name, t.Calls, t.Errors, us(t.AvgTotalUS), us(t.P50ExecUS), us(t.P95ExecUS), us(t.MaxExecUS), us(t.AvgPreUS))
		}
	}

	fmt.Fprintf(&b, "\n[approval / policy / storage]\n")
	fmt.Fprintf(&b, "  approval=%d total=%s avg=%s p50=%s p95=%s\n",
		r.ApprovalCount, us(r.ApprovalUS), us(r.ApprovalW.AvgUS), us(r.ApprovalW.P50US), us(r.ApprovalW.P95US))
	fmt.Fprintf(&b, "  policy=%d total=%s | storage=%d ops total=%s max=%s\n",
		r.PolicyCount, us(r.PolicyUS), r.StorageOps, us(r.StorageUS), us(r.StorageMaxUS))
	if r.CompactionCount > 0 {
		fmt.Fprintf(&b, "  auto-compactions=%d\n", r.CompactionCount)
	}
	return b.String()
}
