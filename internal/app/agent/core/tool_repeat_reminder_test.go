package core

import (
	"strings"
	"testing"
)

func TestRepeatReminderThresholds(t *testing.T) {
	d := newToolDedupState(t.TempDir(), "s1")
	args := map[string]any{"pattern": "func main", "path": "internal"}
	var reminders []string
	for i := 1; i <= 9; i++ {
		if got := d.observeRepeat("Grep", args, true); got != "" {
			reminders = append(reminders, got)
		}
	}
	if len(reminders) != 3 {
		t.Fatalf("want reminders at 3/5/8, got %d: %v", len(reminders), reminders)
	}
	if !strings.Contains(reminders[0], "3 times") {
		t.Fatalf("first reminder should mention 3 times: %q", reminders[0])
	}
	if !strings.Contains(reminders[1], "5 times") || !strings.Contains(reminders[1], "internal") {
		t.Fatalf("second reminder should mention 5 times and the args preview: %q", reminders[1])
	}
	if !strings.Contains(reminders[2], "8 times") {
		t.Fatalf("third reminder should mention 8 times: %q", reminders[2])
	}
}

func TestRepeatReminderKeyIsOrderIndependent(t *testing.T) {
	d := newToolDedupState(t.TempDir(), "s1")
	first := map[string]any{"path": "internal", "pattern": "func main"}
	second := map[string]any{"pattern": "func main", "path": "internal"}
	d.observeRepeat("Grep", first, true)
	d.observeRepeat("Grep", second, true)
	if got := d.observeRepeat("Grep", first, true); got == "" {
		t.Fatal("key-order-only difference must still count as the same call")
	}
}

func TestRepeatReminderResetOnDifferentCall(t *testing.T) {
	d := newToolDedupState(t.TempDir(), "s1")
	a := map[string]any{"command": "go test ./..."}
	b := map[string]any{"command": "go build ./..."}
	d.observeRepeat("Bash", a, true)
	d.observeRepeat("Bash", a, true)
	d.observeRepeat("Bash", b, true)
	if got := d.observeRepeat("Bash", a, true); got != "" {
		t.Fatalf("chain must restart after a different call, got %q", got)
	}
}

func TestRepeatReminderExcludedToolsAreTransparent(t *testing.T) {
	d := newToolDedupState(t.TempDir(), "s1")
	args := map[string]any{"operation": "list"}
	// todo is excluded: it neither counts nor breaks the chain.
	d.observeRepeat("Grep", map[string]any{"pattern": "x"}, true)
	d.observeRepeat("Grep", map[string]any{"pattern": "x"}, true)
	d.observeRepeat("todo", args, true)
	if got := d.observeRepeat("Grep", map[string]any{"pattern": "x"}, true); got == "" {
		t.Fatal("an excluded tool must not break the repeat chain")
	}
}

func TestRepeatReminderRestartAfterResetsChain(t *testing.T) {
	d := newToolDedupState(t.TempDir(), "s1")
	args := map[string]any{"command": "go test ./..."}
	d.observeRepeat("Bash", args, true)
	d.observeRepeat("Bash", args, true)
	// A successful job_output is a deliberate wait: reset and do not count.
	d.observeRepeat("job_output", map[string]any{"shell_id": "s"}, true)
	if got := d.observeRepeat("Bash", args, true); got != "" {
		t.Fatalf("chain must reset after a restart_after tool, got %q", got)
	}
	// A failed job_output does not reset.
	d.observeRepeat("Bash", args, true)
	d.observeRepeat("job_output", map[string]any{"shell_id": "s"}, false)
	if got := d.observeRepeat("Bash", args, true); got == "" {
		t.Fatal("a failed restart_after tool must not reset the chain")
	}
}

func TestRepeatReminderIncludeFilter(t *testing.T) {
	d := newToolDedupState(t.TempDir(), "s1")
	d.setRepeatReminderConfig(repeatReminderConfig{include: []string{"Grep"}})
	args := map[string]any{"command": "ls"}
	for i := 0; i < 5; i++ {
		if got := d.observeRepeat("Bash", args, true); got != "" {
			t.Fatalf("tool outside include must not be tracked, got %q", got)
		}
	}
	grep := map[string]any{"pattern": "x"}
	d.observeRepeat("Grep", grep, true)
	d.observeRepeat("Grep", grep, true)
	if got := d.observeRepeat("Grep", grep, true); got == "" {
		t.Fatal("included tool must still be tracked")
	}
}

func TestRepeatReminderCountsHintBlockedCalls(t *testing.T) {
	d := newToolDedupState(t.TempDir(), "s1")
	args := map[string]any{"file_path": "a.go"}
	d.observeRepeat("Read", args, false)
	d.observeRepeat("Read", args, false)
	if got := d.observeRepeat("Read", args, false); got == "" {
		t.Fatal("hint-blocked calls must still count toward the repeat chain")
	}
}
