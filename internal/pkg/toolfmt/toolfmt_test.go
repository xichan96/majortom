package toolfmt

import (
	"strings"
	"testing"
)

func TestFormatOutputUnwrapsEnvelope(t *testing.T) {
	out := FormatOutput(map[string]interface{}{
		"ok": true,
		"result": map[string]interface{}{
			"command": "cd /tmp && echo hi",
			"output":  "line1\nline2",
		},
	})
	want := "command: cd /tmp && echo hi\noutput:\n  line1\n  line2"
	if out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
	if strings.Contains(out, `"ok":`) || strings.Contains(out, "\\u0026") || strings.HasPrefix(out, "{") {
		t.Fatalf("output still looks like raw JSON: %s", out)
	}
}

func TestFormatTextCompactJSONString(t *testing.T) {
	raw := `{"stderr":"","stdout":"=== 待合并提交 ===\neeeefe6f chore(ops)","exit_code":0}`
	out := FormatText(raw)
	if strings.Contains(out, `"stdout"`) || strings.Contains(out, `\n`) {
		t.Fatalf("compact JSON not reformatted:\n%s", out)
	}
	if !strings.Contains(out, "exit_code: 0") || !strings.Contains(out, "stdout:\n  === 待合并提交 ===") {
		t.Fatalf("unexpected formatting:\n%s", out)
	}
}

func TestFormatOutputQuestionAnswers(t *testing.T) {
	out := FormatOutput(map[string]interface{}{
		"ok": true,
		"result": map[string]interface{}{
			"ok":       true,
			"answered": true,
			"answers":  map[string]interface{}{"next_step": []interface{}{"yes"}},
			"questions": []interface{}{
				map[string]interface{}{"id": "next_step", "question": "是否提 PR"},
			},
		},
	})
	want := "Answered:\n  next_step: yes"
	if out != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}

func TestFormatOutputQuestionAnswersWrappedWithWarning(t *testing.T) {
	raw := `{"ok":true,"result":{"ok":true,"answered":true,"answers":{"next_step":["yes"]},"questions":[{"id":"next_step","question":"是否提 PR"}]},"warning":"Warning: repeated command execution detected."}`
	out := FormatText(raw)
	want := "Answered:\n  next_step: yes\nWarning: repeated command execution detected."
	if out != want {
		t.Fatalf("got %q, want %q", out, want)
	}
	if strings.Contains(out, `"answered"`) || strings.Contains(out, `"questions"`) {
		t.Fatalf("question result still looks like raw JSON:\n%s", out)
	}
}

func TestFormatTextDeclinedAndAnswersOnly(t *testing.T) {
	if got := FormatText(`{"declined":true}`); got != "not answered (skipped)" {
		t.Fatalf("declined = %q", got)
	}
	if got := FormatText(`{"answers":{"scope":["full"],"mode":["auto","ask"]}}`); got != "Answered:\n  mode: auto, ask\n  scope: full" {
		t.Fatalf("answers-only = %q", got)
	}
}

func TestFormatTextPlainTextUnchanged(t *testing.T) {
	for _, raw := range []string{
		"exit_code: 0\n--- stdout ---\nhello",
		`{"a":1}` + "\n  formatted",
		"not json",
	} {
		if got := FormatText(raw); got != raw {
			t.Fatalf("text should stay unchanged, got %q", got)
		}
	}
}
