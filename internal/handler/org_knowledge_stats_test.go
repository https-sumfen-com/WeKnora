package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type stubOrgKnowledgeStatsService struct {
	gotTenantID uint64
	gotRole     types.TenantRole
	gotReq      *types.OrgKnowledgeContributionStatsRequest
	resp        *types.OrgKnowledgeContributionStatsResponse
	err         error
}

func (s *stubOrgKnowledgeStatsService) GetOrganizationKnowledgeContributionStats(
	_ context.Context,
	tenantID uint64,
	callerTenantRole types.TenantRole,
	req *types.OrgKnowledgeContributionStatsRequest,
) (*types.OrgKnowledgeContributionStatsResponse, error) {
	s.gotTenantID = tenantID
	s.gotRole = callerTenantRole
	s.gotReq = req
	if s.err != nil {
		return nil, s.err
	}
	return s.resp, nil
}

func newOrgStatsTestContext(rawURL, orgID string, tenantID uint64, role types.TenantRole) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	req := httptest.NewRequest(http.MethodGet, rawURL, nil)
	ctx := types.WithCaller(req.Context(), types.Caller{TenantID: tenantID, UserID: "u-1", Role: role})
	c.Request = req.WithContext(ctx)
	c.Set(types.TenantIDContextKey.String(), tenantID)
	c.Params = gin.Params{{Key: "id", Value: orgID}}
	return c, recorder
}

func TestOrgKnowledgeStatsHandler_SuccessAndQueryParsing(t *testing.T) {
	svc := &stubOrgKnowledgeStatsService{
		resp: &types.OrgKnowledgeContributionStatsResponse{
			OrganizationID:              "org-123",
			KBCount:                     2,
			TotalDocs:                   5,
			PeriodAddedDocs:             3,
			PrevAddedDocs:               2,
			UnattributedCount:           1,
			UnattributedPeriodAddedDocs: 1,
			ByUser: []types.OrgKnowledgeUserContribution{
				{
					UserID:          "u-1",
					Email:           "alice@sumfen.com",
					ActorUserID:     "u-1",
					TotalDocs:       4,
					PeriodAddedDocs: 2,
					DailyCounts14D:  []types.OrgKnowledgeDailyCount{{Date: "2026-12-31", Count: 2}},
					LastUploadAt:    "2026-12-31T10:00:00+08:00",
				},
			},
			TeamDailyCounts: []types.OrgKnowledgeDailyCount{{Date: "2026-12-31", Count: 3}},
			Timezone:        "Asia/Shanghai",
			AsOfDate:        "2026-12-31",
			PeriodFrom:      "2026-12-18",
			PeriodUntil:     "2026-12-31",
			PrevFrom:        "2026-12-04",
			PrevUntil:       "2026-12-17",
			HeatmapFrom:     "2026-10-03",
			HeatmapUntil:    "2026-12-31",
			UpdatedAt:       "2026-12-31T12:00:00+08:00",
		},
	}
	h := NewOrgKnowledgeStatsHandler(svc)

	c, recorder := newOrgStatsTestContext(
		"/api/v1/organizations/org-123/knowledge-contribution-stats?kb_ids=kb-1,kb-2&kb_ids=kb-2,kb-3&period_from=2026-12-18&period_until=2026-12-31&prev_from=2026-12-04&prev_until=2026-12-17&as_of_date=2026-12-31&heatmap_from=2026-10-03&heatmap_until=2026-12-31&timezone=Asia/Shanghai",
		"org-123",
		42,
		types.TenantRoleViewer,
	)

	h.GetKnowledgeContributionStats(c)
	require.Empty(t, c.Errors)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, uint64(42), svc.gotTenantID)
	require.Equal(t, types.TenantRoleViewer, svc.gotRole)
	require.Equal(t, "org-123", svc.gotReq.OrganizationID)
	require.Equal(t, []string{"kb-1", "kb-2", "kb-3"}, svc.gotReq.KBIDs)
	require.Equal(t, "2026-12-18", svc.gotReq.PeriodFrom)
	require.Equal(t, "2026-12-31", svc.gotReq.PeriodUntil)
	require.Equal(t, "2026-12-04", svc.gotReq.PrevFrom)
	require.Equal(t, "2026-12-17", svc.gotReq.PrevUntil)
	require.Equal(t, "2026-12-31", svc.gotReq.AsOfDate)
	require.Equal(t, "2026-10-03", svc.gotReq.HeatmapFrom)
	require.Equal(t, "2026-12-31", svc.gotReq.HeatmapUntil)
	require.Equal(t, "Asia/Shanghai", svc.gotReq.Timezone)

	var body struct {
		Success bool                                        `json:"success"`
		Data    types.OrgKnowledgeContributionStatsResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	require.True(t, body.Success)
	require.Equal(t, "org-123", body.Data.OrganizationID)
	require.Equal(t, int64(5), body.Data.TotalDocs)
	require.Len(t, body.Data.ByUser, 1)
	require.Equal(t, "alice@sumfen.com", body.Data.ByUser[0].Email)
}

func TestOrgKnowledgeStatsHandler_ErrorMapping(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantHTTP int
	}{
		{name: "cross-org forbidden", err: service.ErrTenantNotInOrg, wantHTTP: http.StatusForbidden},
		{name: "org not found", err: service.ErrOrgNotFound, wantHTTP: http.StatusNotFound},
		{name: "invalid query", err: fmt.Errorf("%w: bad timezone", service.ErrInvalidStatsQuery), wantHTTP: http.StatusBadRequest},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewOrgKnowledgeStatsHandler(&stubOrgKnowledgeStatsService{err: tc.err})
			c, _ := newOrgStatsTestContext("/api/v1/organizations/org-x/knowledge-contribution-stats", "org-x", 7, types.TenantRoleViewer)
			h.GetKnowledgeContributionStats(c)
			require.Len(t, c.Errors, 1)
			appErr, ok := c.Errors[0].Err.(*apperrors.AppError)
			require.True(t, ok)
			require.Equal(t, tc.wantHTTP, appErr.HTTPCode)
		})
	}
}
