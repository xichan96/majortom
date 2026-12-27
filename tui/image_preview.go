package tui

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"hash/fnv"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"strings"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/tui/styles"
)

const (
	pendingPreviewMaxCols = 64
	pendingPreviewMaxRows = 8
	messagePreviewMaxCols = 100
	messagePreviewMaxRows = 8
)

// sRGB <-> linear 转换，用于面积平均降采样时保持亮度与颜色准确。
var srgbToLinear [256]float64

func init() {
	for i := 0; i < 256; i++ {
		c := float64(i) / 255.0
		if c <= 0.04045 {
			srgbToLinear[i] = c / 12.92
		} else {
			srgbToLinear[i] = math.Pow((c+0.055)/1.055, 2.4)
		}
	}
}

func linearToSRGB(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	var c float64
	if v <= 0.0031308 {
		c = v * 12.92
	} else {
		c = 1.055*math.Pow(v, 1.0/2.4) - 0.055
	}
	return uint8(math.Round(c * 255))
}

var imagePreviewCache = &renderCache{items: make(map[string]string)}

func hashString(s string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	return h.Sum64()
}

func decodeAttachmentImage(att agent.Attachment) (image.Image, string, error) {
	data, err := base64.StdEncoding.DecodeString(att.Data)
	if err != nil {
		return nil, "", err
	}
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", err
	}
	return img, format, nil
}

// imagePreview 返回 ANSI 半块缩略图与元信息（如 1170x2532 PNG）。
// 解码失败（例如 webp）时 preview 为空，meta 退化为 MIME 与体积。
func imagePreview(att agent.Attachment, maxCols, maxRows int) (preview, meta string) {
	key := fmt.Sprintf("imgprev|%d|%d|%x", maxCols, maxRows, hashString(att.Data))
	if cached, ok := imagePreviewCache.get(key); ok {
		parts := strings.SplitN(cached, "\x00", 2)
		if len(parts) == 2 {
			return parts[1], parts[0]
		}
		return cached, ""
	}
	img, format, err := decodeAttachmentImage(att)
	if err != nil {
		size, _ := base64.StdEncoding.DecodeString(att.Data)
		meta = fmt.Sprintf("%s · %s", strings.ToUpper(strings.TrimPrefix(att.MimeType, "image/")), formatBytes(len(size)))
		imagePreviewCache.put(key, meta+"\x00")
		return "", meta
	}
	b := img.Bounds()
	meta = fmt.Sprintf("%dx%d %s", b.Dx(), b.Dy(), strings.ToUpper(format))
	preview = renderHalfBlockImage(img, maxCols, maxRows)
	imagePreviewCache.put(key, meta+"\x00"+preview)
	return preview, meta
}

