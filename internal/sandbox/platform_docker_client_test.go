package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/sandbox/admission"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type platformCapacityClient struct {
	RemoteSandboxClient
	rows    []RemoteSandboxSummary
	created int
}

func (f *platformCapacityClient) List(context.Context, RemoteListFilter) ([]RemoteSandboxSummary, error) {
	return f.rows, nil
}
func (f *platformCapacityClient) Create(_ context.Context, req RemoteCreateRequest) (RemoteSandboxHandle, error) {
	f.created++
	f.rows = append(f.rows, RemoteSandboxSummary{ID: "test", Metadata: cloneMetadata(req.Metadata)})
	return &dockerSandboxHandle{id: "test"}, nil
}

func TestPlatformAdmissionIsolatesOwnersAndBoundsCapacity(t *testing.T) {
	f := &platformCapacityClient{}
	c := &platformDockerClient{RemoteSandboxClient: f, registry: admission.NewMemory()}
	req := RemoteCreateRequest{Metadata: map[string]string{remoteMetadataTenantID: "10"}}
	ctx := func(name string) context.Context {
		return types.WithPrincipal(context.Background(), types.Principal{Type: types.PrincipalWebUser, ID: name})
	}
	for _, user := range []string{"a", "a", "b", "b", "c", "c"} {
		_, err := c.Create(ctx(user), req)
		require.NoError(t, err)
	}
	_, err := c.Create(ctx("d"), req)
	require.ErrorContains(t, err, "容量")
	require.Equal(t, 6, f.created)
	require.NotEqual(t, f.rows[0].Metadata[platformSandboxOwnerLabel], f.rows[2].Metadata[platformSandboxOwnerLabel])
	require.NotContains(t, req.Metadata, platformSandboxLabel, "do not mutate another caller's request")
}

func TestPlatformAdmissionRejectsUnverifiedAndExcessUser(t *testing.T) {
	f := &platformCapacityClient{}
	c := &platformDockerClient{RemoteSandboxClient: f, registry: admission.NewMemory()}
	req := RemoteCreateRequest{Metadata: map[string]string{remoteMetadataTenantID: "10"}}
	_, err := c.Create(context.Background(), req)
	require.ErrorContains(t, err, "verified")
	ctx := types.WithPrincipal(context.Background(), types.Principal{Type: types.PrincipalWebUser, ID: "a"})
	for range 2 {
		_, err = c.Create(ctx, req)
		require.NoError(t, err)
	}
	_, err = c.Create(ctx, RemoteCreateRequest{Metadata: map[string]string{remoteMetadataTenantID: "20"}})
	require.ErrorContains(t, err, "容量", "one web user cannot bypass quota by switching workspaces")
	require.Equal(t, 2, f.created)
}

func TestPlatformDockerEnvelopeBoundsAllWritableStorage(t *testing.T) {
	c := &DockerRemoteClient{settings: dockerRuntimeSettings{PlatformManaged: true, CPULimit: 2, MemoryBytes: 2 << 30, PidsLimit: 512}}
	host := c.hostConfig(RemoteNetworkPolicy{})
	require.True(t, host.ReadonlyRootfs)
	require.Empty(t, host.CapAdd)
	require.EqualValues(t, "none", host.NetworkMode)
	require.Contains(t, host.Tmpfs["/workspace"], "size=256m")
	require.Contains(t, host.Tmpfs, "/var/lib", "the activity marker and checkpoint store must remain writable")
	require.Empty(t, host.Mounts)
	require.Equal(t, int64(2<<30), host.Memory)
}

func TestPlatformCredentialsCannotBeReusedByWorkspaceOrProbe(t *testing.T) {
	root := t.TempDir()
	t.Setenv(PlatformSandboxTLSDirEnv, root)
	alias := filepath.Join(t.TempDir(), "alias")
	require.NoError(t, os.Symlink(root, alias))
	for _, path := range []string{root, filepath.Join(root, "nested"), alias} {
		_, err := dockerSettingsFromConfig(&Config{DockerImage: "test", DockerTLSCertPath: path})
		require.ErrorContains(t, err, "reserved")
	}
}
