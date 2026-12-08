package mcp

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestPersonalMCPStaticCredentialCacheIsPrincipalScoped(t *testing.T) {
	svc := &types.MCPService{ID: "private", OwnerUserID: "a", Enabled: true}
	a := types.Principal{Type: types.PrincipalWebUser, ID: "a"}
	b := types.Principal{Type: types.PrincipalWebUser, ID: "b"}
	require.NotEqual(t, cacheKey(svc, a), cacheKey(svc, b))
	// Authorization must precede connection/cache lookup, even for a directly
	// supplied service object; no connection or network probe is needed here.
	manager := &MCPManager{}
	_, err := manager.GetOrCreateClient(types.WithPrincipal(context.Background(), b), svc)
	require.ErrorContains(t, err, "not accessible")
}

func TestPersonalMCPOAuthGrantFollowsAccountAndRejectsOtherUsers(t *testing.T) {
	repo := newFakeOAuthRepo()
	svc := &types.MCPService{ID: "personal", TenantID: 7, OwnerUserID: "a"}
	manager := NewOAuthManager(repo, fakeMCPServiceRepo{service: svc}, nil)
	a := types.Principal{Type: types.PrincipalWebUser, ID: "a"}
	b := types.Principal{Type: types.PrincipalWebUser, ID: "b"}
	require.NoError(t, repo.SaveTokenForPrincipal(context.Background(),
		&types.MCPOAuthToken{TenantID: 7, ServiceID: svc.ID, PrincipalType: a.Type, PrincipalID: a.ID,
			AccessToken: "test-private-token", ExpiresAt: time.Now().Add(time.Hour)}))
	status, err := manager.AuthorizationStatus(context.Background(), 99, a, svc.ID)
	require.NoError(t, err)
	require.True(t, status.Authorized)
	_, err = manager.AuthorizationStatus(context.Background(), 7, b, svc.ID)
	require.Error(t, err)
	require.Error(t, manager.Revoke(context.Background(), 7, b, svc.ID))
	require.NoError(t, manager.Revoke(context.Background(), 99, a, svc.ID))
	status, err = manager.AuthorizationStatus(context.Background(), 7, a, svc.ID)
	require.NoError(t, err)
	require.False(t, status.Authorized)
}
