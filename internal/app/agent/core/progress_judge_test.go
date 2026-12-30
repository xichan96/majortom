package core

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	agentutils "github.com/xichan96/cortex/agent/utils"

	"github.com/xichan96/majortom/internal/config"
)

func TestParseProgressJudgeVerdict(t *testing.T) {
	cases := []struct {
		name, content, wantVerdict, wantReason string
		wantErr                                bool
	}{
		{"plain", `{"verdict":"stop","reason":"same failure repeated"}`, "stop", "same failure repeated", false},
		{"fenced prose", "Here is my verdict:\n```json\n{\"verdict\":\"WARN\",\"reason\":\"looks repetitive\"}\n```", "warn", "looks repetitive", false},
		{"continue", `{"verdict":"continue","reason":"progress"}`, "continue", "progress", false},
		{"bad verdict", `{"verdict":"maybe","reason":"x"}`, "", "", true},
		{"no json", `continue`, "", "", true},
		{"broken json", `{"verdict":`, "", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, err := agentutils.ParseProgressJudgeVerdict(tc.content)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got verdict=%q reason=%q", v.Verdict, v.Reason)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if v.Verdict != tc.wantVerdict || v.Reason != tc.wantReason {
				t.Fatalf("got (%q,%q), want (%q,%q)", v.Verdict, v.Reason, tc.wantVerdict, tc.wantReason)
			}
		})
	}
}

func TestProgressJudgeTriggerAndWarnThenStop(t *testing.T) {
	d := newToolDedupState(t.TempDir(), "s1")
	d.setTurnGoal("fix the failing test")
	cmd := map[string]any{"command": "go test ./..."}

	// Below the minimum tool-call threshold the judge must not run.
	for i := 0; i < 9; i++ {
		d.recordJudgeResult("Bash", cmd, fmt.Sprintf("same failure output %d", i), nil)
		if _, ok := d.beginJudge(); ok {
			t.Fatalf("judge triggered after only %d tool calls", i+1)
		}
	}
	d.recordJudgeResult("Bash", cmd, "same failure output", nil)
	snap, ok := d.beginJudge()
	if !ok {
		t.Fatal("judge should trigger at the minimum call threshold")
	}
	if snap.ToolCalls != 10 || snap.Request != "fix the failing test" || len(snap.RecentCalls) != 10 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	// Only one judge call may be in flight at a time.
	if _, ok := d.beginJudge(); ok {
		t.Fatal("second judge call started while one was in flight")
	}
	// First stop verdict is downgraded to a warning.
	if action, msg := d.finishJudge("stop", "test keeps failing"); action != agentutils.ProgressActionWarn || !strings.Contains(msg, "keeps failing") {
		t.Fatalf("first stop should warn: action=%q msg=%q", action, msg)
	}
	// Fewer than ProgressJudgeEvery new calls must not re-trigger.
	for i := 0; i < agentutils.ProgressJudgeEvery-1; i++ {
		d.recordJudgeResult("Bash", cmd, "same failure output", nil)
		if _, ok := d.beginJudge(); ok {
			t.Fatalf("judge retriggered after only %d new calls", i+1)
		}
	}
	d.recordJudgeResult("Bash", cmd, "same failure output", nil)
	if _, ok := d.beginJudge(); !ok {
		t.Fatal("judge should re-trigger after the interval")
	}
	action, msg := d.finishJudge("stop", "still failing with no changes")
	if action != agentutils.ProgressActionStop || !strings.Contains(msg, "Progress monitor stopped the turn") {
		t.Fatalf("second stop should end turn: action=%q msg=%q", action, msg)
	}
	if got := d.turnStopReason(); !strings.Contains(got, "still failing with no changes") {
		t.Fatalf("turnStopReason = %q", got)
	}
}

func TestProgressJudgeContinueResetsWarning(t *testing.T) {
	d := newToolDedupState(t.TempDir(), "s1")
	if action, _ := d.finishJudge("warn", "suspicious"); action != agentutils.ProgressActionWarn {
		t.Fatalf("warn action = %q", action)
	}
	if action, _ := d.finishJudge("continue", "making progress"); action != agentutils.ProgressActionNone {
		t.Fatalf("continue action = %q", action)
	}
	// After progress resumes, a later stop must warn again rather than stop immediately.
	if action, _ := d.finishJudge("stop", "stuck again"); action != agentutils.ProgressActionWarn {
		t.Fatalf("stop after continue should warn first: %q", action)
	}
}

func TestProgressJudgeSnapshotMarksVerifiedWait(t *testing.T) {
	if !strings.Contains(agentutils.ProgressJudgeSystemPrompt, "verified wait") {
		t.Fatal("progress judge prompt should describe verified waits")
	}
	d := newToolDedupState(t.TempDir(), "s1")
	d.setTurnGoal("wait for CI")
	waitCmd := map[string]any{"command": "sleep 5; gh run view 123"}
	for i := 0; i < agentutils.ProgressJudgeMinCalls; i++ {
		d.recordJudgeResult("Bash", waitCmd, "job still running", nil)
	}
	snap, ok := d.beginJudge()
	if !ok {
		t.Fatal("judge should trigger at the minimum call threshold")
	}
	if snap.WaitingCalls != agentutils.ProgressJudgeWindow {
		t.Fatalf("waiting_calls = %d, want %d", snap.WaitingCalls, agentutils.ProgressJudgeWindow)
	}
	if snap.ConsecutiveSameResults != agentutils.ProgressJudgeWindow {
		t.Fatalf("consecutive_same_results = %d, want %d", snap.ConsecutiveSameResults, agentutils.ProgressJudgeWindow)
	}
	if !snap.RecentCalls[len(snap.RecentCalls)-1].Waiting {
		t.Fatal("wait call not marked waiting")
	}
}