func formatBytes(n int) string {
	if n >= 1<<20 {
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	if n >= 1<<10 {
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// renderHalfBlockImage 用 ▀ 半块字符 + 24 位真彩色把图片缩成终端单元格缩略图。
// 每个输出像素取其对应源区域的平均颜色（线性光空间），避免最近邻采样造成的失真。
func renderHalfBlockImage(img image.Image, maxCols, maxRows int) string {
	if maxCols < 1 || maxRows < 1 {
		return ""
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return ""
	}
	maxPixH := maxRows * 2
	scale := math.Min(float64(maxCols)/float64(w), float64(maxPixH)/float64(h))
	if scale > 1 {
		scale = 1 // 小图不放大，避免 1x1 占满整块预览
	}
	outW := int(math.Round(float64(w) * scale))
	outH := int(math.Round(float64(h) * scale))
	if outW < 1 {
		outW = 1
	}
	if outH < 1 {
		outH = 1
	}
	if outW > maxCols {
		outW = maxCols
	}
	if outH > maxPixH {
		outH = maxPixH
	}
	if outH%2 != 0 {
		outH++
	}

	const (
		bgR, bgG, bgB = 30.0 / 255.0, 30.0 / 255.0, 30.0 / 255.0
		maxSamples    = 32
	)
	bgLin := [3]float64{
		linearize(bgR), linearize(bgG), linearize(bgB),
	}

	grid := make([][]color.RGBA, outH)
	for y := 0; y < outH; y++ {
		grid[y] = make([]color.RGBA, outW)
		y0 := b.Min.Y + (y*h)/outH
		y1 := b.Min.Y + ((y+1)*h)/outH
		if y1 <= y0 {
			y1 = y0 + 1
		}
		if y1 > b.Max.Y {
			y1 = b.Max.Y
		}
		stepY := 1
		if dy := y1 - y0; dy > maxSamples {
			stepY = (dy + maxSamples - 1) / maxSamples
		}
		for x := 0; x < outW; x++ {
			x0 := b.Min.X + (x*w)/outW
			x1 := b.Min.X + ((x+1)*w)/outW
			if x1 <= x0 {
				x1 = x0 + 1
			}
			if x1 > b.Max.X {
				x1 = b.Max.X
			}
			stepX := 1
			if dx := x1 - x0; dx > maxSamples {
				stepX = (dx + maxSamples - 1) / maxSamples
			}
			var acc [3]float64
			n := 0.0
			for sy := y0; sy < y1; sy += stepY {
				for sx := x0; sx < x1; sx += stepX {
					c := color.NRGBAModel.Convert(img.At(sx, sy)).(color.NRGBA)
					a := float64(c.A) / 255.0
					acc[0] += srgbToLinear[c.R]*a + bgLin[0]*(1-a)
					acc[1] += srgbToLinear[c.G]*a + bgLin[1]*(1-a)
					acc[2] += srgbToLinear[c.B]*a + bgLin[2]*(1-a)
					n++
				}
			}
			if n == 0 {
				n = 1
			}
			grid[y][x] = color.RGBA{
				R: linearToSRGB(acc[0] / n),
				G: linearToSRGB(acc[1] / n),
				B: linearToSRGB(acc[2] / n),
				A: 255,
			}
		}
	}

	lines := make([]string, 0, outH/2)
	for row := 0; row < outH/2; row++ {
		var sb strings.Builder
		top := grid[row*2]
		bottom := grid[row*2+1]
		for x := 0; x < outW; x++ {
			t, bt := top[x], bottom[x]
			fmt.Fprintf(&sb, "\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm▀", t.R, t.G, t.B, bt.R, bt.G, bt.B)
		}
		sb.WriteString("\x1b[0m")
		lines = append(lines, sb.String())
	}
	return strings.Join(lines, "\n")
}

func linearize(c float64) float64 {
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

// renderAttachmentPreviews 渲染附件缩略图列表，用于待发送区和已发送的用户消息。
func renderAttachmentPreviews(atts []agent.Attachment, width int, s *styles.Styles, captionPrefix string, maxCols, maxRows int) string {
	if len(atts) == 0 {
		return ""
	}
	if width > 0 && maxCols > width-6 {
		maxCols = width - 6
	}
	if maxCols < 8 {
		maxCols = 8
	}
	var blocks []string
	for i, att := range atts {
		preview, meta := imagePreview(att, maxCols, maxRows)
		label := fmt.Sprintf("%s %d", captionPrefix, i+1)
		if meta != "" {
			label += " · " + meta
		}
		var b strings.Builder
		b.WriteString(s.Muted.PaddingLeft(2).Render(label))
		if preview == "" {
			b.WriteString("\n" + s.Subtle.PaddingLeft(2).Render("[preview unavailable]"))
		} else {
			for _, line := range strings.Split(preview, "\n") {
				b.WriteString("\n  " + line)
			}
		}
		blocks = append(blocks, b.String())
	}
	return strings.Join(blocks, "\n")
}

func renderPendingImages(atts []agent.Attachment, width int, s styles.Styles) string {
	hint := fmt.Sprintf("%d image(s) attached — sent with next message · backspace removes last (/detach all clears)", len(atts))
	// 支持内联图片协议的终端（如 Dinotty）在待发送区直接渲染真实图片。
	if inlineImageProtocol() != "" {
		if out := renderInlineImageBlocks(atts, width, &s, "📎 image"); out != "" {
			return out + "\n" + s.Muted.PaddingLeft(2).Render(hint)
		}
	}
	rows := pendingPreviewMaxRows
	if len(atts) > 1 {
		rows = pendingPreviewMaxRows / len(atts)
		if rows < 4 {
			rows = 4
		}
	}
	out := renderAttachmentPreviews(atts, width, &s, "📎 image", pendingPreviewMaxCols, rows)
	return out + "\n" + s.Muted.PaddingLeft(2).Render(hint)
}
