package core

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadDedupAndMutationInvalidation(t *testing.T) {
	d := newToolDedupState(t.TempDir(), "s1")
	args := map[string]any{"file_path": "calc/calc.go"}
	if hint, hit := d.before("Read", args); hit || hint != "" {
		t.Fatalf("first read should execute: hit=%v hint=%q", hit, hint)
	}
	// Same file in flight from a parallel call also dedups.
	if hint, hit := d.before("Read", args); !hit || !strings.Contains(hint, "read") {
		t.Fatalf("in-flight duplicate should hit: hit=%v hint=%q", hit, hint)
	}
	d.after("Read", args, "", nil)
	hint, hit := d.before("Read", args)
	if !hit || !strings.Contains(hint, "already read") {
		t.Fatalf("repeat read should hit: hit=%v hint=%q", hit, hint)
	}
	// Different window is not a duplicate.
	if _, hit := d.before("Read", map[string]any{"file_path": "calc/calc.go", "offset": 10}); hit {
		t.Fatal("different offset must not dedup")
	}
	// Mutating tool clears cached reads.
	d.after("Edit", map[string]any{"file_path": "calc/calc.go"}, nil, nil)
	if _, hit := d.before("Read", args); hit {
		t.Fatal("read after successful edit must execute")
	}
	// A failed/partial mutation still invalidates (conservative safety).
	d.after("Read", args, "content", nil)
	d.after("Edit", args, nil, errFake{})
	if _, hit := d.before("Read", args); hit {
		t.Fatal("failed edit must invalidate read cache")
	}
	// Recoverable errors are wrapped as {"ok":false} with nil error.
	d.after("Read", args, map[string]any{"ok": false, "error": "nope"}, nil)
	if _, hit := d.before("Read", args); hit {
		t.Fatal("failed read result must not be cached")
	}
}

type errFake struct{}

func (errFake) Error() string { return "boom" }

func TestGlobDedupCoverage(t *testing.T) {
	d := newToolDedupState(t.TempDir(), "s1")
	full := map[string]any{"pattern": "**/*"}
	if _, hit := d.before("Glob", full); hit {
		t.Fatal("first glob should execute")
	}
	d.after("Glob", full, "a.go\nb.go\nc.md", nil)
	if hint, hit := d.before("Glob", map[string]any{"pattern": "**/*.go"}); !hit || !strings.Contains(hint, "covered") {
		t.Fatalf("subset glob after **/* should hit: hit=%v hint=%q", hit, hint)
	}
	// Different path outside the covered root is not covered.
	if _, hit := d.before("Glob", map[string]any{"pattern": "**/*.go", "path": ".."}); hit {
		t.Fatal("glob in another base must not dedup")
	}
	// Reverse direction: a narrow previous glob does not cover a broader one.
	d2 := newToolDedupState(t.TempDir(), "s1")
	narrow := map[string]any{"pattern": "**/*.go"}
	d2.before("Glob", narrow)
	d2.after("Glob", narrow, "a.go\nb.go", nil)
	if _, hit := d2.before("Glob", map[string]any{"pattern": "**/*"}); hit {
		t.Fatal("**/*.go must not cover **/*")
	}
	// Suffix coverage: **/*.go covers **/*_test.go.
	if _, hit := d2.before("Glob", map[string]any{"pattern": "**/*_test.go"}); !hit {
		t.Fatal("**/*.go should cover **/*_test.go")
	}
	// Mutation invalidates glob records.
	d2.after("Write", map[string]any{"file_path": "new.go"}, nil, nil)
	if _, hit := d2.before("Glob", narrow); hit {
		t.Fatal("glob after write must execute")
	}
}

func TestDedupIsWorkspaceScopedAndSessionScoped(t *testing.T) {
	ws := t.TempDir()
	d := newToolDedupState(ws, "sess-parent")
	outside := filepath.Join(t.TempDir(), "outside.txt")
	args := map[string]any{"file_path": outside}
	d.before("Read", args)
	d.after("Read", args, "secret", nil)
	// External path reads must never be deduped (path approval must run every time).
	if _, hit := d.before("Read", args); hit {
		t.Fatal("external path read must not be deduped")
	}
	if _, hit := d.before("Glob", map[string]any{"pattern": "../**/*"}); hit {
		t.Fatal("escaping glob must not be deduped")
	}
	if !d.matchesSession("sess-parent") || d.matchesSession("sess-subagent") {
		t.Fatal("dedup state must be scoped to the owning session")
	}
}

