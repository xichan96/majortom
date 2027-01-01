package handler

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/xichan96/majortom/internal/app/agent"
	"github.com/xichan96/majortom/internal/appdto"
)

// SearchSessionsAPI serves GET /api/sessions/search: a full-text query over the persisted
// sessions (docs/designs/harness-borrowing.md §3.2 P1).
//
// Query parameters: q (required, whitespace-separated terms, all must match), fields
// (comma-separated, defaults to title/prompt/response/tool-call), limit (default 30),
// workspace (restrict to sessions whose working directory is this path; "current" means the
// runtime's current working directory).
func (h *Handler) SearchSessionsAPI(c *gin.Context) {
	q := strings.TrimSpace(c.Query("q"))
	if q == "" {
		c.JSON(http.StatusOK, appdto.SearchResult{
			Query:    "",
			Fields:   appdto.DefaultSearchFields,
			Hits:     []appdto.SearchHit{},
			Complete: true,
		})
		return
	}
	fields := parseSearchFields(c.Query("fields"))
	limit := 30
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "limit must be a positive integer"})
			return
		}
		limit = n
	}
	c.JSON(http.StatusOK, agent.SearchSessionsScoped(h.rt.Store, q, agent.SearchScope{
		Fields:    fields,
		Limit:     limit,
		Workspace: h.searchWorkspace(c.Query("workspace")),
	}))
}

// searchWorkspace resolves the workspace query parameter. "current" means the working
// directory the runtime is in right now, so a client can scope a search to the project it is
// looking at without spelling out the path.
func (h *Handler) searchWorkspace(raw string) string {
	ws := strings.TrimSpace(raw)
	if ws == "" {
		return ""
	}
	if strings.EqualFold(ws, "current") {
		if h.rt == nil {
			return ""
		}
		return h.rt.WorkspaceDir()
	}
	return ws
}

// parseSearchFields splits the comma-separated fields parameter and keeps only the known
// field names, so a typo cannot silently widen a query to every field.
func parseSearchFields(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	known := make(map[string]struct{}, len(appdto.AllSearchFields))
	for _, f := range appdto.AllSearchFields {
		known[f] = struct{}{}
	}
	out := make([]string, 0, 4)
	for _, part := range strings.Split(raw, ",") {
		f := strings.TrimSpace(part)
		if f == "" {
			continue
		}
		if _, ok := known[f]; !ok {
			continue
		}
		out = append(out, f)
	}
	return out
}
