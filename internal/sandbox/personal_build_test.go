package sandbox

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/system"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/require"
)

type fakePersonalBuildEngine struct {
	*fakeDockerEngine
	pauseErr error
	paused   []string
	rootful  bool
}

func (f *fakePersonalBuildEngine) Info(context.Context, client.InfoOptions) (client.SystemInfoResult, error) {
	if f.rootful {
		return client.SystemInfoResult{Info: system.Info{CgroupVersion: "2", MemoryLimit: true}}, nil
	}
	return client.SystemInfoResult{Info: system.Info{SecurityOptions: []string{"name=rootless"}, CgroupVersion: "2", MemoryLimit: true}}, nil
}

func (f *fakePersonalBuildEngine) ImageInspect(ctx context.Context, image string, options ...client.ImageInspectOption) (client.ImageInspectResult, error) {
	result, err := f.fakeDockerEngine.ImageInspect(ctx, image, options...)
	result.Os = "linux"
	result.Architecture = "amd64"
	return result, err
}

func (f *fakePersonalBuildEngine) ContainerPause(_ context.Context, id string, _ client.ContainerPauseOptions) (client.ContainerPauseResult, error) {
	f.paused = append(f.paused, id)
	return client.ContainerPauseResult{}, f.pauseErr
}
func (f *fakePersonalBuildEngine) ContainerRemove(ctx context.Context, id string, options client.ContainerRemoveOptions) (client.ContainerRemoveResult, error) {
	result, err := f.fakeDockerEngine.ContainerRemove(ctx, id, options)
	if err == nil {
		var remaining []container.Summary
		for _, item := range f.list {
			if item.ID != id {
				remaining = append(remaining, item)
			}
		}
		f.list = remaining
	}
	return result, err
}
func personalBuildFixture() (*PersonalBuildEngine, *fakePersonalBuildEngine) {
	f := &fakePersonalBuildEngine{fakeDockerEngine: newFakeDockerEngine()}
	image := "fixture/sandbox@sha256:" + strings.Repeat("a", 64)
	f.imagePresent[image] = true
	return &PersonalBuildEngine{api: f, image: image}, f
}

func TestPersonalBuildCreatesOnlyBoundedOfflineTaskResources(t *testing.T) {
	for _, download := range []bool{false, true} {
		e, f := personalBuildFixture()
		task, token := uuid.NewString(), uuid.NewString()
		c, err := e.Create(context.Background(), task, token, download)
		require.NoError(t, err)
		require.NotNil(t, c)
		require.Len(t, f.created, 1)
		o := f.created[0]
		require.Equal(t, "none", string(o.HostConfig.NetworkMode))
		require.True(t, o.HostConfig.ReadonlyRootfs)
		require.Equal(t, []string{"ALL"}, []string(o.HostConfig.CapDrop))
		require.Empty(t, o.HostConfig.CapAdd)
		require.Empty(t, o.HostConfig.Binds)
		require.Empty(t, o.HostConfig.Mounts)
		require.Empty(t, o.HostConfig.PortBindings)
		require.EqualValues(t, 1792<<20, o.HostConfig.Memory)
		require.EqualValues(t, 1_000_000_000, o.HostConfig.NanoCPUs)
		require.Equal(t, 750, o.HostConfig.OomScoreAdj)
		require.Equal(t, "none", o.HostConfig.LogConfig.Type)
		require.Contains(t, o.HostConfig.Tmpfs["/tmp"], "noexec")
		require.Contains(t, o.HostConfig.Tmpfs[SkillsImageRoot], ",exec,")
		_, helperMount := o.HostConfig.Tmpfs["/run/weknora-personal"]
		require.Equal(t, download, helperMount)
		require.Equal(t, task, o.Config.Labels[personalTaskLabel])
		require.Equal(t, token, o.Config.Labels[personalTokenLabel])
		require.NotContains(t, o.Config.Labels, dockerManagedLabel)
		if !download {
			_, err := c.StartDownloadBridge(context.Background(), strings.NewReader("helper"), nil)
			require.Error(t, err)
		}
	}
}

func TestPersonalBuildRefusesCapacityWithoutStoppingOtherWork(t *testing.T) {
	e, f := personalBuildFixture()
	f.list = []container.Summary{{ID: "existing"}}
	f.inspect["existing"] = container.InspectResponse{HostConfig: &container.HostConfig{Resources: container.Resources{Memory: 13 << 30, NanoCPUs: 1_000_000_000}}}
	_, err := e.Create(context.Background(), uuid.NewString(), uuid.NewString(), true)
	require.ErrorIs(t, err, ErrPersonalBuildCapacity)
	require.Empty(t, f.created)
	require.Empty(t, f.removed)
	_, err = e.Create(context.Background(), "../task", uuid.NewString(), true)
	require.Error(t, err)
	f.rootful = true
	_, err = e.Create(context.Background(), uuid.NewString(), uuid.NewString(), true)
	require.Error(t, err, "rootful Docker must never receive a build create")
	require.Empty(t, f.created)
}

