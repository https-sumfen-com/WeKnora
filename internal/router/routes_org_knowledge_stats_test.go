package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type stubStatsServiceForRouter struct{}

func (stubStatsServiceForRouter) GetOrganizationKnowledgeContributionStats(
	_ context.Context,
	_ uint64,
	_ types.TenantRole,
	req *types.OrgKnowledgeContributionStatsRequest,
) (*types.OrgKnowledgeContributionStatsResponse, error) {
	return &types.OrgKnowledgeContributionStatsResponse{
		OrganizationID:  req.OrganizationID,
		ByUser:          []types.OrgKnowledgeUserContribution{},
		TeamDailyCounts: []types.OrgKnowledgeDailyCount{},
	}, nil
}

func TestOrgKnowledgeStatsRoutePolicyAndRBAC(t *testing.T) {
	gin.SetMode(gin.TestMode)
	enforce := true
	cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enforce}}
	g := &rbacGuards{cfg: cfg}

	var callerRole types.TenantRole
	var apiKeyScope *types.TenantAPIKeyScope
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		ctx := context.WithValue(c.Request.Context(), types.CallerContextKey, types.Caller{
			TenantID: 1,
			UserID:   "u-1",
			Role:     callerRole,
		})
		if apiKeyScope != nil {
			ctx = types.WithTenantAPIKeyScope(ctx, *apiKeyScope)
		}
		c.Request = c.Request.WithContext(ctx)
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Next()
	})
	v1 := engine.Group("/api/v1")
	v1.Use(g.ensureAPIKeyAuthorizer().Middleware())
	RegisterOrganizationRoutes(v1, &handler.OrganizationHandler{}, g)
	RegisterOrgKnowledgeStatsRoutes(v1, handler.NewOrgKnowledgeStatsHandler(stubStatsServiceForRouter{}), g)

	// Verify API-key policy matches /organizations/:id/members (no retrieve capability).
	policy := mustLookupAPIKeyPolicy(t, g, http.MethodGet, "/api/v1/organizations/:id/knowledge-contribution-stats")
	require.True(t, policy.RequireFullAccess)
	require.False(t, policyHasCapability(policy, types.APIKeyCapabilityRetrieve))
	require.True(t, policyHasCapability(policy, types.APIKeyCapabilityManageSpaces))
	require.False(t, policyHasCapability(policy, types.APIKeyCapabilityIngest))

	// Verify policy template matches registered gin routes (no drift).
	require.NotPanics(t, func() {
		g.assertAPIKeyPoliciesMatchRoutes(engine)
	})

	// Retrieve-only API key must be rejected (prevents reading member email PII).
	callerRole = types.TenantRoleViewer
	apiKeyScope = &types.TenantAPIKeyScope{
		ScopeType:    types.APIKeyScopeTenant,
		Capabilities: types.StringArray{string(types.APIKeyCapabilityRetrieve)},
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/organizations/org-1/knowledge-contribution-stats", nil))
	require.Equal(t, http.StatusForbidden, rec.Code)

	// manage_spaces API key passes API-key gate and reaches handler.
	apiKeyScope = &types.TenantAPIKeyScope{
		ScopeType:    types.APIKeyScopeTenant,
		Capabilities: types.StringArray{string(types.APIKeyCapabilityManageSpaces)},
	}
	rec = httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/organizations/org-1/knowledge-contribution-stats", nil))
	require.Equal(t, http.StatusOK, rec.Code)

	// full_access API key passes API-key gate and reaches handler.
	apiKeyScope = &types.TenantAPIKeyScope{
		ScopeType:  types.APIKeyScopeTenant,
		FullAccess: true,
	}
	rec = httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/organizations/org-1/knowledge-contribution-stats", nil))
	require.Equal(t, http.StatusOK, rec.Code)

	// JWT caller: empty / non-member role must be rejected by g.Viewer() when RBAC is enabled.
	apiKeyScope = nil
	callerRole = ""
	rec = httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/organizations/org-1/knowledge-contribution-stats", nil))
	require.Equal(t, http.StatusForbidden, rec.Code)

	// JWT Viewer+ roles pass RBAC guard and reach handler.
	for _, role := range []types.TenantRole{
		types.TenantRoleViewer,
		types.TenantRoleContributor,
		types.TenantRoleAdmin,
	} {
		callerRole = role
		rec = httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/organizations/org-1/knowledge-contribution-stats", nil))
		require.Equal(t, http.StatusOK, rec.Code, "role=%s should be allowed", role)
	}
}
