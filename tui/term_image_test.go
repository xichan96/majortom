package tui

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/xichan96/majortom/internal/app/agent"
)

func TestInlineImageProtocolDetection(t *testing.T) {
	t.Setenv("MAJORTOM_IMAGE_PROTOCOL", "")
	t.Setenv("DINOTTY_IMAGE_PROTOCOL", "iterm2")
	t.Setenv("LC_TERMINAL", "")
	t.Setenv("TMUX", "")
	t.Setenv("TERM_PROGRAM", "dinotty")
	if got := inlineImageProtocol(); got != "iterm2" {
		t.Fatalf("DINOTTY_IMAGE_PROTOCOL=iterm2 should enable iterm protocol, got %q", got)
	}

	t.Setenv("DINOTTY_IMAGE_PROTOCOL", "")
	if got := inlineImageProtocol(); got != "" {
		t.Fatalf("expected no protocol by default, got %q", got)
	}

	t.Setenv("DINOTTY_IMAGE_PROTOCOL", "iterm2")
	t.Setenv("MAJORTOM_IMAGE_PROTOCOL", "off")
	if got := inlineImageProtocol(); got != "" {
		t.Fatalf("MAJORTOM_IMAGE_PROTOCOL=off should disable protocol, got %q", got)
	}
}

func TestInlineImageRendering(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 30), G: uint8(y * 30), B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	att := agent.Attachment{MimeType: "image/png", Data: base64.StdEncoding.EncodeToString(buf.Bytes())}

	t.Setenv("MAJORTOM_IMAGE_PROTOCOL", "iterm2")
	st := stylesFromDefault()
	msg := chatMessage{Role: "user", Content: "看看这张图", Images: []agent.Attachment{att}}
	out := renderSingleMessage(msg, 100, newMarkdownRenderer(100), "", &st)
	if !strings.Contains(out, "\x1b]1337;File=inline=1;size=") {
		t.Fatalf("missing OSC 1337 sequence: %q", out)
	}
	if !strings.Contains(out, "width=") || !strings.Contains(out, "height=") || !strings.Contains(out, "preserveAspectRatio=0") || !strings.Contains(out, "majortomRows=") || !strings.Contains(out, "8x8 PNG") {
		t.Fatalf("inline image output missing expected fields/caption: %q", out)
	}
	if strings.Contains(out, "▀") {
		t.Fatalf("inline mode should not fall back to half-block preview: %q", out)
	}
	// 校验载荷是合法 base64 PNG。
	idx := strings.Index(out, "majortomRows=")
	rest := out[idx:]
	if colon := strings.IndexByte(rest, ':'); colon >= 0 {
		rest = rest[colon+1:]
	}
	end := strings.IndexByte(rest, '\x07')
	if end < 0 {
		t.Fatalf("missing OSC terminator")
	}
	raw, err := base64.StdEncoding.DecodeString(rest[:end])
	if err != nil {
		t.Fatalf("invalid base64 payload: %v", err)
	}
	if _, err := png.Decode(bytes.NewReader(raw)); err != nil {
		t.Fatalf("payload is not a valid PNG: %v", err)
	}
	// 内联图片行不应被硬换行拆坏。
	wrapped := wrapTerminalLines(out, 20)
	findImageLine := func(s string) string {
		for _, ln := range strings.Split(s, "\n") {
			if isInlineImageLine(ln) {
				return ln
			}
		}
		return ""
	}
	if findImageLine(wrapped) == "" || findImageLine(wrapped) != findImageLine(out) {
		t.Fatalf("wrapTerminalLines should leave inline image line intact")
	}
}

func TestInlineImageFallsBackWhenUnsupported(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	att := agent.Attachment{MimeType: "image/png", Data: base64.StdEncoding.EncodeToString(buf.Bytes())}
	t.Setenv("MAJORTOM_IMAGE_PROTOCOL", "off")
	st := stylesFromDefault()
	msg := chatMessage{Role: "user", Content: "hi", Images: []agent.Attachment{att}}
	out := renderSingleMessage(msg, 100, newMarkdownRenderer(100), "", &st)
	if strings.Contains(out, "\x1b]1337;") {
		t.Fatalf("should not emit OSC 1337 when protocol disabled: %q", out)
	}
	if !strings.Contains(out, "▀") || !strings.Contains(out, "2x2 PNG") {
		t.Fatalf("expected half-block fallback preview: %q", out)
	}
}
