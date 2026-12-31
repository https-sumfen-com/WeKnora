package router

import (
	"net/http"

	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/gin-gonic/gin"
)

// RegisterOrgKnowledgeStatsRoutes registers the read-only organization
// knowledge contribution statistics endpoint alongside organization routes.
// Reuses the same Viewer+ RBAC guard and API-key capability envelope as
// GET /organizations/:id/members (denying retrieve-only keys because the
// response contains member email PII).
func RegisterOrgKnowledgeStatsRoutes(
	r *gin.RouterGroup,
	h *handler.OrgKnowledgeStatsHandler,
	g *rbacGuards,
) {
	if h == nil {
		return
	}
	g.apiKeyRoute(
		r,
		http.MethodGet,
		"/organizations/:id/knowledge-contribution-stats",
		apiKeyManageSpaces(apiKeyFullAccess()),
		g.Viewer(),
		h.GetKnowledgeContributionStats,
	)
}
