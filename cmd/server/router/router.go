// Package router registers the HTTP / WebSocket routes of the majortom web service using Gin.
package router

import (
	"github.com/gin-gonic/gin"

	"github.com/xichan96/majortom/cmd/server/handler"
	"github.com/xichan96/majortom/cmd/server/middleware"
	"github.com/xichan96/majortom/internal/app/agent"
)

const maxJSONBodyBytes = 4 << 20

// New builds the Gin engine: global middleware + API routes + frontend static assets.
func New(rt *agent.Runtime) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(
		middleware.Recovery(),
		middleware.RequestID(),
		middleware.Logger(),
	)
	RegisterAPIRouter(r, rt)
	RegisterFrontend(r)
	return r
}

// RegisterAPIRouter registers all HTTP / WebSocket routes.
func RegisterAPIRouter(r *gin.Engine, rt *agent.Runtime) {
	h := handler.New(rt)

	r.GET("/healthz", handler.HealthAPI)

	api := r.Group("/api", middleware.NoCache())
	{
		api.GET("/permission-presets", h.PermissionPresetsAPI)
		sessions := api.Group("/sessions", middleware.BodyLimit(maxJSONBodyBytes))
		{
			sessions.GET("", h.ListSessionsAPI)
			sessions.GET("/search", h.SearchSessionsAPI)
			sessions.POST("", h.CreateSessionAPI)
			sessions.GET("/:id", h.GetSessionAPI)
			sessions.GET("/:id/traces", h.SessionTracesAPI)
			sessions.PATCH("/:id", h.RenameSessionAPI)
			sessions.POST("/:id/title/refresh", h.RefreshSessionTitleAPI)
			sessions.GET("/:id/permission", h.SessionPermissionAPI)
			sessions.PUT("/:id/permission", h.SetSessionPermissionAPI)
			sessions.DELETE("/:id", h.DeleteSessionAPI)
			sessions.GET("/:id/background-tasks", h.ListBackgroundTasksAPI)
			sessions.GET("/:id/background-tasks/:task_id", h.GetBackgroundTaskAPI)
			sessions.POST("/:id/background-tasks/:task_id/cancel", h.CancelBackgroundTaskAPI)
		}
		settings := api.Group("/settings", middleware.BodyLimit(maxJSONBodyBytes))
		{
			settings.GET("", h.GetSettingsAPI)
			settings.PUT("", h.PutSettingsAPI)
			settings.POST("/test", h.TestConnectionAPI)
			settings.POST("/roles", h.SaveRoleAPI)
			settings.DELETE("/roles/:name", h.DeleteRoleAPI)
			settings.GET("/skills/targets", h.SkillTargetsAPI)
			settings.POST("/skills/upload", h.UploadSkillAPI)
		}
		api.GET("/v1/ws", h.AgentWSAPI)

		// 文件浏览：设置模态里的通用文件树 / 文件查看器数据源。
		files := api.Group("/files")
		{
			files.GET("/roots", h.FileRootsAPI)
			files.GET("/list", h.ListFilesAPI)
			files.GET("/read", h.ReadFileAPI)
			files.GET("/raw", h.RawFileAPI)
			files.GET("/diff", h.DiffFileAPI)
			files.GET("/changes", h.FileChangesAPI)
		}

		// 定时任务（docs/adr/0004-scheduled-tasks.md）。
		tasks := api.Group("/scheduled-tasks", middleware.BodyLimit(maxJSONBodyBytes))
		{
			tasks.GET("", h.ListScheduledTasksAPI)
			tasks.POST("", h.CreateScheduledTaskAPI)
			tasks.GET("/:id", h.GetScheduledTaskAPI)
			tasks.PUT("/:id", h.UpdateScheduledTaskAPI)
			tasks.DELETE("/:id", h.DeleteScheduledTaskAPI)
			tasks.POST("/:id/run", h.RunScheduledTaskAPI)
			tasks.GET("/:id/runs", h.ScheduledTaskRunsAPI)
		}
	}
	// Keep the legacy WS path working.
	r.GET("/ws", h.AgentWSAPI)
}
