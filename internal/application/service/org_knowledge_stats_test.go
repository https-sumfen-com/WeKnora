package service

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type stubOrgRepoForStats struct {
	interfaces.OrganizationRepository
	org *types.Organization
	err error
}

func (s *stubOrgRepoForStats) GetByID(_ context.Context, _ string) (*types.Organization, error) {
	if s.err != nil {
		return nil, s.err
	}
	if s.org != nil {
		return s.org, nil
	}
	return &types.Organization{ID: "org-1", Name: "Test Org"}, nil
}

type stubKBShareServiceForStats struct {
	interfaces.KBShareService
	items []*types.OrganizationSharedKnowledgeBaseItem
	err   error
}

func (s *stubKBShareServiceForStats) ListSharedKnowledgeBasesInOrganization(
	_ context.Context, _ string, _ uint64, _ types.TenantRole,
) ([]*types.OrganizationSharedKnowledgeBaseItem, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.items, nil
}

type stubOrgKnowledgeStatsRepo struct {
	rows       []types.OrgKnowledgeAttributionRow
	err        error
	calledWith []string
}

func (s *stubOrgKnowledgeStatsRepo) ListKnowledgeAttributionByKBIDs(
	_ context.Context, kbIDs []string,
) ([]types.OrgKnowledgeAttributionRow, error) {
	s.calledWith = append([]string(nil), kbIDs...)
	if s.err != nil {
		return nil, s.err
	}
	return s.rows, nil
}

func makeDirectSharedKBItem(kbID string) *types.OrganizationSharedKnowledgeBaseItem {
	return &types.OrganizationSharedKnowledgeBaseItem{
		SharedKnowledgeBaseInfo: types.SharedKnowledgeBaseInfo{
			KnowledgeBase:  &types.KnowledgeBase{ID: kbID, Name: kbID},
			OrganizationID: "org-1",
		},
	}
}

func TestOrgKnowledgeStatsService_EmptyKnowledgeBases(t *testing.T) {
	statsRepo := &stubOrgKnowledgeStatsRepo{}
	svc := &orgKnowledgeStatsService{
		orgRepo:      &stubOrgRepoForStats{},
		shareService: &stubKBShareServiceForStats{items: nil},
		statsRepo:    statsRepo,
		now:          func() time.Time { return time.Date(2026, 12, 31, 4, 0, 0, 0, time.UTC) },
	}

	resp, err := svc.GetOrganizationKnowledgeContributionStats(
		context.Background(), 10, types.TenantRoleViewer,
		&types.OrgKnowledgeContributionStatsRequest{
			OrganizationID: "org-1",
			HeatmapFrom:    "2026-12-29",
			HeatmapUntil:   "2026-12-31",
		},
	)
	require.NoError(t, err)
	require.Empty(t, statsRepo.calledWith, "should not query repo when org has no shared KBs")
	require.Equal(t, "org-1", resp.OrganizationID)
	require.Equal(t, int64(0), resp.KBCount)
	require.Equal(t, int64(0), resp.TotalDocs)
	require.Equal(t, int64(0), resp.PeriodAddedDocs)
	require.Equal(t, int64(0), resp.PrevAddedDocs)
	require.Equal(t, int64(0), resp.UnattributedCount)
	require.Equal(t, int64(0), resp.UnattributedPeriodAddedDocs)
	require.NotNil(t, resp.ByUser)
	require.Empty(t, resp.ByUser)
	require.Equal(t, "Asia/Shanghai", resp.Timezone)
	require.Equal(t, "2026-12-31", resp.AsOfDate)
	require.Equal(t, "2026-12-18", resp.PeriodFrom)
	require.Equal(t, "2026-12-31", resp.PeriodUntil)
	require.Equal(t, "2026-12-04", resp.PrevFrom)
	require.Equal(t, "2026-12-17", resp.PrevUntil)
	require.Equal(t, []types.OrgKnowledgeDailyCount{
		{Date: "2026-12-29", Count: 0},
		{Date: "2026-12-30", Count: 0},
		{Date: "2026-12-31", Count: 0},
	}, resp.TeamDailyCounts)
}

