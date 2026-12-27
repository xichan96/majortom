package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/formatters"
	"github.com/alecthomas/chroma/v2/lexers"

	"github.com/xichan96/majortom/tui/styles"
)

var (
	highlightMu     sync.Mutex
	highlightStyles = map[string]*chroma.Style{}
)

// 仅对明确的代码文件扩展名启用高亮，避免把普通文本/日志误判成代码。
var codeExtLang = map[string]string{
	".go": "go",
	".py": "python", ".pyw": "python",
	".js": "javascript", ".mjs": "javascript", ".cjs": "javascript", ".jsx": "jsx",
	".ts": "typescript", ".tsx": "tsx",
	".json": "json",
	".yaml": "yaml", ".yml": "yaml", ".toml": "toml",
	".sh": "bash", ".bash": "bash", ".zsh": "bash", ".fish": "fish",
	".rs": "rust", ".java": "java", ".kt": "kotlin", ".scala": "scala", ".swift": "swift",
	".c": "c", ".h": "c", ".cc": "cpp", ".cpp": "cpp", ".cxx": "cpp", ".hpp": "cpp",
	".cs": "csharp", ".rb": "ruby", ".php": "php", ".lua": "lua", ".pl": "perl",
	".html": "html", ".htm": "html", ".css": "css", ".scss": "scss",
	".xml": "xml", ".sql": "sql", ".proto": "protobuf", ".graphql": "graphql",
	".r": "r", ".dart": "dart", ".ex": "elixir", ".exs": "elixir",
}

// highlightStyle 按当前主题构建 chroma 样式并缓存。
func highlightStyle(s *styles.Styles) *chroma.Style {
	key := strings.Join([]string{
		string(s.Foreground), string(s.Secondary), string(s.MutedColor), string(s.Primary), string(s.ToolText),
		string(s.Success), string(s.Warning), string(s.Info), string(s.Accent), string(s.Error),
	}, "|")
	highlightMu.Lock()
	defer highlightMu.Unlock()
	if st, ok := highlightStyles[key]; ok {
		return st
	}
	name := fmt.Sprintf("majortom-tui-%d", len(highlightStyles))
	st := chroma.MustNewStyle(name, chroma.StyleEntries{
		chroma.Text:                string(s.ToolText),
		chroma.Keyword:             string(s.Accent),
		chroma.KeywordType:         string(s.Info),
		chroma.KeywordNamespace:    string(s.Accent),
		chroma.Comment:             string(s.MutedColor),
		chroma.CommentPreproc:      string(s.MutedColor),
		chroma.Name:                string(s.ToolText),
		chroma.NameFunction:        string(s.Primary),
		chroma.NameClass:           string(s.Info),
		chroma.NameBuiltin:         string(s.Accent),
		chroma.NameTag:             string(s.Info),
		chroma.NameAttribute:       string(s.Warning),
		chroma.NameConstant:        string(s.Warning),
		chroma.NameDecorator:       string(s.Warning),
		chroma.NameException:       string(s.Error),
		chroma.LiteralString:       string(s.Success),
		chroma.LiteralStringEscape: string(s.Warning),
		chroma.LiteralNumber:       string(s.Warning),
		chroma.Operator:            string(s.Info),
		chroma.Punctuation:         string(s.MutedColor),
		chroma.GenericDeleted:      string(s.Error),
		chroma.GenericInserted:     string(s.Success),
		chroma.GenericEmph:         "italic",
		chroma.GenericStrong:       "bold",
	})
	highlightStyles[key] = st
	return st
}

// highlightLines 用 chroma 把代码多行渲染成 ANSI 文本（每行独立、末尾带 reset）。
func highlightLines(code string, lex chroma.Lexer, s *styles.Styles) ([]string, bool) {
	if lex == nil || strings.TrimSpace(code) == "" {
		return nil, false
	}
	it, err := lex.Tokenise(nil, code)
	if err != nil {
		return nil, false
	}
	var buf bytes.Buffer
	if err := formatters.Get("terminal256").Format(&buf, highlightStyle(s), it); err != nil {
		return nil, false
	}
	out := strings.TrimSuffix(buf.String(), "\n")
	return strings.Split(out, "\n"), true
}

