package types

import "time"

// OrgKnowledgeContributionStatsRequest carries query parameters for
// GET /organizations/:id/knowledge-contribution-stats.
type OrgKnowledgeContributionStatsRequest struct {
	OrganizationID string
	KBIDs          []string
	PeriodFrom     string
	PeriodUntil    string
	PrevFrom       string
	PrevUntil      string
	AsOfDate       string
	HeatmapFrom    string
	HeatmapUntil   string
	Timezone       string
}

// OrgKnowledgeDailyCount represents a single day's upload count in the
// requested timezone.
type OrgKnowledgeDailyCount struct {
	Date  string `json:"date"`
	Count int64  `json:"count"`
}

// OrgKnowledgeUserContribution aggregates document upload metrics for a
// single attributed user within an organization's shared knowledge bases.
type OrgKnowledgeUserContribution struct {
	UserID          string                   `json:"user_id"`
	Email           string                   `json:"email"`
	ActorUserID     string                   `json:"actor_user_id"`
	TotalDocs       int64                    `json:"total_docs"`
	PeriodAddedDocs int64                    `json:"period_added_docs"`
	DailyCounts14D  []OrgKnowledgeDailyCount `json:"daily_counts_14d"`
	LastUploadAt    string                   `json:"last_upload_at"`
}

// OrgKnowledgeContributionStatsResponse is the read-only payload returned by
// GET /organizations/:id/knowledge-contribution-stats.
type OrgKnowledgeContributionStatsResponse struct {
	OrganizationID              string                         `json:"organization_id"`
	KBCount                     int64                          `json:"kb_count"`
	TotalDocs                   int64                          `json:"total_docs"`
	PeriodAddedDocs             int64                          `json:"period_added_docs"`
	PrevAddedDocs               int64                          `json:"prev_added_docs"`
	UnattributedCount           int64                          `json:"unattributed_count"`
	UnattributedPeriodAddedDocs int64                          `json:"unattributed_period_added_docs"`
	ByUser                      []OrgKnowledgeUserContribution `json:"by_user"`
	TeamDailyCounts             []OrgKnowledgeDailyCount       `json:"team_daily_counts"`
	Timezone                    string                         `json:"timezone"`
	AsOfDate                    string                         `json:"as_of_date"`
	PeriodFrom                  string                         `json:"period_from"`
	PeriodUntil                 string                         `json:"period_until"`
	PrevFrom                    string                         `json:"prev_from"`
	PrevUntil                   string                         `json:"prev_until"`
	HeatmapFrom                 string                         `json:"heatmap_from"`
	HeatmapUntil                string                         `json:"heatmap_until"`
	UpdatedAt                   string                         `json:"updated_at"`
}

// OrgKnowledgeAttributionRow is the per-document attribution projection
// fetched from the read-only repository query.
type OrgKnowledgeAttributionRow struct {
	KnowledgeID   string    `gorm:"column:knowledge_id"`
	CreatedAt     time.Time `gorm:"column:created_at"`
	ActorUserID   string    `gorm:"column:actor_user_id"`
	MatchedUserID string    `gorm:"column:matched_user_id"`
	UserEmail     string    `gorm:"column:user_email"`
}
