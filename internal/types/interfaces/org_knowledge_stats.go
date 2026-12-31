package interfaces

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// OrgKnowledgeStatsRepository executes read-only attribution queries across
// active knowledge documents in an organization's shared knowledge bases.
type OrgKnowledgeStatsRepository interface {
	ListKnowledgeAttributionByKBIDs(ctx context.Context, kbIDs []string) ([]types.OrgKnowledgeAttributionRow, error)
}

// OrgKnowledgeStatsService computes read-only member upload and daily
// contribution statistics for an organization's visible shared knowledge bases.
type OrgKnowledgeStatsService interface {
	GetOrganizationKnowledgeContributionStats(
		ctx context.Context,
		tenantID uint64,
		callerTenantRole types.TenantRole,
		req *types.OrgKnowledgeContributionStatsRequest,
	) (*types.OrgKnowledgeContributionStatsResponse, error)
}
