// Package frontend 把前端构建产物（Vite + React）嵌进二进制，由 HTTP 服务托管。
package frontend

import (
	"embed"
	"io/fs"
)

//go:embed dist
var Dist embed.FS

// DistFS 返回 dist 子树（已剥掉 dist/ 前缀）。
func DistFS() (fs.FS, error) {
	return fs.Sub(Dist, "dist")
}