func TestOrgKnowledgeStatsService_AggregationAndInvariants(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err)

	// Fixed now: 2026-12-31 12:00:00 +08:00
	fixedNow := time.Date(2026, 12, 31, 12, 0, 0, 0, shanghai)

	rows := []types.OrgKnowledgeAttributionRow{
		// Alice: 1 doc in prev window (2026-12-10 +08:00)
		{
			KnowledgeID:   "k1",
			CreatedAt:     time.Date(2026, 12, 10, 10, 0, 0, 0, shanghai),
			ActorUserID:   "u-alice",
			MatchedUserID: "u-alice",
			UserEmail:     "alice@sumfen.com",
		},
		// Alice: 1 doc at UTC 2026-12-17 16:30:00Z == 2026-12-18 00:30:00+08:00 (period_from boundary!)
		{
			KnowledgeID:   "k2",
			CreatedAt:     time.Date(2026, 12, 17, 16, 30, 0, 0, time.UTC),
			ActorUserID:   "u-alice",
			MatchedUserID: "u-alice",
			UserEmail:     "alice@sumfen.com",
		},
		// Alice: 1 doc on 2026-12-31 +08:00
		{
			KnowledgeID:   "k3",
			CreatedAt:     time.Date(2026, 12, 31, 9, 15, 0, 0, shanghai),
			ActorUserID:   "u-alice",
			MatchedUserID: "u-alice",
			UserEmail:     "alice@sumfen.com",
		},
		// Bob (soft-deleted user still matched): 1 doc in period on 2026-12-30 +08:00
		{
			KnowledgeID:   "k4",
			CreatedAt:     time.Date(2026, 12, 30, 20, 0, 0, 0, shanghai),
			ActorUserID:   "u-bob",
			MatchedUserID: "u-bob",
			UserEmail:     "bob@sumfen.com",
		},
		// Unattributed (no audit): in period on 2026-12-31 +08:00
		{
			KnowledgeID: "k5",
			CreatedAt:   time.Date(2026, 12, 31, 11, 0, 0, 0, shanghai),
		},
		// Unattributed (non-existent user): in prev window on 2026-12-12 +08:00
		{
			KnowledgeID:   "k6",
			CreatedAt:     time.Date(2026, 12, 12, 8, 0, 0, 0, shanghai),
			ActorUserID:   "api-key:42",
			MatchedUserID: "",
		},
		// Unattributed (empty actor): before prev window on 2026-11-01 +08:00
		{
			KnowledgeID: "k7",
			CreatedAt:   time.Date(2026, 11, 1, 8, 0, 0, 0, shanghai),
		},
	}

	// Include a non-direct (agent-carried) KB to verify it is excluded.
	agentKB := makeDirectSharedKBItem("kb-agent-only")
	agentKB.SourceFromAgent = &types.SourceFromAgentInfo{AgentID: "agent-1", AgentName: "Helper"}

	statsRepo := &stubOrgKnowledgeStatsRepo{rows: rows}
	svc := &orgKnowledgeStatsService{
		orgRepo: &stubOrgRepoForStats{},
		shareService: &stubKBShareServiceForStats{
			items: []*types.OrganizationSharedKnowledgeBaseItem{
				makeDirectSharedKBItem("kb-1"),
				makeDirectSharedKBItem("kb-2"),
				agentKB,
			},
		},
		statsRepo: statsRepo,
		now:       func() time.Time { return fixedNow },
	}

	resp, err := svc.GetOrganizationKnowledgeContributionStats(
		context.Background(), 10, types.TenantRoleViewer,
		&types.OrgKnowledgeContributionStatsRequest{
			OrganizationID: "org-1",
			AsOfDate:       "2026-12-31",
			PeriodFrom:     "2026-12-18",
			PeriodUntil:    "2026-12-31",
			PrevFrom:       "2026-12-04",
			PrevUntil:      "2026-12-17",
			HeatmapFrom:    "2026-12-30",
			HeatmapUntil:   "2026-12-31",
			Timezone:       "Asia/Shanghai",
		},
	)
	require.NoError(t, err)
	require.Equal(t, []string{"kb-1", "kb-2"}, statsRepo.calledWith)
	require.Equal(t, int64(2), resp.KBCount)
	require.Equal(t, int64(7), resp.TotalDocs)
	require.Equal(t, int64(4), resp.PeriodAddedDocs)
	require.Equal(t, int64(2), resp.PrevAddedDocs)
	require.Equal(t, int64(3), resp.UnattributedCount)
	require.Equal(t, int64(1), resp.UnattributedPeriodAddedDocs)
	require.Equal(t, fixedNow.Format(time.RFC3339), resp.UpdatedAt)

	// Verify strict invariants.
	var userTotalSum, userPeriodSum int64
	for _, u := range resp.ByUser {
		userTotalSum += u.TotalDocs
		userPeriodSum += u.PeriodAddedDocs
	}
	require.Equal(t, resp.TotalDocs, userTotalSum+resp.UnattributedCount)
	require.Equal(t, resp.PeriodAddedDocs, userPeriodSum+resp.UnattributedPeriodAddedDocs)

	require.Len(t, resp.ByUser, 2)
	// Alice ranks first (period=2, total=3), Bob second (period=1, total=1).
	alice := resp.ByUser[0]
	require.Equal(t, "u-alice", alice.UserID)
	require.Equal(t, "u-alice", alice.ActorUserID)
	require.Equal(t, "alice@sumfen.com", alice.Email)
	require.Equal(t, int64(3), alice.TotalDocs)
	require.Equal(t, int64(2), alice.PeriodAddedDocs)
	require.Equal(t, "2026-12-31T09:15:00+08:00", alice.LastUploadAt)
	require.Len(t, alice.DailyCounts14D, 14)
	require.Equal(t, types.OrgKnowledgeDailyCount{Date: "2026-12-18", Count: 1}, alice.DailyCounts14D[0])
	require.Equal(t, types.OrgKnowledgeDailyCount{Date: "2026-12-31", Count: 1}, alice.DailyCounts14D[13])

	bob := resp.ByUser[1]
	require.Equal(t, "u-bob", bob.UserID)
	require.Equal(t, "bob@sumfen.com", bob.Email)
	require.Equal(t, int64(1), bob.TotalDocs)
	require.Equal(t, int64(1), bob.PeriodAddedDocs)
	require.Equal(t, "2026-12-30T20:00:00+08:00", bob.LastUploadAt)
	require.Equal(t, types.OrgKnowledgeDailyCount{Date: "2026-12-30", Count: 1}, bob.DailyCounts14D[12])

	// Team daily counts include both attributed (Alice/Bob) and unattributed docs.
	require.Equal(t, []types.OrgKnowledgeDailyCount{
		{Date: "2026-12-30", Count: 1},
		{Date: "2026-12-31", Count: 2},
	}, resp.TeamDailyCounts)
}

