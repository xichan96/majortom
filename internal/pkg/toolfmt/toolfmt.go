// Package toolfmt 把工具返回的结构化数据转成易读的文本，避免在界面上直接展示原始 JSON。
package toolfmt

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

// MarshalJSON 序列化 JSON 且不转义 <、>、&（避免输出里出现 & 等）。
func MarshalJSON(v interface{}) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimRight(buf.String(), "\n"), nil
}

// FormatOutput 把工具输出转为文本。结构化结果尽量转成易读的多行文本。
func FormatOutput(out interface{}) string {
	switch v := out.(type) {
	case nil:
		return ""
	case string:
		return FormatText(v)
	default:
		raw, err := MarshalJSON(v)
		if err != nil {
			return fmt.Sprint(v)
		}
		return FormatText(raw)
	}
}

// FormatText 尝试把 JSON 文本转为易读格式；无法识别或无需转换时原样返回。
func FormatText(raw string) string {
	if formatted, ok := prettify(raw); ok {
		return formatted
	}
	return raw
}

// prettify 解析 JSON 并渲染为易读文本。
// 对于无法识别的普通 JSON（非工具包装结构），仅当它是单行压缩 JSON 时才重排，
// 避免改写工具返回的、已经格式化好的文件内容。
func prettify(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) < 2 || len(trimmed) > 1<<20 {
		return "", false
	}
	if trimmed[0] != '{' && trimmed[0] != '[' {
		return "", false
	}
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()
	var v interface{}
	if err := dec.Decode(&v); err != nil {
		return "", false
	}
	var extra interface{}
	if err := dec.Decode(&extra); err != io.EOF {
		return "", false
	}
	recognized := false
	for i := 0; i < 4; i++ {
		obj, ok := v.(map[string]interface{})
		if !ok {
			break
		}
		if q, ok := formatQuestionAnswer(obj); ok {
			return q, true
		}
		next, wrapped := unwrapToolEnvelope(obj)
		if !wrapped {
			break
		}
		v = next
		recognized = true
	}
	if !recognized {
		// 仅重排单行压缩 JSON；多行内容视为用户/工具的已有格式，保持原样。
		if strings.Contains(trimmed, "\n") {
			return "", false
		}
		if _, ok := v.(map[string]interface{}); !ok {
			if _, ok := v.([]interface{}); !ok {
				return "", false
			}
		}
	}
	return strings.TrimRight(renderToolValue(v, 0), "\n"), true
}

// unwrapToolEnvelope 解包 {"ok":true,"result":...} 之类的工具返回包装。
func unwrapToolEnvelope(obj map[string]interface{}) (interface{}, bool) {
	okVal, hasOK := obj["ok"]
	if !hasOK {
		return nil, false
	}
	okBool, isBool := okVal.(bool)
	if !isBool {
		return nil, false
	}
	res, hasRes := obj["result"]
	if !hasRes {
		return nil, false
	}
	if okBool {
		if w, _ := obj["warning"].(string); w != "" {
			return map[string]interface{}{"warning": w, "result": res}, true
		}
		return res, true
	}
	if errVal, has := obj["error"]; has {
		return map[string]interface{}{"error": errVal, "result": res}, true
	}
	return res, true
}

// formatQuestionAnswer 把 question 工具的返回（含 answered/answers）压缩为回答摘要，
// 不再重复展示完整问题定义。
func formatQuestionAnswer(obj map[string]interface{}) (string, bool) {
	answeredRaw, hasAnswered := obj["answered"]
	if !hasAnswered {
		// 用户拒绝回答时归一化的结果就是 {"declined": true}。
		if declined, _ := obj["declined"].(bool); declined {
			return "not answered (skipped)", true
		}
		// {"result": {ok, answered, answers}, "warning": ...} 外层包装，
		// 以及只保留 answers 的分片结果，同样按回答摘要展示。
		if res, ok := obj["result"].(map[string]interface{}); ok {
			if text, ok := formatQuestionAnswer(res); ok {
				if w, _ := obj["warning"].(string); w != "" {
					return text + "\n" + w, true
				}
				return text, true
			}
		}
		if _, ok := obj["answers"]; !ok {
			return "", false
		}
	} else if answered, _ := answeredRaw.(bool); !answered {
		return "not answered (skipped)", true
	}
	answers, ok := obj["answers"].(map[string]interface{})
	if !ok {
		return "", false
	}
	if len(answers) == 0 {
		return "answered (nothing selected)", true
	}
	keys := make([]string, 0, len(answers))
	for k := range answers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys)+1)
	lines = append(lines, "Answered:")
	for _, k := range keys {
		lines = append(lines, "  "+k+": "+answerValueString(answers[k]))
	}
	return strings.Join(lines, "\n"), true
}