func TestBashDedupExactCommandOnly(t *testing.T) {
	d := newToolDedupState(t.TempDir(), "s1")
	loop := map[string]any{"command": "cd /tmp && TOKEN=$(cat ~/.dojo-api-token) && curl -s http://x/log | grep -c configured"}
	if hint, hit := d.before("Bash", loop); hit || hint != "" {
		t.Fatalf("first bash call should execute: hit=%v hint=%q", hit, hint)
	}
	d.after("Bash", loop, "exit_code: 0\n--- stdout ---\n14\n", nil)
	hint, hit := d.before("Bash", loop)
	if !hit || !strings.Contains(hint, "already ran this turn") {
		t.Fatalf("identical command should be deduped: hit=%v hint=%q", hit, hint)
	}
	// A different command sharing the same first two words must still run:
	// this is the case cortex's prefix-based key got wrong.
	other := map[string]any{"command": "cd /tmp && TOKEN=$(cat ~/.dojo-api-token) && curl -s http://x/other | wc -l"}
	if _, hit := d.before("Bash", other); hit {
		t.Fatal("a distinct command with the same prefix must not dedup")
	}
	// Failed commands are retryable.
	failing := map[string]any{"command": "curl -s http://x/flaky"}
	d.after("Bash", failing, map[string]any{"command": "curl -s http://x/flaky", "exit_code": 7, "stdout": ""}, nil)
	if _, hit := d.before("Bash", failing); hit {
		t.Fatal("a failed command must be retryable")
	}
	// Any other tool invalidates the bash cache, since the command's effect may change.
	d.after("Write", map[string]any{"file_path": "a.go"}, nil, nil)
	if _, hit := d.before("Bash", loop); hit {
		t.Fatal("bash cache must be cleared after another tool runs")
	}
}

func TestBashDedupCatchesAlternatingLoop(t *testing.T) {
	d := newToolDedupState(t.TempDir(), "s1")
	add := map[string]any{"command": "python3 -c \"add debug line\""}
	del := map[string]any{"command": "python3 -c \"remove debug line\""}
	// Reproduce the observed loop: two distinct commands alternating. Every
	// command "succeeds" and mutates the file, so exact-repeat dedup alone
	// never fires; cycle detection must stop it.
	for i := 0; i < 2; i++ {
		if warn, err := d.checkLoop("Bash", add); err != nil || warn != "" {
			t.Fatalf("add %d flagged too early: warn=%q err=%v", i, warn, err)
		}
		d.before("Bash", add)
		d.after("Bash", add, "exit_code: 0", nil)
		if warn, err := d.checkLoop("Bash", del); err != nil || warn != "" {
			t.Fatalf("del %d flagged too early: warn=%q err=%v", i, warn, err)
		}
		d.before("Bash", del)
		d.after("Bash", del, "exit_code: 0", nil)
	}
	// The fifth call starts the third cycle; the sixth completes it and gets
	// a warning instead of an abort.
	if warn, err := d.checkLoop("Bash", add); err != nil || warn != "" {
		t.Fatalf("5th call flagged too early: warn=%q err=%v", warn, err)
	}
	if warn, err := d.checkLoop("Bash", del); err != nil || !strings.Contains(warn, "cycle") {
		t.Fatalf("third A/B cycle should warn first, got warn=%q err=%v", warn, err)
	}
	// Continuing the cycle after the warning aborts the turn.
	if _, err := d.checkLoop("Bash", add); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("alternating A/B loop should be stopped after a warning, got %v", err)
	}
}

