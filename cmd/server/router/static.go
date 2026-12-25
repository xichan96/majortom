package router

import (
	"io/fs"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/xichan96/majortom/frontend"
)

// RegisterFrontend serves the embedded frontend SPA from the backend:
// static files under /assets are cached long-term; every other non-/api GET falls back to index.html.
func RegisterFrontend(r *gin.Engine) {
	dist, err := frontend.DistFS()
	if err != nil {
		r.NoRoute(func(c *gin.Context) { c.Status(http.StatusNotFound) })
		return
	}
	index, _ := fs.ReadFile(dist, "index.html")

	if st, err := fs.Stat(dist, "assets"); err == nil && st.IsDir() {
		if assets, err := fs.Sub(dist, "assets"); err == nil {
			assetServer := http.StripPrefix("/assets/", http.FileServer(http.FS(assets)))
			r.GET("/assets/*filepath", func(c *gin.Context) {
				c.Header("Cache-Control", "public, max-age=31536000, immutable")
				assetServer.ServeHTTP(c.Writer, c.Request)
			})
		}
	}

	r.NoRoute(func(c *gin.Context) {
		urlPath := c.Request.URL.Path
		if urlPath == "/api" || strings.HasPrefix(urlPath, "/api/") {
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
			return
		}
		if strings.HasPrefix(urlPath, "/assets/") {
			c.Status(http.StatusNotFound)
			return
		}
		if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
			c.Status(http.StatusNotFound)
			return
		}
		if len(index) == 0 {
			c.String(http.StatusServiceUnavailable, "frontend not built (run npm run build in frontend/)")
			return
		}
		c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
		c.Data(http.StatusOK, "text/html; charset=utf-8", index)
	})
}
