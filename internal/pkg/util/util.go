// Package util 提供跨包共享的文本、路径与文件辅助函数。
package util

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// ExpandHomePath 展开路径开头的 ~。
func ExpandHomePath(p string) string {
	if p == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
	}
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

// ClipUTF8 按 rune 截断字符串并追加省略号。
func ClipUTF8(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	return string(r[:maxRunes]) + "…"
}

// ClipRunes 按 rune 截断字符串并追加省略号。
func ClipRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// ClipMiddle 保留首尾、省略中间内容（按字节）。
func ClipMiddle(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	half := max / 2
	return s[:half] + fmt.Sprintf("\n... (%d bytes omitted) ...\n", len(s)-max) + s[len(s)-half:]
}

// PathExists 判断路径是否存在。
func PathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// SamePath 判断两个路径是否指向同一位置（忽略非正规化差异）。
func SamePath(a, b string) bool {
	aa, errA := filepath.Abs(a)
	bb, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return filepath.Clean(aa) == filepath.Clean(bb)
}
