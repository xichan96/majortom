package tui

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xichan96/majortom/internal/app/agent"
	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"
)

func TestExtractImagePaths(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "shot.png")
	spaced := filepath.Join(dir, "Screen Shot 2026.png")
	txt := filepath.Join(dir, "notes.txt")
	for _, p := range []string{plain, spaced, txt} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fileURL := (&url.URL{Scheme: "file", Path: spaced}).String()

	cases := []struct {
		name      string
		input     string
		wantPaths []string
		wantRest  string
	}{
		{"plain path", plain, []string{plain}, ""},
		{"raw path with spaces", spaced, []string{spaced}, ""},
		{"backslash escaped", "  " + filepath.Dir(spaced) + "/Screen\\ Shot\\ 2026.png  ", []string{spaced}, ""},
		{"single quoted", "'" + spaced + "'", []string{spaced}, ""},
		{"double quoted with text", `看看 "` + spaced + `" 这张图`, []string{spaced}, "看看 这张图"},
		{"file url", fileURL, []string{spaced}, ""},
		{"mixed text", "看看 " + plain + " 这张图", []string{plain}, "看看 这张图"},
		{"multiple paths", plain + "\n" + "'" + spaced + "'", []string{plain, spaced}, ""},
		{"non-image file", txt, nil, txt},
		{"missing image ext path", filepath.Join(dir, "missing.png"), nil, filepath.Join(dir, "missing.png")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			paths, rest := extractImagePaths(tc.input)
			if len(paths) != len(tc.wantPaths) {
				t.Fatalf("paths = %v, want %v (rest=%q)", paths, tc.wantPaths, rest)
			}
			for i := range paths {
				if paths[i] != tc.wantPaths[i] {
					t.Fatalf("paths[%d] = %q, want %q", i, paths[i], tc.wantPaths[i])
				}
			}
			if rest != tc.wantRest {
				t.Fatalf("rest = %q, want %q", rest, tc.wantRest)
			}
		})
	}
}

func TestLooksLikeSlashCommand(t *testing.T) {
	if !looksLikeSlashCommand("/attach /tmp/a.png") {
		t.Fatal("/attach should be treated as slash command")
	}
	if looksLikeSlashCommand("/Users/me/a.png") {
		t.Fatal("absolute path should not be treated as slash command")
	}
	if looksLikeSlashCommand("hello /attach") {
		t.Fatal("plain text should not be treated as slash command")
	}
}

// TestSubmitAbsolutePathIsPlainChat verifies that an input starting with "/" but shaped like an
// absolute path (/Users/me/a.txt) is sent as a normal user message instead of being rejected as
// an unknown command.
func TestSubmitAbsolutePathIsPlainChat(t *testing.T) {
	rt := newSteerTestRuntime(t, "http://127.0.0.1:1/v1")
	m := newModel(context.Background(), rt, make(chan approvalReq), false)
	m.send = func(tea.Msg) {}
	m.input.SetValue("/Users/me/project/notes.txt")

	// A turn starts in the background (the cmd batches the spinner/blink ticks), so ignore the cmd
	// and only assert the transcript: the path must appear as a user message, not as a command error.
	_ = m.submit()
	if len(m.messages) == 0 {
		t.Fatal("expected the input to be sent as a user message")
	}
	last := m.messages[len(m.messages)-1]
	if last.Role != "user" || last.Content != "/Users/me/project/notes.txt" {
		t.Fatalf("absolute path should be sent as a user message, got %+v", m.messages)
	}
	for _, msg := range m.messages {
		if msg.Role == "system" && strings.Contains(msg.Content, "Unknown command") {
			t.Fatalf("absolute path must not be reported as an unknown command: %+v", m.messages)
		}
	}
}

// TestSubmitUnknownCommandStaysSystemNotice keeps the unknown-command notice for "/name" inputs.
func TestSubmitUnknownCommandStaysSystemNotice(t *testing.T) {
	rt := newSteerTestRuntime(t, "http://127.0.0.1:1/v1")
	m := newModel(context.Background(), rt, make(chan approvalReq), false)
	m.input.SetValue("/nosuchcmd")

	if cmd := m.submit(); cmd != nil {
		t.Fatalf("unexpected cmd: %v", cmd)
	}
	if len(m.messages) == 0 {
		t.Fatal("expected unknown-command notice")
	}
	last := m.messages[len(m.messages)-1]
	if last.Role != "system" || !strings.Contains(last.Content, "Unknown command") {
		t.Fatalf("expected unknown-command notice, got %+v", m.messages)
	}
}

func TestBracketedPasteImagePathAttaches(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "drag.png")
	if err := os.WriteFile(path, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := &model{styles: stylesFromDefault(), width: 100}
	m.input = NewInput(DefaultSuggestions())

	msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(path + "\n"), Paste: true}
	if _, cmd := m.handleKey(msg); cmd != nil {
		t.Fatalf("unexpected cmd: %v", cmd)
	}
	if len(m.pendingImages) != 1 || m.pendingImages[0].MimeType != "image/png" {
		t.Fatalf("expected image attached, got %+v", m.pendingImages)
	}
	if got := m.input.Value(); got != "" {
		t.Fatalf("path should not remain in input, got %q", got)
	}
	if len(m.messages) != 0 {
		t.Fatalf("attach should not append transcript notices, got %+v", m.messages)
	}
}

