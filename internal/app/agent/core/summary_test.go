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

func TestSummarizeToolInputQuestionHidesJSON(t *testing.T) {
	out := summarizeToolInput("question", map[string]interface{}{
		"questions": []interface{}{
			map[string]interface{}{
				"id":       "confirm_push",
				"header":   "确认 Push",
				"question": "即将执行 git push origin dev，确认？",
				"options": []interface{}{
					map[string]interface{}{"label": "确认 push", "description": "推送当前分支"},
				},
			},
		},
	})
	if strings.ContainsAny(out, "{}[]\"") {
		t.Fatalf("question summary still looks like raw JSON: %q", out)
	}
	if !strings.Contains(out, "即将执行 git push origin dev") {
		t.Fatalf("question summary missing question text: %q", out)
	}

	legacy := summarizeToolInput("question", map[string]interface{}{"question": "需要继续吗？"})
	if legacy != "question(question=需要继续吗？)" {
		t.Fatalf("legacy question summary = %q", legacy)
	}

	multi := summarizeToolInput("question", map[string]interface{}{
		"questions": []interface{}{
			map[string]interface{}{"question": "第一问"},
			map[string]interface{}{"question": "第二问"},
		},
	})
	if multi != "question(questions=2, question=第一问)" {
		t.Fatalf("multi-question summary = %q", multi)
	}
}