func TestOrgKnowledgeStatsService_KBFilterAndAPIKeyVisibility(t *testing.T) {
	statsRepo := &stubOrgKnowledgeStatsRepo{}
	svc := &orgKnowledgeStatsService{
		orgRepo: &stubOrgRepoForStats{},
		shareService: &stubKBShareServiceForStats{
			items: []*types.OrganizationSharedKnowledgeBaseItem{
				makeDirectSharedKBItem("kb-1"),
				makeDirectSharedKBItem("kb-2"),
				makeDirectSharedKBItem("kb-3"),
			},
		},
		statsRepo: statsRepo,
		now:       func() time.Time { return time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC) },
	}

	// API key restricted to kb-1 and kb-2, caller asks for kb-2, kb-3, and foreign kb-999.
	ctx := types.WithTenantAPIKeyScope(context.Background(), types.TenantAPIKeyScope{
		KeyID:            1,
		KnowledgeBaseIDs: []string{"kb-1", "kb-2"},
	})
	resp, err := svc.GetOrganizationKnowledgeContributionStats(
		ctx, 10, types.TenantRoleViewer,
		&types.OrgKnowledgeContributionStatsRequest{
			OrganizationID: "org-1",
			KBIDs:          []string{"kb-2", "kb-3", "kb-999"},
		},
	)
	require.NoError(t, err)
	require.Equal(t, int64(1), resp.KBCount)
	require.Equal(t, []string{"kb-2"}, statsRepo.calledWith)
}

