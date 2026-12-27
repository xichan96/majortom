package tui

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/xichan96/majortom/internal/app/agent"
)

const maxImageBytes = 5 << 20

var (
	errNoClipboardImage = errors.New("no image in clipboard")
	errImageTooLarge    = errors.New("Image too large (max 5MB)")
	errUnsupportedImage = errors.New("Unsupported image format (png/jpg/jpeg/gif/webp)")
)

func imageMimeForPath(path string) (string, bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png":
		return "image/png", true
	case ".jpg", ".jpeg":
		return "image/jpeg", true
	case ".gif":
		return "image/gif", true
	case ".webp":
		return "image/webp", true
	}
	return "", false
}

func isImageFile(path string) bool {
	if _, ok := imageMimeForPath(path); !ok {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && !st.IsDir() && st.Mode().IsRegular()
}

// expandImagePath 规范化拖拽/粘贴得到的路径：去引号、解码 file:// URL、展开 ~。
func expandImagePath(p string) string {
	p = strings.TrimSpace(p)
	if len(p) >= 2 {
		if (p[0] == '\'' && p[len(p)-1] == '\'') || (p[0] == '"' && p[len(p)-1] == '"') {
			p = p[1 : len(p)-1]
		}
	}
	if strings.HasPrefix(strings.ToLower(p), "file://") {
		if u, err := url.Parse(p); err == nil && u.Path != "" {
			p = u.Path
		}
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			if p == "~" {
				p = home
			} else {
				p = filepath.Join(home, p[2:])
			}
		}
	}
	return p
}

// splitPathTokens 按 shell 风格切分输入：支持单/双引号与反斜杠转义（如 "a\ b.png"）。
func splitPathTokens(s string) []string {
	var tokens []string
	var cur strings.Builder
	inToken := false
	flush := func() {
		if inToken {
			tokens = append(tokens, cur.String())
			cur.Reset()
			inToken = false
		}
	}
	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case r == '\\' && i+1 < len(runes):
			i++
			cur.WriteRune(runes[i])
			inToken = true
		case r == '\'':
			inToken = true
			for i++; i < len(runes) && runes[i] != '\''; i++ {
				cur.WriteRune(runes[i])
			}
		case r == '"':
			inToken = true
			for i++; i < len(runes) && runes[i] != '"'; i++ {
				if runes[i] == '\\' && i+1 < len(runes) {
					i++
				}
				cur.WriteRune(runes[i])
			}
		case unicode.IsSpace(r):
			flush()
		default:
			cur.WriteRune(r)
			inToken = true
		}
	}
	flush()
	return tokens
}

// extractImagePaths 从用户输入（拖拽/粘贴的路径文本）中识别图片文件路径，
// 返回识别出的路径与剩余的普通文本。
func extractImagePaths(input string) ([]string, string) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return nil, ""
	}
	// 整个输入本身就是路径（允许未转义的空格，如拖拽产生的绝对路径）。
	if cand := expandImagePath(trimmed); isImageFile(cand) {
		return []string{cand}, ""
	}
	tokens := splitPathTokens(trimmed)
	if len(tokens) == 0 {
		return nil, input
	}
	var paths, rest []string
	for i := 0; i < len(tokens); {
		matched := 0
		matchedPath := ""
		// 从最长到最短尝试多词路径，兼容未转义的空格文件名。
		for j := len(tokens); j > i; j-- {
			cand := expandImagePath(strings.Join(tokens[i:j], " "))
			if isImageFile(cand) {
				matched = j - i
				matchedPath = cand
				break
			}
		}
		if matched > 0 {
			paths = append(paths, matchedPath)
			i += matched
			continue
		}
		rest = append(rest, tokens[i])
		i++
	}
	return paths, strings.Join(rest, " ")
}

func loadImageAttachment(p string) (agent.Attachment, int, error) {
	abs := expandImagePath(p)
	mime, ok := imageMimeForPath(abs)
	if !ok {
		return agent.Attachment{}, 0, errUnsupportedImage
	}
	st, err := os.Stat(abs)
	if err != nil || st.IsDir() {
		return agent.Attachment{}, 0, fmt.Errorf("Failed to read image: %s", p)
	}
	if st.Size() > maxImageBytes {
		return agent.Attachment{}, 0, errImageTooLarge
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return agent.Attachment{}, 0, err
	}
	if len(data) > maxImageBytes {
		return agent.Attachment{}, 0, errImageTooLarge
	}
	return agent.Attachment{MimeType: mime, Data: base64.StdEncoding.EncodeToString(data)}, len(data), nil
}

