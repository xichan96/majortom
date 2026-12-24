package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// HealthAPI is the health check endpoint.
func HealthAPI(c *gin.Context) {
	c.String(http.StatusOK, "ok")
}