func TestOrgKnowledgeStatsService_CrossOrgAndDeletedOrgRejected(t *testing.T) {
	t.Run("cross-org non-member returns ErrTenantNotInOrg", func(t *testing.T) {
		statsRepo := &stubOrgKnowledgeStatsRepo{}
		svc := &orgKnowledgeStatsService{
			orgRepo:      &stubOrgRepoForStats{},
			shareService: &stubKBShareServiceForStats{err: ErrTenantNotInOrg},
			statsRepo:    statsRepo,
		}
		_, err := svc.GetOrganizationKnowledgeContributionStats(
			context.Background(), 99, types.TenantRoleViewer,
			&types.OrgKnowledgeContributionStatsRequest{OrganizationID: "org-other"},
		)
		require.ErrorIs(t, err, ErrTenantNotInOrg)
		require.Empty(t, statsRepo.calledWith)
	})

	t.Run("soft-deleted org returns ErrOrgNotFound", func(t *testing.T) {
		statsRepo := &stubOrgKnowledgeStatsRepo{}
		svc := &orgKnowledgeStatsService{
			orgRepo:      &stubOrgRepoForStats{err: repository.ErrOrganizationNotFound},
			shareService: &stubKBShareServiceForStats{items: []*types.OrganizationSharedKnowledgeBaseItem{makeDirectSharedKBItem("kb-1")}},
			statsRepo:    statsRepo,
		}
		_, err := svc.GetOrganizationKnowledgeContributionStats(
			context.Background(), 10, types.TenantRoleViewer,
			&types.OrgKnowledgeContributionStatsRequest{OrganizationID: "org-deleted"},
		)
		require.ErrorIs(t, err, ErrOrgNotFound)
		require.Empty(t, statsRepo.calledWith)
	})
}

func TestOrgKnowledgeStatsService_InvalidQueryValidation(t *testing.T) {
	svc := &orgKnowledgeStatsService{
		orgRepo:      &stubOrgRepoForStats{},
		shareService: &stubKBShareServiceForStats{},
		statsRepo:    &stubOrgKnowledgeStatsRepo{},
	}

	cases := []struct {
		name string
		req  *types.OrgKnowledgeContributionStatsRequest
	}{
		{name: "missing org", req: &types.OrgKnowledgeContributionStatsRequest{}},
		{name: "invalid timezone", req: &types.OrgKnowledgeContributionStatsRequest{OrganizationID: "org-1", Timezone: "Mars/Olympus"}},
		{name: "bad date format", req: &types.OrgKnowledgeContributionStatsRequest{OrganizationID: "org-1", PeriodFrom: "2026/12/01"}},
		{name: "period_from after period_until", req: &types.OrgKnowledgeContributionStatsRequest{OrganizationID: "org-1", PeriodFrom: "2026-12-20", PeriodUntil: "2026-12-10"}},
		{name: "only prev_from supplied", req: &types.OrgKnowledgeContributionStatsRequest{OrganizationID: "org-1", PrevFrom: "2026-12-01"}},
		{name: "heatmap range too large", req: &types.OrgKnowledgeContributionStatsRequest{OrganizationID: "org-1", HeatmapFrom: "2020-01-01", HeatmapUntil: "2026-12-31"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.GetOrganizationKnowledgeContributionStats(context.Background(), 10, types.TenantRoleViewer, tc.req)
			require.ErrorIs(t, err, ErrInvalidStatsQuery)
		})
	}
}
