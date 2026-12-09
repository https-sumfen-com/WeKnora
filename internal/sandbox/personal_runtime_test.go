package sandbox

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/require"
)

func TestPersonalRuntimeEnvelopeAndLegacyExecUser(t *testing.T) {
	c := &DockerRemoteClient{settings: dockerRuntimeSettings{PlatformManaged: true, PersonalSkills: true}}
	h := c.hostConfig(RemoteNetworkPolicy{})
	require.Equal(t, "rw,nosuid,nodev,exec,size=768m,uid=0,gid=0,mode=0755", h.Tmpfs[SkillsImageRoot])
	require.True(t, h.ReadonlyRootfs)
	require.EqualValues(t, "none", h.NetworkMode)
	require.Empty(t, h.CapAdd)
	old := &dockerSandboxHandle{id: "old"}
	new := &dockerSandboxHandle{id: "new", metadata: map[string]string{personalRuntimeLabel: "1"}}
	require.Equal(t, DefaultSandboxExecUser, c.execUser(old, ""), "existing pinned sessions are not changed")
	for _, user := range []string{"", "root", "0", "0:0", "1001"} {
		require.Equal(t, "1000", c.execUser(new, user))
	}
	called := false
	err := c.RestorePersonalSkill(context.Background(), old, PersonalSkillArtifact{Name: "demo", VersionID: uuid.NewString(), BaseImage: "image", SHA256: strings.Repeat("a", 64), Bytes: 1, ExpandedBytes: 1, Open: func(context.Context) (io.ReadCloser, error) { called = true; return nil, nil }})
	require.ErrorContains(t, err, "旧沙箱")
	require.False(t, called)
}

func TestPersonalReconnectRefreshesActivityBeforeIdleSweepAndLegacyIsUnchanged(t *testing.T) {
	for _, personal := range []bool{false, true} {
		engine := newFakeDockerEngine()
		now := time.Now().UTC()
		labels := map[string]string{dockerManagedLabel: "true"}
		if personal {
			labels[personalRuntimeLabel] = "1"
		}
		engine.inspect["container-1"] = container.InspectResponse{ID: "container-1", State: &container.State{Status: "running"}, Config: &container.Config{Labels: labels}}
		engine.list = []container.Summary{{ID: "container-1", State: "running", Created: now.Add(-time.Hour).Unix(), Labels: labels}}
		engine.statResult[dockerActivityMarker] = container.PathStat{Mtime: now.Add(-time.Hour)}
		engine.execCreateHook = func(options client.ExecCreateOptions) {
			require.Contains(t, strings.Join(options.Cmd, " "), dockerActivityMarker)
			engine.statResult[dockerActivityMarker] = container.PathStat{Mtime: now}
		}
		c := newTestDockerClient(t, engine)
		c.settings.PlatformManaged, c.settings.PersonalSkills = true, true
		_, err := c.Connect(context.Background(), RemoteConnectRequest{SandboxID: "container-1"})
		require.NoError(t, err)
		if !personal {
			require.Empty(t, engine.execOptions, "old containers must not get new preparation operations")
			continue
		}
		require.Len(t, engine.execOptions, 1)
		require.Equal(t, "1000", engine.execOptions[0].User)
		sweeper := newDockerIdleSweeper(c, time.Minute)
		sweeper.now = func() time.Time { return now }
		reclaimed, err := sweeper.sweep(context.Background())
		require.NoError(t, err)
		require.Zero(t, reclaimed, "reconnecting a personal session must not reap itself")
		require.Empty(t, engine.removed)
	}
}

type personalRestoreCapability struct {
	RemoteSandboxClient
	calls int
}

func (c *personalRestoreCapability) RestorePersonalSkill(context.Context, RemoteSandboxHandle, PersonalSkillArtifact) error {
	c.calls++
	return nil
}

func TestPersonalRuntimeCapabilitySurvivesProviderDecorators(t *testing.T) {
	inner := &personalRestoreCapability{RemoteSandboxClient: newFakeRemoteClient(SandboxTypeDocker)}
	platform := &platformDockerClient{RemoteSandboxClient: inner}
	wrapped := wrapLangfuseRemoteClient(platform)
	prepared, ok := wrapped.(remotePersonalSkillRestorer)
	require.True(t, ok)
	require.NoError(t, prepared.RestorePersonalSkill(context.Background(), &dockerSandboxHandle{id: "fixture"}, PersonalSkillArtifact{}))
	require.Equal(t, 1, inner.calls)
	unsupported := wrapLangfuseRemoteClient(newFakeRemoteClient(SandboxTypeCube)).(remotePersonalSkillRestorer)
	require.Error(t, unsupported.RestorePersonalSkill(context.Background(), nil, PersonalSkillArtifact{}))
}

