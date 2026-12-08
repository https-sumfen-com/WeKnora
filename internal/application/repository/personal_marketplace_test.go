package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestPersonalMarketplaceSameWorkspaceDifferentAccounts(t *testing.T) {
	configs, db := newSandboxConfigTestRepo(t)
	require.NoError(t, db.AutoMigrate(&types.PersonalMarketplaceInstall{}, &types.MCPService{}))
	r := NewPersonalMarketplaceRepository(db)
	a := types.WithPrincipal(context.Background(), types.Principal{Type: types.PrincipalWebUser, ID: "a"})
	b := types.WithPrincipal(context.Background(), types.Principal{Type: types.PrincipalWebUser, ID: "b"})
	row := &types.PersonalMarketplaceInstall{ID: uuid.NewString(), OwnerUserID: "a", Kind: "skill", MarketplaceID: "crop-calendar-planner", TenantID: 7, Name: "crop-calendar-planner", Instructions: "installed by A"}
	require.NoError(t, r.Put(a, row))
	_, err := r.Get(context.Background(), "skill", row.MarketplaceID)
	require.Error(t, err)
	other, err := r.Get(b, "skill", row.MarketplaceID)
	require.NoError(t, err)
	require.Nil(t, other)
	require.Error(t, r.Put(b, row))
	personal := configs.(interface {
		PersonalSkills(context.Context, uint64, string) ([]*types.TenantSkillEntity, error)
	})
	rows, err := personal.PersonalSkills(a, 7, "same-platform-config")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	rows, err = personal.PersonalSkills(b, 7, "same-platform-config")
	require.NoError(t, err)
	require.Empty(t, rows)
	require.NoError(t, r.Delete(b, "skill", row.MarketplaceID))
	stillThere, err := r.Get(a, "skill", row.MarketplaceID)
	require.NoError(t, err)
	require.NotNil(t, stillThere)
	require.NoError(t, r.Delete(a, "skill", row.MarketplaceID))
	rows, err = personal.PersonalSkills(a, 7, "same-platform-config")
	require.NoError(t, err)
	require.Empty(t, rows)
}

func TestPersonalMCPRepositoryDeniesGuessedIDsAndCrossAccountWrites(t *testing.T) {
	_, db := newSandboxConfigTestRepo(t)
	require.NoError(t, db.AutoMigrate(&types.MCPService{}))
	r := NewMCPServiceRepository(db)
	a := types.WithPrincipal(context.Background(), types.Principal{Type: types.PrincipalWebUser, ID: "a"})
	b := types.WithPrincipal(context.Background(), types.Principal{Type: types.PrincipalWebUser, ID: "b"})
	row := &types.MCPService{ID: uuid.NewString(), TenantID: 7, OwnerUserID: "a", Name: "personal-a", Enabled: true}
	require.NoError(t, r.Create(a, row))
	got, err := r.GetByID(b, 7, row.ID)
	require.NoError(t, err)
	require.Nil(t, got)
	list, err := r.List(b, 7)
	require.NoError(t, err)
	require.Empty(t, list)
	list, err = r.ListByIDs(b, 7, []string{row.ID})
	require.NoError(t, err)
	require.Empty(t, list)
	require.NoError(t, r.Delete(b, 7, row.ID))
	copy := *row
	copy.Name = "forged-update"
	require.NoError(t, r.Update(b, &copy))
	got, err = r.GetByID(a, 7, row.ID)
	require.NoError(t, err)
	require.Equal(t, "personal-a", got.Name)
	got, err = r.GetByID(a, 99, row.ID)
	require.NoError(t, err)
	require.NotNil(t, got, "personal ownership survives workspace switches")
}
