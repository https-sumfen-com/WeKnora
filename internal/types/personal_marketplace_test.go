package types

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPersonalMarketplaceOnlyAcceptsAuthenticatedWebPrincipal(t *testing.T) {
	for _, kind := range []string{PrincipalWebUser, PrincipalAPITenant, PrincipalAPIExternalUser, PrincipalIMUser, PrincipalEmbedVisitor} {
		ctx := WithPrincipal(context.Background(), Principal{Type: kind, ID: "account-a"})
		if kind == PrincipalWebUser {
			require.Equal(t, "account-a", PersonalMarketplaceUser(ctx))
		} else {
			require.Empty(t, PersonalMarketplaceUser(ctx))
		}
	}
	require.Empty(t, PersonalMarketplaceUser(context.WithValue(context.Background(), UserIDContextKey, "forged-web-user")))
	require.Empty(t, PersonalMarketplaceUser(nil))
}