// TestLoopDetectionDoesNotTripOnPollingRepeat is the regression test for the
// CI-polling incident: distinct polling commands followed by one repeat of the
// last command must not be treated as a cycle. An exact repeat is now owned by
// the advisory repeat reminder (thresholds 3/5/8), so the cycle guard stays
// silent for it; loop_guard_hard_stop restores the old warn-then-abort behavior.
func TestLoopDetectionDoesNotTripOnPollingRepeat(t *testing.T) {
	d := newToolDedupState(t.TempDir(), "s1")
	a := map[string]any{"command": "gh run view 52322859551 | sed -n '1,14p'"}
	b := map[string]any{"command": "sleep 100; gh run view 52322859551 | sed -n '1,14p'"}
	c := map[string]any{"command": "sleep 105; gh run view 52322859551 | sed -n '1,14p'"}
	for i, args := range []map[string]any{a, b, c} {
		if warn, err := d.checkLoop("Bash", args); err != nil || warn != "" {
			t.Fatalf("polling call %d flagged too early: warn=%q err=%v", i+1, warn, err)
		}
	}
	// Second identical call in a row is a normal wait, not a loop.
	if warn, err := d.checkLoop("Bash", c); err != nil || warn != "" {
		t.Fatalf("second identical polling call must not trip: warn=%q err=%v", warn, err)
	}
	// Exact repeats are advisory now: the cycle guard stays silent for them.
	for i := 3; i <= 4; i++ {
		if warn, err := d.checkLoop("Bash", c); err != nil || warn != "" {
			t.Fatalf("identical call %d must not trip the cycle guard: warn=%q err=%v", i, warn, err)
		}
	}
	// A long run of the same call is still a 2-call cycle (b,c,b,c,...) for the
	// period>=2 guard, which warns first and aborts only on a repeat after it.
	// loop_guard_hard_stop restores the old warn-then-abort behavior.
	hard := newToolDedupState(t.TempDir(), "s1")
	hard.setLoopGuardHardStop(true)
	for _, args := range []map[string]any{a, b, c} {
		hard.checkLoop("Bash", args)
	}
	if warn, err := hard.checkLoop("Bash", c); err != nil || warn != "" {
		t.Fatalf("hard stop: second identical call flagged: warn=%q err=%v", warn, err)
	}
	if warn, err := hard.checkLoop("Bash", c); err != nil || !strings.Contains(warn, "cycle") {
		t.Fatalf("hard stop: third identical call should warn, got warn=%q err=%v", warn, err)
	}
	if _, err := hard.checkLoop("Bash", c); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("hard stop: fourth identical call should abort, got %v", err)
	}
}

func TestLoopDetectionAllowsVaryingEdits(t *testing.T) {
	d := newToolDedupState(t.TempDir(), "s1")
	testCmd := map[string]any{"command": "go test ./..."}
	// A legitimate edit/test TDD loop: the test command repeats, but each
	// edit is different, so the sequence is not a cycle.
	for i := 0; i < 8; i++ {
		edit := map[string]any{"file_path": "a.go", "content": fmt.Sprintf("v%d", i)}
		if warn, err := d.checkLoop("Edit", edit); err != nil || warn != "" {
			t.Fatalf("edit %d flagged: warn=%q err=%v", i, warn, err)
		}
		if warn, err := d.checkLoop("Bash", testCmd); err != nil || warn != "" {
			t.Fatalf("test run %d flagged: warn=%q err=%v", i, warn, err)
		}
	}
}

func TestHintCallWarnsThenStops(t *testing.T) {
	d := newToolDedupState(t.TempDir(), "s1")
	args := map[string]any{"command": "sleep 30"}
	for i := 1; i <= 2; i++ {
		if warn, err := d.recordHintCall("Bash", args); err != nil || warn != "" {
			t.Fatalf("hint %d flagged too early: warn=%q err=%v", i, warn, err)
		}
	}
	if warn, err := d.recordHintCall("Bash", args); err != nil || warn == "" {
		t.Fatalf("hint 3 should warn: warn=%q err=%v", warn, err)
	}
	if warn, err := d.recordHintCall("Bash", args); err != nil || warn != "" {
		t.Fatalf("hint 4 should stay quiet after warning: warn=%q err=%v", warn, err)
	}
	if _, err := d.recordHintCall("Bash", args); err == nil {
		t.Fatal("hint 5 should stop the turn")
	}
	if d.turnStopReason() == "" {
		t.Fatal("stop reason not recorded")
	}
	// A different call resets the streak; an executed call also resets it.
	d2 := newToolDedupState(t.TempDir(), "s1")
	_, _ = d2.recordHintCall("Bash", args)
	_, _ = d2.recordHintCall("Bash", args)
	if _, err := d2.recordHintCall("Bash", map[string]any{"command": "echo hi"}); err != nil {
		t.Fatal("different call should reset hint streak")
	}
	if warn, err := d2.recordHintCall("Bash", args); err != nil || warn != "" {
		t.Fatalf("after reset the first hint should be quiet: warn=%q err=%v", warn, err)
	}
}

