package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestPersonalMarketplacePinnedOwnerAndConsent(t *testing.T) {
	db := newPinTestDB(t)
	require.NoError(t, db.AutoMigrate(&types.TenantSandboxConfigEntity{}, &types.PersonalMarketplaceInstall{}))
	configs := repository.NewTenantSandboxConfigRepository(db)
	require.NoError(t, configs.Create(context.Background(), &types.TenantSandboxConfigEntity{
		ID: "platform", TenantID: 7, Name: "platform", SandboxType: "docker",
		Config: &types.TenantSandboxConfig{PlatformManaged: true, PlatformSkills: []types.PlatformSandboxSkill{{Name: "old-default"}}},
	}))
	pinner := NewSessionSandboxPinner(db)
	_, err := pinner.Pin(context.Background(), "s-1", SandboxPin{TenantID: 7, ConfigID: "platform"})
	require.NoError(t, err)
	a := types.WithPrincipal(context.Background(), types.Principal{Type: types.PrincipalWebUser, ID: "a"})
	b := types.WithPrincipal(context.Background(), types.Principal{Type: types.PrincipalWebUser, ID: "b"})
	installs := repository.NewPersonalMarketplaceRepository(db)
	require.NoError(t, installs.Put(a, &types.PersonalMarketplaceInstall{ID: uuid.NewString(), OwnerUserID: "a", Kind: "skill",
		MarketplaceID: "crop-calendar-planner", TenantID: 7, Name: "crop-calendar-planner", Instructions: "personal only"}))
	id, rows, personalOnly := skillsForRunWithPolicy(a, pinner, configs, nil, 99, "s-1", "other-config")
	require.Equal(t, "platform", id)
	require.True(t, personalOnly, "permission scope must follow the pin owner, not workspace 99")
	require.Len(t, rows, 1)
	require.Equal(t, "crop-calendar-planner", rows[0].Name)
	_, rows, personalOnly = skillsForRunWithPolicy(b, pinner, configs, nil, 99, "s-1", "other-config")
	require.True(t, personalOnly)
	require.Empty(t, rows, "neither another account's installs nor old platform defaults are grants")
	require.NoError(t, installs.Delete(a, "skill", "crop-calendar-planner"))
	_, rows, _ = skillsForRunWithPolicy(a, pinner, configs, nil, 99, "s-1", "other-config")
	require.Empty(t, rows, "uninstall revokes subsequent turns, including existing sessions")
}

func TestPersonalMarketplaceConnectorMetadataFollowsAccount(t *testing.T) {
	db := newPinTestDB(t)
	require.NoError(t, db.AutoMigrate(&types.MCPService{}, &types.MCPMetadata{}))
	repo := repository.NewMCPServiceRepository(db)
	a := types.WithPrincipal(context.Background(), types.Principal{Type: types.PrincipalWebUser, ID: "a"})
	b := types.WithPrincipal(context.Background(), types.Principal{Type: types.PrincipalWebUser, ID: "b"})
	svc := &types.MCPService{ID: uuid.NewString(), TenantID: 7, OwnerUserID: "a", Name: "private-metadata", Enabled: true}
	require.NoError(t, repo.Create(a, svc))
	metadata := NewMCPServiceService(repo, nil, nil).(interfaces.MCPMetadataService)
	require.NoError(t, metadata.PersistMCPMetadata(a, 99, svc.ID, []*types.MCPTool{{Name: "owned-tool"}}, "private instructions"))
	got, err := metadata.GetMCPMetadata(a, 7, svc.ID)
	require.NoError(t, err)
	require.Equal(t, "private instructions", got.Instructions)
	got, err = metadata.GetMCPMetadata(a, 99, svc.ID)
	require.NoError(t, err)
	require.Len(t, got.Tools, 1)
	_, err = metadata.GetMCPMetadata(b, 7, svc.ID)
	require.ErrorIs(t, err, types.ErrMCPServiceNotFound)
	summaries, err := metadata.ListMCPMetadataSummaries(a, 99, []*types.MCPService{svc})
	require.NoError(t, err)
	require.Equal(t, 1, summaries[svc.ID].ToolCount)
	summaries, err = metadata.ListMCPMetadataSummaries(b, 7, []*types.MCPService{svc})
	require.NoError(t, err)
	require.Empty(t, summaries)
}