func lexerForFile(path string) chroma.Lexer {
	path = strings.Trim(path, "'\"`")
	if path == "" {
		return nil
	}
	ext := strings.ToLower(filepath.Ext(path))
	lang, ok := codeExtLang[ext]
	if !ok {
		return nil
	}
	if lex := lexers.Match(filepath.Base(path)); lex != nil && lex != lexers.Fallback {
		return lex
	}
	return lexers.Get(lang)
}

// lexerHintFromSummary 从工具摘要（命令或 file_path）里找代码文件扩展名推断语言。
func lexerHintFromSummary(summary string) chroma.Lexer {
	if summary == "" {
		return nil
	}
	// 优先 file_path=/path 参数
	for _, key := range []string{"file_path=", "path="} {
		if idx := strings.Index(summary, key); idx >= 0 {
			rest := summary[idx+len(key):]
			if end := strings.IndexAny(rest, ",)"); end >= 0 {
				rest = rest[:end]
			}
			if lex := lexerForFile(strings.TrimSpace(rest)); lex != nil {
				return lex
			}
		}
	}
	fields := strings.Fields(summary)
	for i := len(fields) - 1; i >= 0; i-- {
		tok := strings.Trim(fields[i], "'\"`,;()[]{}")
		if idx := strings.LastIndex(tok, "="); idx >= 0 {
			tok = tok[idx+1:]
		}
		if tok == "" || strings.Contains(tok, "://") {
			continue
		}
		if lex := lexerForFile(tok); lex != nil {
			return lex
		}
	}
	return nil
}

// analyseCode 对没有扩展名提示的代码片段做内容分析（含 JSON 校验）。
func analyseCode(code string) chroma.Lexer {
	trimmed := strings.TrimSpace(code)
	if trimmed == "" {
		return nil
	}
	if (strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")) && json.Valid([]byte(trimmed)) {
		return lexers.Get("json")
	}
	// 常见 Go 片段优先判定，避免 chroma 把 func 误判成 GDScript 等。
	if strings.Contains(trimmed, "package ") && (strings.Contains(trimmed, "func ") || strings.Contains(trimmed, "import ")) {
		return lexers.Get("go")
	}
	lex := lexers.Analyse(trimmed)
	if lex == nil || lex == lexers.Fallback || strings.EqualFold(lex.Config().Name, "plaintext") {
		return nil
	}
	return lex
}

// splitLineNumberPrefix 拆分 Read 工具输出里的 "123\t" 行号前缀。
func splitLineNumberPrefix(ln string) (prefix, body string, ok bool) {
	i := 0
	for i < len(ln) && ln[i] >= '0' && ln[i] <= '9' {
		i++
	}
	if i == 0 || i >= len(ln) || ln[i] != '\t' {
		return "", "", false
	}
	return ln[:i+1], ln[i+1:], true
}