func TestPersonalBuildReservesSimultaneousExporterCPU(t *testing.T) {
	e, f := personalBuildFixture()
	f.list = []container.Summary{{ID: "existing"}}
	f.inspect["existing"] = container.InspectResponse{HostConfig: &container.HostConfig{Resources: container.Resources{Memory: 1 << 30, NanoCPUs: 6_000_000_000}}}
	_, err := e.Create(context.Background(), uuid.NewString(), uuid.NewString(), false)
	require.ErrorIs(t, err, ErrPersonalBuildCapacity, "one CPU fits, but its .25 CPU exporter would exceed the seven CPU admission envelope")
	require.Empty(t, f.created)
	require.Empty(t, f.removed)
}

func TestPersonalBuildCleanupChecksBothLabelsAndConfirmsRemoval(t *testing.T) {
	e, f := personalBuildFixture()
	task, token := uuid.NewString(), uuid.NewString()
	f.list = []container.Summary{{ID: "unrelated", Labels: map[string]string{personalBuildLabel: "true", personalTaskLabel: task, personalTokenLabel: uuid.NewString()}}}
	require.Error(t, e.Cleanup(context.Background(), task, token))
	require.Empty(t, f.removed)
	f.list[0] = container.Summary{ID: "own-task", Labels: map[string]string{personalBuildLabel: "true", personalTaskLabel: task, personalTokenLabel: token}}
	require.NoError(t, e.Cleanup(context.Background(), task, token))
	require.Equal(t, []string{"own-task"}, f.removed)
	require.Len(t, f.listFilters, 3)
}

func TestPersonalBuildCannotExportUnfrozenOrOutsideSkillDirectory(t *testing.T) {
	e, f := personalBuildFixture()
	c := &PersonalBuildContainer{engine: e, id: "own-container", taskID: uuid.NewString(), token: uuid.NewString()}
	_, err := c.FreezeAndArchive(context.Background(), "/etc")
	require.Error(t, err)
	require.Empty(t, f.paused)
	f.pauseErr = errors.New("freezer unsupported")
	_, err = c.FreezeAndArchive(context.Background(), SkillsImageRoot+"/demo")
	require.Error(t, err)
	require.Empty(t, f.created)
	f.pauseErr = nil
	f.execStdout = "fixture archive"
	r, err := c.FreezeAndArchive(context.Background(), SkillsImageRoot+"/demo")
	require.NoError(t, err)
	body, err := io.ReadAll(r)
	require.NoError(t, err)
	require.Equal(t, "fixture archive", string(body))
	require.NoError(t, r.Close())
	require.Len(t, f.created, 1)
	exporter := f.created[0]
	require.Equal(t, "container:own-container", string(exporter.HostConfig.PidMode))
	require.Equal(t, "1000", exporter.Config.User)
	require.True(t, exporter.HostConfig.ReadonlyRootfs)
	require.Equal(t, []string{"ALL"}, []string(exporter.HostConfig.CapDrop))
	require.Empty(t, exporter.HostConfig.CapAdd)
	require.Empty(t, exporter.HostConfig.Mounts)
	require.Empty(t, exporter.HostConfig.Binds)
	require.EqualValues(t, 256<<20, exporter.HostConfig.Memory)
	require.Contains(t, f.execOptions[0].Cmd, "/proc/1/root/opt/weknora/tenant/skills")
}

func TestPersonalBuildEnvironmentDoesNotInheritCredentialsOrLoaderHooks(t *testing.T) {
	argv, err := personalBuildCommand([]string{"python3", "--version"}, []string{"PATH=/private/skill/.venv/bin:/usr/bin"})
	require.NoError(t, err)
	require.Equal(t, []string{"/usr/bin/env", "-i"}, argv[:2])
	for _, pair := range []string{"DATABASE_URL=must-not-pass", "REDIS_PASSWORD=must-not-pass", "NODE_OPTIONS=--require=evil", "LD_PRELOAD=/evil.so", "BASH_ENV=/evil.sh", "GITHUB_TOKEN=secret"} {
		_, err := personalBuildCommand([]string{"true"}, []string{pair})
		require.Error(t, err)
	}
	var out strings.Builder
	left := int64(3)
	w := &personalBuildOutput{&out, &left}
	_, err = w.Write([]byte("too large"))
	require.Error(t, err)
	require.Empty(t, out.String())
}