// TestProgressJudgeWarnsThenStopsRecurringLoop drives a full turn against a
// mock provider. The main model issues distinct Bash commands (so the exact
// cycle guard does not fire) while the judge sees the same failure-like output
// and returns "stop" each time: the first verdict must steer a warning, the
// second must cancel the turn.
func TestProgressJudgeWarnsThenStopsRecurringLoop(t *testing.T) {
	dir := t.TempDir()
	var mainCalls, judgeCalls int32
	var sawWarning int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &req)
		isJudge := false
		for _, m := range req.Messages {
			if m.Role == "system" && strings.Contains(m.Content, "progress monitor for an autonomous coding agent") {
				isJudge = true
			}
			if strings.Contains(m.Content, "[progress-monitor]") {
				atomic.StoreInt32(&sawWarning, 1)
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if isJudge {
			n := atomic.AddInt32(&judgeCalls, 1)
			reason := fmt.Sprintf("repeated output with no progress (judge call %d)", n)
			_, _ = io.WriteString(w, contentSSE(fmt.Sprintf(`{"verdict":"stop","reason":%q}`, reason)))
			return
		}
		n := atomic.AddInt32(&mainCalls, 1)
		// Distinct command text each time: not caught by the exact cycle guard.
		cmd := fmt.Sprintf(`{"command":"echo step-%d"}`, n)
		_, _ = io.WriteString(w, toolCallSSEWithID(fmt.Sprintf("call_%d", n), "Bash", cmd))
	}))
	defer srv.Close()

	cfg := config.Config{
		Provider: "openai", BaseURL: srv.URL + "/v1", Model: "m", APIKey: "x",
		ApprovalMode: "auto", MaxSteps: 0, MemoryWindow: 50, DataDir: dir,
		CompressThreshold: 100000, LoopJudge: true,
	}
	rt, err := NewRuntime(Options{Config: cfg, ConfigPath: filepath.Join(dir, "config.toml"), Workspace: dir, Out: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Close)

	var notices []string
	rt.Agent.OnEvent = func(ev Event) {
		if ev.Type == "notice" {
			notices = append(notices, ev.Content)
		}
	}
	err = rt.Agent.RunTurn(context.Background(), "fix the bug")
	if err == nil || !strings.Contains(err.Error(), "Progress monitor stopped the turn") {
		t.Fatalf("RunTurn error = %v, want progress monitor stop", err)
	}
	if got := atomic.LoadInt32(&mainCalls); got != 15 {
		t.Fatalf("main model calls = %d, want 15 (warn at 10, stop at 15)", got)
	}
	if got := atomic.LoadInt32(&judgeCalls); got != 2 {
		t.Fatalf("judge calls = %d, want 2", got)
	}
	if atomic.LoadInt32(&sawWarning) != 1 {
		t.Fatal("warning steer message was not delivered to the main model")
	}
	foundNotice := false
	for _, n := range notices {
		if strings.Contains(n, "Progress monitor") {
			foundNotice = true
		}
	}
	if !foundNotice {
		t.Fatalf("no progress monitor notice emitted: %v", notices)
	}
}

// TestProgressJudgeFailureNeverStopsTurn pins the fail-open contract of the
// progress judge: a judge error (HTTP failure, unparsable reply, unknown
// verdict) must release the in-flight slot and leave the turn running, so a
// broken judge model can never block real work.
func TestProgressJudgeFailureNeverStopsTurn(t *testing.T) {
	cases := []struct {
		name string
		body func(w http.ResponseWriter)
	}{
		{name: "http error", body: func(w http.ResponseWriter) {
			http.Error(w, "judge down", http.StatusInternalServerError)
		}},
		{name: "unparsable reply", body: func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, contentSSE("not json at all"))
		}},
		{name: "unknown verdict", body: func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, contentSSE(`{"verdict":"maybe","reason":"x"}`))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				tc.body(w)
			}))
			defer srv.Close()

			dir := t.TempDir()
			cfg := config.Config{
				Provider: "openai", BaseURL: srv.URL + "/v1", Model: "m", APIKey: "x",
				ApprovalMode: "auto", MaxSteps: 0, MemoryWindow: 50, DataDir: dir,
				CompressThreshold: 100000, LoopJudge: true,
			}
			rt, err := NewRuntime(Options{Config: cfg, ConfigPath: filepath.Join(dir, "config.toml"), Workspace: dir, Out: io.Discard})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(rt.Close)

			dedup := newToolDedupState(rt.Workspace, rt.ActiveSessionID())
			rt.toolDedup.Store(dedup)
			t.Cleanup(func() { rt.toolDedup.Store(nil) })
			dedup.setTurnGoal("fix the bug")
			cmd := map[string]any{"command": "go test ./..."}
			for i := 0; i < agentutils.ProgressJudgeMinCalls; i++ {
				dedup.recordJudgeResult("Bash", cmd, "same failure output", nil)
			}

			rt.maybeJudgeProgress(context.Background(), dedup)

			if got := dedup.turnStopReason(); got != "" {
				t.Fatalf("judge failure must not stop the turn: %q", got)
			}
			// The failed attempt must release the in-flight slot so a later
			// check can run again instead of wedging the judge forever.
			if _, ok := dedup.beginJudge(); ok {
				t.Fatal("judge re-triggered without new tool calls")
			}
			for i := 0; i < agentutils.ProgressJudgeEvery; i++ {
				dedup.recordJudgeResult("Bash", cmd, "same failure output", nil)
			}
			if _, ok := dedup.beginJudge(); !ok {
				t.Fatal("judge slot stayed in flight after a failed call")
			}
		})
	}
}
