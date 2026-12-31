package handler

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/application/service"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// OrgKnowledgeStatsHandler serves read-only organization knowledge contribution
// statistics endpoints.
type OrgKnowledgeStatsHandler struct {
	statsService interfaces.OrgKnowledgeStatsService
}

// NewOrgKnowledgeStatsHandler constructs a new OrgKnowledgeStatsHandler.
func NewOrgKnowledgeStatsHandler(statsService interfaces.OrgKnowledgeStatsService) *OrgKnowledgeStatsHandler {
	return &OrgKnowledgeStatsHandler{
		statsService: statsService,
	}
}

func parseOrgKnowledgeStatsKBIDs(rawValues []string) []string {
	if len(rawValues) == 0 {
		return nil
	}
	var out []string
	seen := make(map[string]struct{})
	for _, raw := range rawValues {
		for _, part := range strings.Split(raw, ",") {
			id := strings.TrimSpace(part)
			if id == "" {
				continue
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	return out
}

// GetKnowledgeContributionStats returns read-only member upload and daily
// contribution statistics for an organization's shared knowledge bases.
func (h *OrgKnowledgeStatsHandler) GetKnowledgeContributionStats(c *gin.Context) {
	ctx := c.Request.Context()
	orgID := strings.TrimSpace(c.Param("id"))
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	if tenantID == 0 {
		tenantID, _ = types.TenantIDFromContext(ctx)
	}
	callerTenantRole := types.TenantRoleFromContext(ctx)

	req := &types.OrgKnowledgeContributionStatsRequest{
		OrganizationID: orgID,
		KBIDs:          parseOrgKnowledgeStatsKBIDs(c.QueryArray("kb_ids")),
		PeriodFrom:     strings.TrimSpace(c.Query("period_from")),
		PeriodUntil:    strings.TrimSpace(c.Query("period_until")),
		PrevFrom:       strings.TrimSpace(c.Query("prev_from")),
		PrevUntil:      strings.TrimSpace(c.Query("prev_until")),
		AsOfDate:       strings.TrimSpace(c.Query("as_of_date")),
		HeatmapFrom:    strings.TrimSpace(c.Query("heatmap_from")),
		HeatmapUntil:   strings.TrimSpace(c.Query("heatmap_until")),
		Timezone:       strings.TrimSpace(c.Query("timezone")),
	}

	resp, err := h.statsService.GetOrganizationKnowledgeContributionStats(ctx, tenantID, callerTenantRole, req)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrTenantNotInOrg):
			c.Error(apperrors.NewForbiddenError("Your workspace is not a member of this organization"))
		case errors.Is(err, service.ErrOrgNotFound):
			c.Error(apperrors.NewNotFoundError("Organization not found"))
		case errors.Is(err, service.ErrInvalidStatsQuery):
			c.Error(apperrors.NewBadRequestError(err.Error()))
		default:
			logger.Errorf(ctx, "Failed to get organization knowledge contribution stats: %v", err)
			c.Error(apperrors.NewInternalServerError("Failed to get knowledge contribution stats"))
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    resp,
	})
}