func TestClassifierBreaker(t *testing.T) {
	d := newToolDedupState(t.TempDir(), "s1")
	if msg := d.recordClassifierOutcome("deny", false, 3, 10); msg != "" {
		t.Fatalf("first deny should not stop: %q", msg)
	}
	if msg := d.recordClassifierOutcome("deny", false, 3, 10); msg != "" {
		t.Fatalf("second deny should not stop: %q", msg)
	}
	if msg := d.recordClassifierOutcome("allow", false, 3, 10); msg != "" {
		t.Fatalf("allow should not stop: %q", msg)
	}
	// allow reset the consecutive streak.
	for i := 0; i < 2; i++ {
		if msg := d.recordClassifierOutcome("deny", false, 3, 10); msg != "" {
			t.Fatalf("deny %d after allow should not stop: %q", i+1, msg)
		}
	}
	if msg := d.recordClassifierOutcome("deny", false, 3, 10); msg == "" {
		t.Fatal("third consecutive deny should stop the turn")
	}
	if d.turnStopReason() == "" {
		t.Fatal("stop reason not recorded")
	}

	// Repeated classifier failures stop after the error limit.
	d2 := newToolDedupState(t.TempDir(), "s1")
	for i := 0; i < 2; i++ {
		if msg := d2.recordClassifierOutcome("", true, 3, 10); msg != "" {
			t.Fatalf("failure %d stopped too early: %q", i+1, msg)
		}
	}
	if msg := d2.recordClassifierOutcome("", true, 3, 10); msg == "" {
		t.Fatal("third consecutive classifier failure should stop the turn")
	}
}

func TestGlobMergeBroaderAfterNarrow(t *testing.T) {
	d := newToolDedupState(t.TempDir(), "s1")
	narrow := map[string]any{"pattern": "**/*.go"}
	d.before("Glob", narrow)
	d.after("Glob", narrow, "a.go\nb.go", nil)
	wider := map[string]any{"pattern": "**/*"}
	d.before("Glob", wider)
	out := d.after("Glob", wider, "a.go\nb.go\nc.md", nil)
	s, ok := out.(string)
	if !ok || !strings.Contains(s, "c.md") || strings.Contains(s, "a.go") || !strings.Contains(s, "glob merged") {
		t.Fatalf("broader glob should merge duplicates away, got %q", out)
	}
}

func TestJobOutputPollGuardWarnsThenStops(t *testing.T) {
	d := newToolDedupState(t.TempDir(), "s1")
	args := map[string]any{"shell_id": "sh1"}
	running := map[string]any{"shell_id": "sh1", "status": "running", "output": "no output"}
	warns := 0
	var err error
	for i := 0; i < jobOutputStopAt+2; i++ {
		var warn string
		warn, err = d.observeJobOutput(args, running)
		if warn != "" {
			warns++
		}
		if err != nil {
			break
		}
	}
	if err == nil || !strings.Contains(err.Error(), "same running/no-output result") {
		t.Fatalf("poll guard error = %v, want stop error", err)
	}
	if warns != 1 {
		t.Fatalf("warnings = %d, want exactly 1", warns)
	}
	if !strings.Contains(d.turnStopReason(), "endless poll loop") {
		t.Fatalf("turnStopReason = %q", d.turnStopReason())
	}

	// A changing output resets the streak.
	d2 := newToolDedupState(t.TempDir(), "s1")
	for i := 0; i < jobOutputStopAt; i++ {
		out := map[string]any{"shell_id": "sh1", "status": "running", "output": fmt.Sprintf("line %d", i)}
		if _, err := d2.observeJobOutput(args, out); err != nil {
			t.Fatalf("changing output must not stop the turn: %v", err)
		}
	}
	// Completion clears the state.
	if _, err := d2.observeJobOutput(args, map[string]any{"shell_id": "sh1", "status": "completed", "output": "done"}); err != nil {
		t.Fatalf("completed result: %v", err)
	}
	if _, ok := d2.jobPolls["sh1"]; ok {
		t.Fatal("completed shell should clear its poll state")
	}
}