// highlightToolContent 尝试为工具输出做语法高亮。
// 返回每行的显示文本及该行是否已自带 ANSI 样式（true 时调用方不要再叠普通文本色）。
func highlightToolContent(msg chatMessage, rawLines []string, s *styles.Styles) ([]string, []bool, bool) {
	hint := lexerHintFromSummary(msg.ToolSummary)

	// 1) Read 工具的行号 + 代码内容：行号用弱色，代码单独高亮。
	// 注意摘要里的路径可能被 120 字截断而丢失扩展名，此时回退到内容分析。
	if len(rawLines) > 0 {
		prefixes := make([]string, len(rawLines))
		codeLines := make([]string, len(rawLines))
		numbered := true
		for i, ln := range rawLines {
			prefix, body, ok := splitLineNumberPrefix(ln)
			if !ok {
				numbered = false
				break
			}
			prefixes[i] = prefix
			codeLines[i] = body
		}
		if numbered {
			// Expand tabs before lexing/measuring so highlighted lines match the
			// terminal width and share one indent ladder.
			expanded := make([]string, len(codeLines))
			for i, cl := range codeLines {
				expanded[i] = expandTabsANSI(cl, tabStop)
			}
			// Right-align line numbers in a fixed-width prefix so every code line
			// starts at the same column regardless of the number of digits.
			numWidth := 0
			for _, p := range prefixes {
				if d := len(p) - 1; d > numWidth {
					numWidth = d
				}
			}
			prefixText := make([]string, len(rawLines))
			for i := range rawLines {
				num := prefixes[i][:len(prefixes[i])-1]
				prefixText[i] = fmt.Sprintf("%*s ", numWidth, num)
			}
			lex := hint
			if lex == nil {
				lex = analyseCode(strings.Join(expanded, "\n"))
			}
			if hl, ok := highlightLines(strings.Join(expanded, "\n"), lex, s); ok && len(hl) == len(rawLines) {
				out := make([]string, len(rawLines))
				styled := make([]bool, len(rawLines))
				for i := range rawLines {
					out[i] = s.Subtle.Render(prefixText[i]) + hl[i]
					styled[i] = true
				}
				return out, styled, true
			}
			// No lexer matched: keep the normalized fixed-width prefix and expanded
			// code so Read output still aligns instead of falling back to raw tabs.
			out := make([]string, len(rawLines))
			styled := make([]bool, len(rawLines))
			for i := range rawLines {
				out[i] = s.Subtle.Render(prefixText[i]) + s.Tool.ContentLine.Render(expanded[i])
				styled[i] = true
			}
			return out, styled, true
		}
	}

	// 2) 工具格式化后的 stdout/output/content 区块高亮。
	if out, styled, ok := highlightLabeledBlocks(rawLines, hint, s); ok {
		return out, styled, true
	}

	// 3) 整个内容像代码时直接高亮。
	lex := hint
	if lex == nil {
		lex = analyseCode(strings.Join(rawLines, "\n"))
	}
	if lex != nil {
		if hl, ok := highlightLines(strings.Join(rawLines, "\n"), lex, s); ok && len(hl) == len(rawLines) {
			styled := make([]bool, len(rawLines))
			for i := range styled {
				styled[i] = true
			}
			return hl, styled, true
		}
	}
	return nil, nil, false
}

// highlightLabeledBlocks 高亮 "stdout:/output:/content:" 后面的缩进代码块。
func highlightLabeledBlocks(rawLines []string, hint chroma.Lexer, s *styles.Styles) ([]string, []bool, bool) {
	out := append([]string(nil), rawLines...)
	styled := make([]bool, len(rawLines))
	anyHighlighted := false
	for i := 0; i < len(rawLines); i++ {
		trimmed := strings.TrimSpace(rawLines[i])
		switch trimmed {
		case "stdout:", "output:", "content:", "stderr:":
		default:
			continue
		}
		j := i + 1
		var codeLines []string
		var idxs []int
		for j < len(rawLines) && strings.HasPrefix(rawLines[j], "  ") {
			codeLines = append(codeLines, strings.TrimPrefix(rawLines[j], "  "))
			idxs = append(idxs, j)
			j++
		}
		if len(idxs) == 0 {
			continue
		}
		for k := range codeLines {
			codeLines[k] = expandTabsANSI(codeLines[k], tabStop)
		}
		code := strings.Join(codeLines, "\n")
		lex := hint
		if lex == nil {
			lex = analyseCode(code)
		}
		if lex == nil {
			continue
		}
		hl, ok := highlightLines(code, lex, s)
		if !ok || len(hl) != len(codeLines) {
			continue
		}
		for k, idx := range idxs {
			out[idx] = "  " + hl[k]
			styled[idx] = true
		}
		anyHighlighted = true
		i = j - 1
	}
	if !anyHighlighted {
		return nil, nil, false
	}
	return out, styled, true
}
