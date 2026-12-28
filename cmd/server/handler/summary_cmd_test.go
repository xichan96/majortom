package handler

import (
	"strings"
	"testing"
)

// /summary must exist in the web console too: it is the only recovery path for
// a compaction summary that went wrong, and until now it was TUI-only.
func TestCmdSummaryReportsAndClears(t *testing.T) {
	rt := newCDRuntime(t)

	if handled, out := handleCommand(rt, "/summary"); !handled {
		t.Fatalf("/summary not handled: %q", out)
	}
	if out := cmdSummary(rt, ""); !strings.Contains(out, "no compaction summary") {
		t.Fatalf("empty summary output = %q", out)
	}

	// A session with no summary must still answer "cleared" without erroring:
	// clearing is idempotent and must never drop the stored messages.
	if out := cmdSummary(rt, "clear"); !strings.Contains(out, "cleared") {
		t.Fatalf("clear output = %q", out)
	}
}
