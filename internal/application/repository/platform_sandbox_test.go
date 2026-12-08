package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func platformHeadForTest() *types.TenantSandboxConfigEntity {
	return &types.TenantSandboxConfigEntity{
		ID: types.PlatformSandboxHeadID, TenantID: 0, Name: "__platform_default_sandbox__", SandboxType: "docker",
		Config: &types.TenantSandboxConfig{SandboxType: "docker", AllocationMode: types.SandboxAllocationSession,
			PlatformDefaultEnabled: true, Docker: &types.DockerSandboxConfig{
				Image: "sandbox@sha256:abc", Host: "tcp://172.16.1.132:2376", TLSCertPath: "/run/platform-tls",
				NetworkMode: "none", CPULimit: 2, MemoryLimitMB: 2048, PidsLimit: 512,
			}},
	}
}

func TestPlatformSandboxMaterializesIsolatedImmutableGenerations(t *testing.T) {
	repo, _ := newSandboxConfigTestRepo(t)
	ctx := context.Background()
	defaults := repo.(interface {
		DefaultSandboxConfig(context.Context, uint64) (*types.TenantSandboxConfigEntity, error)
	})
	head := platformHeadForTest()
	require.NoError(t, repo.Create(ctx, head))
	housekeeping, err := repo.ListAll(ctx)
	require.NoError(t, err)
	require.Empty(t, housekeeping, "the platform publication pointer is not an execution config")
	a, err := defaults.DefaultSandboxConfig(ctx, 10)
	require.NoError(t, err)
	b, err := defaults.DefaultSandboxConfig(ctx, 20)
	require.NoError(t, err)
	require.NotEqual(t, a.ID, b.ID)
	require.Equal(t, uint64(10), a.TenantID)
	require.True(t, a.Config.PlatformManaged)
	require.Equal(t, types.SandboxAllocationSession, a.Config.AllocationMode)
	require.Empty(t, a.Config.EnvVars)
	require.Nil(t, a.Config.VolumeMount)
	foreign, err := repo.GetByID(ctx, 20, a.ID)
	require.NoError(t, err)
	require.Nil(t, foreign)
	again, err := defaults.DefaultSandboxConfig(ctx, 10)
	require.NoError(t, err)
	require.Equal(t, a.ID, again.ID)
	head.Config.Docker.Image = "sandbox@sha256:def"
	require.NoError(t, repo.Update(ctx, head))
	newGeneration, err := defaults.DefaultSandboxConfig(ctx, 10)
	require.NoError(t, err)
	require.NotEqual(t, a.ID, newGeneration.ID)
	old, err := repo.GetByID(ctx, 10, a.ID)
	require.NoError(t, err)
	require.Equal(t, "sandbox@sha256:abc", old.Config.Docker.Image)
	head.Config.PlatformDefaultEnabled = false
	require.NoError(t, repo.Update(ctx, head))
	disabled, err := defaults.DefaultSandboxConfig(ctx, 30)
	require.NoError(t, err)
	require.Nil(t, disabled)
}

func TestPlatformSandboxRejectsSharedStateAndUnboundedResources(t *testing.T) {
	mutations := map[string]func(*types.TenantSandboxConfig){
		"shared user machine": func(c *types.TenantSandboxConfig) { c.AllocationMode = types.SandboxAllocationUser },
		"shared credentials":  func(c *types.TenantSandboxConfig) { c.EnvVars = map[string]string{"TOKEN": "not-a-real-secret"} },
		"shared volume":       func(c *types.TenantSandboxConfig) { c.VolumeMount = &types.VolumeMountConfig{Enabled: true} },
		"network":             func(c *types.TenantSandboxConfig) { c.Docker.NetworkMode = "bridge" },
		"cpu":                 func(c *types.TenantSandboxConfig) { c.Docker.CPULimit = 0 },
		"memory":              func(c *types.TenantSandboxConfig) { c.Docker.MemoryLimitMB = 4096 },
		"pids":                func(c *types.TenantSandboxConfig) { c.Docker.PidsLimit = 0 },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			repo, _ := newSandboxConfigTestRepo(t)
			head := platformHeadForTest()
			mutate(head.Config)
			require.NoError(t, repo.Create(context.Background(), head))
			row, err := repo.(interface {
				DefaultSandboxConfig(context.Context, uint64) (*types.TenantSandboxConfigEntity, error)
			}).DefaultSandboxConfig(context.Background(), 10)
			require.Error(t, err)
			require.Nil(t, row)
		})
	}
}
