package sandbox

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/moby/moby/client"
)

const personalRuntimeLabel = "weknora_personal_runtime"

//go:embed personal_restore.py
var personalRestoreScript string

// PersonalSkillArtifact is controller-owned metadata. Open must authenticate
// the account and checksum the immutable artifact; it is called only if this
// session has not already restored the exact version. No API/model supplies it.
type PersonalSkillArtifact struct {
	Name, VersionID, BaseImage, SHA256 string
	Bytes, ExpandedBytes               int64
	Open                               func(context.Context) (io.ReadCloser, error)
}

type PersonalSkillPreparer interface {
	PreparePersonalSkill(context.Context, string, PersonalSkillArtifact) error
}

type remotePersonalSkillRestorer interface {
	RestorePersonalSkill(context.Context, RemoteSandboxHandle, PersonalSkillArtifact) error
}

func (m *SessionBoundManager) PreparePersonalSkill(ctx context.Context, sessionID string, artifact PersonalSkillArtifact) error {
	if !m.config.PlatformManaged || !m.config.PersonalSkillRuntime || m.activeType != SandboxTypeDocker {
		return errors.New("个人技能运行环境未启用")
	}
	sc, err := m.scope(ctx, sessionID)
	if err != nil {
		return err
	}
	if sc.user {
		return errors.New("个人完整技能要求独立会话沙箱，请新建独立对话")
	}
	restorer, ok := m.client.(remotePersonalSkillRestorer)
	if !ok {
		return errors.New("当前沙箱不支持个人技能制品准备")
	}
	handle, err := m.resolveScope(ctx, sc)
	if err != nil {
		return err
	}
	return restorer.RestorePersonalSkill(ctx, handle, artifact)
}

func (c *platformDockerClient) RestorePersonalSkill(ctx context.Context, handle RemoteSandboxHandle, artifact PersonalSkillArtifact) error {
	r, ok := c.RemoteSandboxClient.(remotePersonalSkillRestorer)
	if !ok {
		return errors.New("平台沙箱不支持个人技能制品")
	}
	return r.RestorePersonalSkill(ctx, handle, artifact)
}

func (c *langfuseRemoteClient) RestorePersonalSkill(ctx context.Context, handle RemoteSandboxHandle, artifact PersonalSkillArtifact) error {
	inner, ok := c.inner.(remotePersonalSkillRestorer)
	if !ok {
		return errors.New("当前沙箱不支持个人技能制品准备")
	}
	// Do not record the artifact stream, private references or package files.
	return inner.RestorePersonalSkill(ctx, handle, artifact)
}

func personalRuntimeHandle(handle RemoteSandboxHandle) bool {
	return handle != nil && handle.Metadata()[personalRuntimeLabel] == "1"
}

func (c *DockerRemoteClient) execUser(handle RemoteSandboxHandle, requested string) string {
	// The label comes from create/inspect, never a tool parameter. Old pinned
	// containers retain their original user; only new personal-capable ones
	// separate trusted restoration (uid 0) from ALL model shell/file/PTY calls.
	if c.settings.PlatformManaged && personalRuntimeHandle(handle) {
		return "1000"
	}
	return dockerExecUser(requested)
}

func (c *DockerRemoteClient) RestorePersonalSkill(ctx context.Context, handle RemoteSandboxHandle, artifact PersonalSkillArtifact) error {
	id, err := dockerHandleID("PreparePersonalSkill", handle)
	version, uuidErr := uuid.Parse(artifact.VersionID)
	if err != nil || uuidErr != nil || version.String() != artifact.VersionID || !IsValidSkillName(artifact.Name) || artifact.Open == nil || len(artifact.SHA256) != 64 || strings.Trim(artifact.SHA256, "0123456789abcdef") != "" || artifact.Bytes <= 0 || artifact.Bytes > 512<<20 || artifact.ExpandedBytes <= 0 || artifact.ExpandedBytes > 512<<20 {
		return errors.New("个人技能制品身份无效")
	}
	if !c.settings.PlatformManaged || !c.settings.PersonalSkills || !personalRuntimeHandle(handle) {
		return errors.New("当前对话使用旧沙箱，请新建对话运行完整技能")
	}
	state, err := c.api.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return errors.New("无法核对会话沙箱")
	}
	actual := state.Container
	if actual.Config == nil || actual.HostConfig == nil || actual.Config.Labels[personalRuntimeLabel] != "1" || actual.Config.Image != artifact.BaseImage || c.settings.Image != artifact.BaseImage || !actual.HostConfig.ReadonlyRootfs || actual.HostConfig.NetworkMode != "none" || actual.HostConfig.Tmpfs[SkillsImageRoot] != "rw,nosuid,nodev,exec,size=768m,uid=0,gid=0,mode=0755" || len(actual.HostConfig.CapAdd) != 0 || len(actual.HostConfig.Mounts) != 0 || len(actual.HostConfig.Binds) != 0 {
		return errors.New("会话基础环境与技能制品不兼容，请新建对话或联系管理员")
	}
	// Resolve may reuse a handle inside one manager. Trusted restoration must
	// count as activity even though it bypasses the user-shell exec wrapper.
	if err := c.KeepAlive(ctx, handle, 0); err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, 130*time.Second)
	defer cancel()
	command := func(mode string) []string {
		return []string{"timeout", "--kill-after=5s", "120s", "python3", "-I", "-c", personalRestoreScript, mode, artifact.Name, artifact.VersionID, artifact.SHA256, decimalPersonalBytes(artifact.Bytes)}
	}
	var checked bytes.Buffer
	if err := streamPersonalCommand(callCtx, c.api, id, "0", command("check"), nil, nil, &checked); err != nil {
		return errors.New("个人技能准备状态不可确认，请新建对话后重试")
	}
	if checked.String() == "ready\n" {
		return nil
	}
	if checked.String() != "missing\n" {
		return errors.New("个人技能准备状态无效")
	}
	file, err := artifact.Open(callCtx)
	if err != nil {
		return errors.New("个人技能制品读取或校验失败")
	}
	defer file.Close()
	if err := streamPersonalCommand(callCtx, c.api, id, "0", command("restore"), nil, file, nil); err != nil {
		return errors.New("个人技能准备失败，命令未启动；请检查资源额度或新建对话")
	}
	return nil
}

func decimalPersonalBytes(n int64) string {
	// Kept separate from shell construction: every field is an argv element.
	return strconv.FormatInt(n, 10)
}