func TestSubmitTypedImagePathAttachesWithoutTurn(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "typed.png")
	if err := os.WriteFile(path, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := &model{styles: stylesFromDefault(), width: 100}
	m.input = NewInput(DefaultSuggestions())
	m.input.SetValue(path)

	if cmd := m.submit(); cmd != nil {
		t.Fatalf("unexpected cmd: %v", cmd)
	}
	if len(m.pendingImages) != 1 {
		t.Fatalf("expected image attached, got %+v", m.pendingImages)
	}
	if m.running {
		t.Fatal("should not start a turn for a bare image path")
	}
	if got := m.input.Value(); got != "" {
		t.Fatalf("input should be cleared, got %q", got)
	}
}

func TestLoadImageAttachment(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.gif")
	if err := os.WriteFile(path, []byte("GIF89a"), 0o600); err != nil {
		t.Fatal(err)
	}
	att, size, err := loadImageAttachment(path)
	if err != nil {
		t.Fatal(err)
	}
	if att.MimeType != "image/gif" || size != 6 || att.Data == "" {
		t.Fatalf("unexpected attachment: mime=%q size=%d", att.MimeType, size)
	}
	if _, _, err := loadImageAttachment(filepath.Join(dir, "a.txt")); err == nil {
		t.Fatal("expected error for unsupported format")
	}
}

func TestRawDroppedPathAutoAttaches(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Screen Shot.png")
	if err := os.WriteFile(path, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := &model{styles: stylesFromDefault(), width: 100}
	m.input = NewInput(DefaultSuggestions())

	// Dinotty 拖拽发送的是 shell 转义后的路径文本（无括号粘贴标记）。
	msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("'" + path + "'")}
	if _, cmd := m.handleKey(msg); cmd != nil {
		t.Fatalf("unexpected cmd: %v", cmd)
	}
	if len(m.pendingImages) != 1 {
		t.Fatalf("expected image attached, got %+v", m.pendingImages)
	}
	if got := m.input.Value(); got != "" {
		t.Fatalf("input should be cleared after auto attach, got %q", got)
	}
}

func TestImagePreviewRenders(t *testing.T) {
	t.Setenv("MAJORTOM_IMAGE_PROTOCOL", "off")
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 60), G: uint8(y * 60), B: 120, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	att := agent.Attachment{MimeType: "image/png", Data: base64.StdEncoding.EncodeToString(buf.Bytes())}
	st := stylesFromDefault()
	out := renderAttachmentPreviews([]agent.Attachment{att}, 100, &st, "image", messagePreviewMaxCols, messagePreviewMaxRows)
	if !strings.Contains(out, "4x4 PNG") {
		t.Fatalf("preview missing metadata: %q", out)
	}
	if !strings.Contains(out, "▀") || !strings.Contains(out, "\x1b[38;2;") {
		t.Fatalf("preview missing truecolor half-block output: %q", out)
	}
	pending := renderPendingImages([]agent.Attachment{att}, 100, st)
	if !strings.Contains(pending, "1 image(s) attached") || !strings.Contains(pending, "backspace removes last") {
		t.Fatalf("pending preview missing hint: %q", pending)
	}
}

func TestUserMessageRendersImagePreview(t *testing.T) {
	t.Setenv("MAJORTOM_IMAGE_PROTOCOL", "off")
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	msg := chatMessage{
		Role:    "user",
		Content: "看这张图",
		Images:  []agent.Attachment{{MimeType: "image/png", Data: base64.StdEncoding.EncodeToString(buf.Bytes())}},
	}
	st := stylesFromDefault()
	out := renderSingleMessage(msg, 100, newMarkdownRenderer(100), "", &st)
	if !strings.Contains(out, "2x2 PNG") || !strings.Contains(out, "▀") {
		t.Fatalf("user message missing image preview: %q", out)
	}
	if !strings.Contains(out, "看这张图") {
		t.Fatalf("user message missing text: %q", out)
	}
}

func TestBackspaceRemovesPendingImageWhenInputEmpty(t *testing.T) {
	m := &model{styles: stylesFromDefault(), width: 100}
	m.input = NewInput(DefaultSuggestions())
	m.pendingImages = []agent.Attachment{{MimeType: "image/png", Data: "AA=="}, {MimeType: "image/png", Data: "AQ=="}}

	if _, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyBackspace}); cmd != nil {
		t.Fatalf("unexpected cmd: %v", cmd)
	}
	if len(m.pendingImages) != 1 {
		t.Fatalf("expected one image left, got %d", len(m.pendingImages))
	}
	if len(m.messages) != 0 {
		t.Fatalf("remove should not append transcript notices, got %+v", m.messages)
	}

	// 输入框有文字时 Backspace 应只编辑文本，不删除附件。
	m.input.SetValue("hello")
	if _, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyBackspace}); len(m.pendingImages) != 1 {
		t.Fatalf("backspace with text should not remove image, got %d", len(m.pendingImages))
	}
	if got := m.input.Value(); got != "hell" {
		t.Fatalf("expected text edit, got %q", got)
	}
}

func TestDetachAllCommand(t *testing.T) {
	m := &model{styles: stylesFromDefault(), width: 100}
	m.input = NewInput(DefaultSuggestions())
	m.pendingImages = []agent.Attachment{{MimeType: "image/png", Data: "AA=="}, {MimeType: "image/png", Data: "AQ=="}}
	handled, _ := m.handleLocalCommand("/detach all")
	if !handled || len(m.pendingImages) != 0 {
		t.Fatalf("expected all images removed, handled=%v left=%d", handled, len(m.pendingImages))
	}
}
