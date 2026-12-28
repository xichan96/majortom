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
	for i := 0; i < 3; i++ {
		if err := d.checkLoop("Bash", add); err != nil {
			t.Fatalf("add %d flagged too early: %v", i, err)
		}
		d.before("Bash", add)
		d.after("Bash", add, "exit_code: 0", nil)
		if i == 2 {
			// Third pair: only the 6th call trips the guard.
			break
		}
		if err := d.checkLoop("Bash", del); err != nil {
			t.Fatalf("del %d flagged too early: %v", i, err)
		}
		d.before("Bash", del)
		d.after("Bash", del, "exit_code: 0", nil)
	}
	if err := d.checkLoop("Bash", del); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("alternating A/B loop should be detected, got %v", err)
	}
}

func TestLoopDetectionAllowsVaryingEdits(t *testing.T) {
	d := newToolDedupState(t.TempDir(), "s1")
	testCmd := map[string]any{"command": "go test ./..."}
	// A legitimate edit/test TDD loop: the test command repeats, but each
	// edit is different, so the sequence is not a cycle.
	for i := 0; i < 8; i++ {
		edit := map[string]any{"file_path": "a.go", "content": fmt.Sprintf("v%d", i)}
		if err := d.checkLoop("Edit", edit); err != nil {
			t.Fatalf("edit %d flagged: %v", i, err)
		}
		if err := d.checkLoop("Bash", testCmd); err != nil {
			t.Fatalf("test run %d flagged: %v", i, err)
		}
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
