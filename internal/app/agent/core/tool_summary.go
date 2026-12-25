package core

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/xichan96/majortom/internal/pkg/toolfmt"
)

// formatToolOutput turns tool output into text. Structured results are rendered as readable multi-line text
// rather than dumping a compact JSON blob at the user.
func formatToolOutput(out interface{}) string {
	return toolfmt.FormatOutput(out)
}

func formatArgsMap(input map[string]interface{}) string {
	if len(input) == 0 {
		return "{}"
	}
	raw, err := toolfmt.MarshalJSON(input)
	if err != nil {
		return "{}"
	}
	return raw
}

func summarizeToolInput(name string, args map[string]interface{}) string {
	if name == "" {
		return ""
	}
	if name == "question" {
		// question 工具的参数是结构化问题列表，卡片上只显示第一问的可读文本，
		// 不把整个参数 JSON 摊到界面上。
		if q := questionArgsSummary(args); q != "" {
			return fmt.Sprintf("%s(%s)", name, q)
		}
	}
	parts := []string{}
	for _, k := range []string{"command", "file_path", "path", "pattern", "query", "url", "skill_name", "description", "goal", "action", "task"} {
		if v, ok := args[k]; ok && v != nil {
			s := sanitizeSummaryText(fmt.Sprint(v))
			if s == "" {
				continue
			}
			parts = append(parts, fmt.Sprintf("%s=%s", k, clipRunes(s, 120)))
		}
	}
	if len(parts) == 0 && len(args) > 0 {
		parts = append(parts, clipRunes(sanitizeSummaryText(formatArgsMap(args)), 120))
	}
	return fmt.Sprintf("%s(%s)", name, strings.Join(parts, ", "))
}

// questionArgsSummary renders the question tool arguments as one readable line: the first
// structured question's text (falling back to the header) or the legacy single "question" field.
func questionArgsSummary(args map[string]interface{}) string {
	text := ""
	count := 0
	if list, ok := args["questions"].([]interface{}); ok {
		count = len(list)
		for _, it := range list {
			m, ok := it.(map[string]interface{})
			if !ok {
				continue
			}
			cand, _ := m["question"].(string)
			if strings.TrimSpace(cand) == "" {
				cand, _ = m["header"].(string)
			}
			if cand = sanitizeSummaryText(cand); cand != "" {
				text = cand
				break
			}
		}
	}
	if text == "" {
		if q, ok := args["question"].(string); ok {
			text = sanitizeSummaryText(q)
		}
	}
	if text == "" {
		return ""
	}
	text = clipRunes(text, 120)
	if count > 1 {
		return fmt.Sprintf("questions=%d, question=%s", count, text)
	}
	return "question=" + text
}

// sanitizeSummaryText flattens tool arguments into a single line so multi-line commands/heredocs do not break TUI card layout.
func sanitizeSummaryText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\t", " ")
	lines := strings.Split(s, "\n")
	for i, ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			lines[i] = ""
			continue
		}
		lines[i] = ln
	}
	// ⏎ preserves the newline meaning while the whole summary stays one line.
	out := strings.Join(lines, " ⏎ ")
	return strings.Join(strings.Fields(out), " ")
}

// SummarizeToolCall returns a single-line summary of a tool call.
func SummarizeToolCall(tc ToolCall) string {
	var args map[string]interface{}
	if len(tc.Arguments) > 0 {
		_ = json.Unmarshal(tc.Arguments, &args)
	}
	return summarizeToolInput(tc.Name, args)
}