// addPendingImage 把图片加入待发送附件；不在滚动区追加文字提示，
// 界面通过输入框上方的图片预览/附件计数展示。
func (m *model) addPendingImage(att agent.Attachment) {
	m.pendingImages = append(m.pendingImages, att)
}

func (m *model) attachImageFile(p string) bool {
	att, _, err := loadImageAttachment(p)
	if err != nil {
		m.messages = append(m.messages, chatMessage{Role: "error", Content: err.Error()})
		return false
	}
	m.addPendingImage(att)
	return true
}

func (m *model) attachImageFiles(paths []string) int {
	added := 0
	for _, p := range paths {
		if m.attachImageFile(p) {
			added++
		}
	}
	return added
}

// removePendingImage 移除最近添加的待发送图片；没有附件时返回 false。
func (m *model) removePendingImage() bool {
	if len(m.pendingImages) == 0 {
		return false
	}
	m.pendingImages = m.pendingImages[:len(m.pendingImages)-1]
	return true
}

// attachClipboardImage 尝试从系统剪贴板读取图片并加入待发送附件。
func (m *model) attachClipboardImage() bool {
	data, mime, err := clipboardImageBytes()
	if err != nil || len(data) == 0 {
		return false
	}
	if len(data) > maxImageBytes {
		m.messages = append(m.messages, chatMessage{Role: "error", Content: errImageTooLarge.Error()})
		return true
	}
	m.addPendingImage(agent.Attachment{MimeType: mime, Data: base64.StdEncoding.EncodeToString(data)})
	return true
}

func clipboardImageBytes() ([]byte, string, error) {
	switch runtime.GOOS {
	case "darwin":
		return clipboardImageBytesDarwin()
	case "linux":
		return clipboardImageBytesLinux()
	}
	return nil, "", errNoClipboardImage
}

const clipboardImageJS = `ObjC.import("AppKit");
function run(argv) {
  var outPath = argv[0];
  var pb = $.NSPasteboard.generalPasteboard;
  var png = pb.dataForType($.NSPasteboardTypePNG);
  if (!png || png.isNil()) {
    var tiff = pb.dataForType($.NSPasteboardTypeTIFF);
    if (!tiff || tiff.isNil()) { return "none"; }
    var rep = $.NSBitmapImageRep.imageRepWithData(tiff);
    if (!rep || rep.isNil()) { return "none"; }
    png = rep.representationUsingTypeProperties($.NSPNGFileType, $({}));
  }
  if (!png || png.isNil()) { return "none"; }
  return png.writeToFileAtomically(outPath, true) ? "ok" : "fail";
}`

func clipboardImageBytesDarwin() ([]byte, string, error) {
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("majortom-clip-%d.png", time.Now().UnixNano()))
	defer os.Remove(tmp)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "osascript", "-l", "JavaScript", "-e", clipboardImageJS, tmp).Output()
	if err != nil {
		return nil, "", err
	}
	if strings.TrimSpace(string(out)) != "ok" {
		return nil, "", errNoClipboardImage
	}
	data, err := os.ReadFile(tmp)
	if err != nil || len(data) == 0 {
		return nil, "", errNoClipboardImage
	}
	return data, "image/png", nil
}

func clipboardImageBytesLinux() ([]byte, string, error) {
	if path, err := exec.LookPath("wl-paste"); err == nil {
		if out, err := exec.Command(path, "--type", "image/png").Output(); err == nil && len(out) > 0 {
			return out, "image/png", nil
		}
	}
	if path, err := exec.LookPath("xclip"); err == nil {
		if out, err := exec.Command(path, "-selection", "clipboard", "-t", "image/png", "-o").Output(); err == nil && len(out) > 0 {
			return out, "image/png", nil
		}
	}
	return nil, "", errNoClipboardImage
}
