package tui

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"strings"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/tui/styles"
)

const (
	inlineImageMaxCols      = 80
	inlineImageMaxRows      = 8
	inlineImageBytesPerCell = 16 // 约每单元格 16 物理像素（含 Retina）
	inlineImageMaxPixels    = 2_200_000
	inlineImageMaxPCKBytes  = 4 << 20
)

// inlineImageProtocol 返回当前终端支持的内联图片协议；不支持时返回空串。
// Dinotty 通过 DINOTTY_IMAGE_PROTOCOL=iterm2 声明（xterm addon-image）。
// 也可用 MAJORTOM_IMAGE_PROTOCOL=iterm2 强制开启，或设为其他值关闭。
func inlineImageProtocol() string {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("MAJORTOM_IMAGE_PROTOCOL")))
	if v != "" {
		if v == "iterm2" || v == "iip" {
			return "iterm2"
		}
		return ""
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("DINOTTY_IMAGE_PROTOCOL")), "iterm2") {
		return "iterm2"
	}
	// iTerm2 / WezTerm 原生支持 OSC 1337；在 tmux 中需要额外 passthrough，先不冒险。
	if os.Getenv("TMUX") == "" {
		switch strings.ToLower(strings.TrimSpace(os.Getenv("TERM_PROGRAM"))) {
		case "iterm.app", "wezterm":
			return "iterm2"
		}
		if strings.EqualFold(strings.TrimSpace(os.Getenv("LC_TERMINAL")), "iterm2") {
			return "iterm2"
		}
	}
	return ""
}

func inlineImageMaxColsForWidth(width int) int {
	cols := inlineImageMaxCols
	if width > 0 && cols > width-8 {
		cols = width - 8
	}
	if cols < 16 {
		cols = 16
	}
	return cols
}

// inlineImageDims 根据终端单元格近似宽高比（高 ≈ 2×宽）计算显示的列数和行数。
// 行数会写入 IIP 头部与 majortomRows 标记，供渲染器按真实占用行数维护光标。
func inlineImageDims(imgW, imgH, maxCols int) (cols, rows int) {
	if imgW <= 0 || imgH <= 0 {
		cols = maxCols
	} else {
		cols = maxCols
		// 小图按约 8px/列的天然尺寸显示，不做过度放大。
		if natural := (imgW + 7) / 8; natural < cols {
			cols = natural
		}
		aspect := float64(imgH) / float64(imgW)
		if r := float64(cols) * aspect / 2.0; r > inlineImageMaxRows {
			cols = int(float64(inlineImageMaxRows) * 2.0 / aspect)
		}
		if cols < 4 {
			cols = 4
		}
		if cols > maxCols {
			cols = maxCols
		}
	}
	rows = 1
	if imgW > 0 && imgH > 0 {
		rows = int(math.Round(float64(cols) * float64(imgH) / float64(imgW) / 2.0))
		if rows < 1 {
			rows = 1
		}
		if rows > inlineImageMaxRows {
			rows = inlineImageMaxRows
		}
	}
	return cols, rows
}

func buildIIPSequence(data []byte, cols, rows int) string {
	payload := base64.StdEncoding.EncodeToString(data)
	// width/height 以单元格为单位并关闭 preserveAspectRatio，让终端把图片
	// 精确铺满 cols×rows 个单元格；majortomRows 供 bubbletea 渲染器同步光标行数。
	return fmt.Sprintf("\x1b]1337;File=inline=1;size=%d;width=%d;height=%d;preserveAspectRatio=0;majortomRows=%d:%s\x07",
		len(data), cols, rows, rows, payload)
}

