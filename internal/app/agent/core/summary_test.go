package core

import (
	"strings"
	"testing"
)

func TestSummarizeToolInputSingleLine(t *testing.T) {
	out := summarizeToolInput("Bash", map[string]interface{}{
		"command":     "python3 - <<'EOF'\nimport re\ntext = open('x').read()\nEOF",
		"description": "check",
	})
	if strings.ContainsAny(out, "\n\r\t") {
		t.Fatalf("summary must be single-line, got %q", out)
	}
	if !strings.Contains(out, "python3") || !strings.Contains(out, "⏎") {
		t.Fatalf("unexpected summary: %q", out)
	}
}