func TestPersonalRuntimeTrustedRestoreVerifiesBeforeActivation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Linux uid/mode and fcntl behavior is validated in the Linux suite")
	}
	python, err := exec.LookPath("python3")
	require.NoError(t, err, "the Linux verification environment must provide Python")
	newArchive := func(entries []*tar.Header, bodies []string) []byte {
		var out bytes.Buffer
		w := tar.NewWriter(&out)
		for i, h := range entries {
			require.NoError(t, w.WriteHeader(h))
			if h.Typeflag == tar.TypeReg {
				_, err := io.WriteString(w, bodies[i])
				require.NoError(t, err)
			}
		}
		require.NoError(t, w.Close())
		return out.Bytes()
	}
	for _, scenario := range []string{"valid", "corrupt", "traversal", "external-link", "duplicate", "untrusted-control"} {
		t.Run(scenario, func(t *testing.T) {
			base := t.TempDir()
			root, control := filepath.Join(base, "skills"), filepath.Join(base, "control")
			require.NoError(t, os.Mkdir(root, 0o755))
			require.NoError(t, os.Mkdir(control, 0o700))
			rootJSON, _ := json.Marshal(root)
			controlJSON, _ := json.Marshal(control)
			script := strings.Replace(personalRestoreScript, `ROOT = "/opt/weknora/tenant/skills"`, "ROOT = "+string(rootJSON), 1)
			script = strings.Replace(script, `CONTROL = "/run/weknora-personal"`, "CONTROL = "+string(controlJSON), 1)
			// Match the owning test uid instead of requiring host root. Production
			// always uses uid 0; this tests the same owner/mode checks as a normal
			// developer without weakening the embedded production script.
			script = strings.ReplaceAll(script, "info.st_uid != 0", "info.st_uid != os.geteuid()")
			entries := []*tar.Header{{Name: "SKILL.md", Typeflag: tar.TypeReg, Mode: 0o644, Size: 4}, {Name: "references/input.csv", Typeflag: tar.TypeReg, Mode: 0o644, Size: 3}, {Name: "input.csv", Typeflag: tar.TypeSymlink, Linkname: "references/input.csv", Mode: 0o777}}
			bodies := []string{"test", "125", ""}
			switch scenario {
			case "traversal":
				entries[1].Name = "../outside.csv"
			case "external-link":
				entries[2].Linkname = "/etc/passwd"
			case "duplicate":
				entries[2] = &tar.Header{Name: "skill.MD", Typeflag: tar.TypeReg, Mode: 0o644, Size: 4}
				bodies[2] = "evil"
			case "untrusted-control":
				require.NoError(t, os.Chmod(control, 0o777))
			}
			archive := newArchive(entries, bodies)
			digest := sha256.Sum256(archive)
			hash := hex.EncodeToString(digest[:])
			if scenario == "corrupt" {
				hash = strings.Repeat("a", 64)
			}
			version := uuid.NewString()
			run := func(mode string) ([]byte, error) {
				cmd := exec.Command(python, "-I", "-c", script, mode, "demo", version, hash, strconv.Itoa(len(archive)))
				cmd.Stdin = bytes.NewReader(archive)
				return cmd.CombinedOutput()
			}
			out, err := run("restore")
			if scenario != "valid" {
				require.Error(t, err, string(out))
				_, err = os.Stat(filepath.Join(root, "demo"))
				require.ErrorIs(t, err, os.ErrNotExist)
				return
			}
			require.NoError(t, err, string(out))
			body, err := os.ReadFile(filepath.Join(root, "demo", "input.csv"))
			require.NoError(t, err)
			require.Equal(t, "125", string(body))
			out, err = run("check")
			require.NoError(t, err, string(out))
			require.Equal(t, "ready\n", string(out))
			version = uuid.NewString()
			out, err = run("check")
			require.Error(t, err, string(out), "another version cannot replace this session's pin")
		})
	}
}