// prepareInlinePayload 把原图缩放到与终端显示尺寸匹配的像素宽度并编码为
// PNG（过大时回退 JPEG），控制 PTY 输出的转义序列体积。
func prepareInlinePayload(img image.Image, cols int) ([]byte, error) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("empty image")
	}
	targetW := cols * inlineImageBytesPerCell
	if targetW < 64 {
		targetW = 64
	}
	scale := math.Min(1, float64(targetW)/float64(w))
	if float64(w)*float64(h)*scale*scale > inlineImageMaxPixels {
		scale = math.Sqrt(inlineImageMaxPixels / (float64(w) * float64(h)))
	}
	out := img
	if scale < 1 {
		dstW := int(math.Round(float64(w) * scale))
		dstH := int(math.Round(float64(h) * scale))
		if dstW < 1 {
			dstW = 1
		}
		if dstH < 1 {
			dstH = 1
		}
		out = resizeImageBox(img, dstW, dstH)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err == nil && buf.Len() <= inlineImageMaxPCKBytes {
		return buf.Bytes(), nil
	}
	buf.Reset()
	if err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// resizeImageBox 使用区域平均（最多 8×8 采样）缩放图片。
func resizeImageBox(img image.Image, dstW, dstH int) *image.RGBA {
	src := img.Bounds()
	sw, sh := src.Dx(), src.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	const maxSamples = 8
	for dy := 0; dy < dstH; dy++ {
		y0 := src.Min.Y + (dy*sh)/dstH
		y1 := src.Min.Y + ((dy+1)*sh)/dstH
		if y1 <= y0 {
			y1 = y0 + 1
		}
		if y1 > src.Max.Y {
			y1 = src.Max.Y
		}
		stepY := 1
		if d := y1 - y0; d > maxSamples {
			stepY = (d + maxSamples - 1) / maxSamples
		}
		for dx := 0; dx < dstW; dx++ {
			x0 := src.Min.X + (dx*sw)/dstW
			x1 := src.Min.X + ((dx+1)*sw)/dstW
			if x1 <= x0 {
				x1 = x0 + 1
			}
			if x1 > src.Max.X {
				x1 = src.Max.X
			}
			stepX := 1
			if d := x1 - x0; d > maxSamples {
				stepX = (d + maxSamples - 1) / maxSamples
			}
			var sr, sg, sb, sa uint64
			var n uint64
			for sy := y0; sy < y1; sy += stepY {
				for sx := x0; sx < x1; sx += stepX {
					r, g, bl, a := img.At(sx, sy).RGBA()
					sr += uint64(r)
					sg += uint64(g)
					sb += uint64(bl)
					sa += uint64(a)
					n++
				}
			}
			if n == 0 {
				continue
			}
			off := dst.PixOffset(dx, dy)
			dst.Pix[off] = uint8(sr / n >> 8)
			dst.Pix[off+1] = uint8(sg / n >> 8)
			dst.Pix[off+2] = uint8(sb / n >> 8)
			dst.Pix[off+3] = uint8(sa / n >> 8)
		}
	}
	return dst
}

// inlineImageSequence 生成单张附件的 iTerm2 内联图片序列行（带缓存）。
// 失败时返回空串，由调用方回退到半块缩略图。
func inlineImageSequence(att agent.Attachment, width int) (seqLine, meta string) {
	maxCols := inlineImageMaxColsForWidth(width)
	key := fmt.Sprintf("inlineimg|%d|%x", maxCols, hashString(att.Data))
	if cached, ok := imagePreviewCache.get(key); ok {
		parts := strings.SplitN(cached, "\x00", 2)
		if len(parts) == 2 {
			return parts[1], parts[0]
		}
		return "", ""
	}
	img, format, err := decodeAttachmentImage(att)
	if err != nil {
		imagePreviewCache.put(key, "\x00")
		return "", ""
	}
	b := img.Bounds()
	cols, rows := inlineImageDims(b.Dx(), b.Dy(), maxCols)
	data, err := prepareInlinePayload(img, cols)
	if err != nil {
		imagePreviewCache.put(key, "\x00")
		return "", ""
	}
	meta = fmt.Sprintf("%dx%d %s", b.Dx(), b.Dy(), strings.ToUpper(format))
	line := "  " + buildIIPSequence(data, cols, rows)
	imagePreviewCache.put(key, meta+"\x00"+line)
	return line, meta
}

// renderInlineImageBlocks 为已发送消息渲染真实图片（OSC 1337）。
// 任意一张图处理失败时返回空串，调用方回退半块缩略图。
func renderInlineImageBlocks(atts []agent.Attachment, width int, s *styles.Styles, captionPrefix string) string {
	if len(atts) == 0 || inlineImageProtocol() == "" {
		return ""
	}
	var blocks []string
	for i, att := range atts {
		line, meta := inlineImageSequence(att, width)
		if line == "" {
			return ""
		}
		label := fmt.Sprintf("%s %d", captionPrefix, i+1)
		if meta != "" {
			label += " · " + meta
		}
		caption := s.Muted.PaddingLeft(2).Render(label)
		blocks = append(blocks, caption+"\n"+line)
	}
	return strings.Join(blocks, "\n")
}

// isInlineImageLine 判断一行是否包含 OSC 1337 内联图片序列。
func isInlineImageLine(line string) bool {
	return strings.Contains(line, "\x1b]1337;")
}