func answerValueString(v interface{}) string {
	list, ok := v.([]interface{})
	if !ok {
		return scalarString(v)
	}
	parts := make([]string, 0, len(list))
	for _, it := range list {
		parts = append(parts, scalarString(it))
	}
	return strings.Join(parts, ", ")
}

func scalarString(v interface{}) string {
	switch val := v.(type) {
	case nil:
		return ""
	case string:
		return val
	case bool:
		return strconv.FormatBool(val)
	case json.Number:
		return val.String()
	case float64:
		return strconv.FormatFloat(val, 'f', -1, 64)
	default:
		return fmt.Sprint(val)
	}
}

// 常见字段优先展示的顺序，其余字段按字母序补在末尾。
var toolKeyOrder = []string{
	"command", "path", "file_path", "output", "stdout", "stderr",
	"exit_code", "error", "warning", "status", "message", "result", "content",
}

func orderedToolKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	seen := make(map[string]bool, len(m))
	for _, k := range toolKeyOrder {
		if _, ok := m[k]; ok {
			keys = append(keys, k)
			seen[k] = true
		}
	}
	rest := make([]string, 0, len(m)-len(keys))
	for k := range m {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	return append(keys, rest...)
}

// renderToolValue 把解析后的 JSON 值渲染为带缩进的多行文本。
func renderToolValue(v interface{}, indent int) string {
	pad := strings.Repeat("  ", indent)
	switch val := v.(type) {
	case map[string]interface{}:
		if len(val) == 0 {
			return pad + "{}"
		}
		var lines []string
		for _, k := range orderedToolKeys(val) {
			lines = append(lines, renderToolEntry(k, val[k], indent)...)
		}
		return strings.Join(lines, "\n")
	case []interface{}:
		if len(val) == 0 {
			return pad + "[]"
		}
		var lines []string
		for _, item := range val {
			switch item.(type) {
			case map[string]interface{}, []interface{}:
				itemLines := strings.Split(renderToolValue(item, indent+1), "\n")
				childPad := strings.Repeat("  ", indent+1)
				lines = append(lines, pad+"- "+strings.TrimPrefix(itemLines[0], childPad))
				lines = append(lines, itemLines[1:]...)
			default:
				lines = append(lines, pad+"- "+scalarString(item))
			}
		}
		return strings.Join(lines, "\n")
	default:
		return pad + scalarString(val)
	}
}

func renderToolEntry(key string, val interface{}, indent int) []string {
	pad := strings.Repeat("  ", indent)
	switch v := val.(type) {
	case string:
		if strings.Contains(v, "\n") {
			trimmed := strings.TrimRight(v, "\n")
			lines := []string{pad + key + ":"}
			for _, ln := range strings.Split(trimmed, "\n") {
				lines = append(lines, pad+"  "+ln)
			}
			return lines
		}
		return []string{pad + key + ": " + v}
	case map[string]interface{}:
		if len(v) == 0 {
			return []string{pad + key + ": {}"}
		}
		return append([]string{pad + key + ":"}, strings.Split(renderToolValue(v, indent+1), "\n")...)
	case []interface{}:
		if len(v) == 0 {
			return []string{pad + key + ": []"}
		}
		if allScalars(v) {
			return []string{pad + key + ": " + answerValueString(v)}
		}
		return append([]string{pad + key + ":"}, strings.Split(renderToolValue(v, indent+1), "\n")...)
	default:
		return []string{pad + key + ": " + scalarString(val)}
	}
}

func allScalars(list []interface{}) bool {
	for _, it := range list {
		switch it.(type) {
		case map[string]interface{}, []interface{}:
			return false
		}
	}
	return true
}
