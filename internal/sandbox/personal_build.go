package sandbox

// Trusted Docker operations for personal bundle construction. This surface is
// intentionally distinct from the user-facing remote client: fixed tmpfs roots,
// no image commit/pull, no caller-selected mounts, no reusable session handle.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/skillbridge"
	"github.com/Tencent/WeKnora/internal/skillbundle"
	cerrdefs "github.com/containerd/errdefs"
	"github.com/google/uuid"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

const (
	personalBuildLabel = "weknora.personal.build"
	personalTaskLabel  = "weknora.personal.task"
	personalTokenLabel = "weknora.personal.token"
	personalHelperPath = "/run/weknora-personal/proxy"
)

var ErrPersonalBuildCapacity = errors.New("personal build resource headroom unavailable")

type personalBuildAPI interface {
	Info(context.Context, client.InfoOptions) (client.SystemInfoResult, error)
	ContainerCreate(context.Context, client.ContainerCreateOptions) (client.ContainerCreateResult, error)
	ContainerStart(context.Context, string, client.ContainerStartOptions) (client.ContainerStartResult, error)
	ContainerInspect(context.Context, string, client.ContainerInspectOptions) (client.ContainerInspectResult, error)
	ContainerList(context.Context, client.ContainerListOptions) (client.ContainerListResult, error)
	ContainerRemove(context.Context, string, client.ContainerRemoveOptions) (client.ContainerRemoveResult, error)
	ContainerPause(context.Context, string, client.ContainerPauseOptions) (client.ContainerPauseResult, error)
	ExecCreate(context.Context, string, client.ExecCreateOptions) (client.ExecCreateResult, error)
	ExecAttach(context.Context, string, client.ExecAttachOptions) (client.ExecAttachResult, error)
	ExecInspect(context.Context, string, client.ExecInspectOptions) (client.ExecInspectResult, error)
	ImageInspect(context.Context, string, ...client.ImageInspectOption) (client.ImageInspectResult, error)
}

var _ personalBuildAPI = (*client.Client)(nil)

type PersonalBuildEngine struct {
	api        personalBuildAPI
	image      string
	runtime    string
	createGate func(context.Context) (context.Context, func(), error)
}

func (e *PersonalBuildEngine) WithCreateGate(gate func(context.Context) (context.Context, func(), error)) *PersonalBuildEngine {
	e.createGate = gate
	return e
}

type PersonalBuildContainer struct {
	engine   *PersonalBuildEngine
	id       string
	taskID   string
	token    string
	download bool
}

// No network operation or resource creation occurs in this constructor.
func NewPersonalBuildEngine(cfg *Config, image string) (*PersonalBuildEngine, error) {
	if cfg == nil || !cfg.PlatformManaged || cfg.Type != SandboxTypeDocker || !skillbundle.IsPinnedImage(image) || cfg.DockerImage != image || len(cfg.EnvVars) != 0 || cfg.DesktopEnabled {
		return nil, errors.New("personal builds require the matching immutable platform Docker configuration")
	}
	settings, err := dockerSettingsFromConfig(cfg)
	if err != nil {
		return nil, err
	}
	if settings.NetworkMode != "none" {
		return nil, errors.New("personal builds require offline platform Docker")
	}
	api, err := sharedDockerEngineClients.get(settings.Endpoint)
	if err != nil {
		return nil, err
	}
	return &PersonalBuildEngine{api: api, image: image, runtime: settings.Runtime}, nil
}

func personalBuildIdentity(taskID, token string) bool {
	for _, value := range []string{taskID, token} {
		id, err := uuid.Parse(value)
		if err != nil || id.String() != value {
			return false
		}
	}
	return true
}

func personalBuildHostConfig(download bool) *container.HostConfig {
	pids := int64(448) // Leaves 64 PIDs for the trusted frozen-tree exporter.
	init := true
	h := &container.HostConfig{
		ReadonlyRootfs: true, NetworkMode: "none", CapDrop: []string{"ALL"}, SecurityOpt: []string{"no-new-privileges"}, Init: &init,
		Resources:   container.Resources{Memory: 1792 << 20, MemorySwap: 1792 << 20, NanoCPUs: 1_000_000_000, CPUShares: 128, PidsLimit: &pids},
		OomScoreAdj: 750,
		Tmpfs: map[string]string{
			"/workspace":                 "rw,nosuid,nodev,noexec,size=512m,mode=1777",
			"/tmp":                       "rw,nosuid,nodev,noexec,size=384m,mode=1777",
			"/opt/weknora/tenant/skills": "rw,nosuid,nodev,exec,size=768m,mode=1777",
		},
		LogConfig: container.LogConfig{Type: "none"},
	}
	if download {
		h.Tmpfs["/run/weknora-personal"] = "rw,nosuid,nodev,exec,size=16m,uid=0,gid=0,mode=0755"
	}
	return h
}

// Existing containers are never stopped to make room. Reserve 2 GiB/one CPU
// below the existing 16 GiB/eight CPU Rootless envelope; give this low-priority
// build a high OOM score so resource contention sacrifices it, not user work.
func (e *PersonalBuildEngine) checkCapacity(ctx context.Context) error {
	info, err := e.api.Info(ctx, client.InfoOptions{})
	if err != nil || !slices.Contains(info.Info.SecurityOptions, "name=rootless") || info.Info.CgroupVersion != "2" || !info.Info.MemoryLimit {
		return errors.New("personal builds require a Rootless daemon with enforced cgroup v2 limits")
	}
	listed, err := e.api.ContainerList(ctx, client.ContainerListOptions{All: false})
	if err != nil {
		return errors.New("cannot inspect personal build resource headroom")
	}
	// Include the simultaneous frozen-tree exporter (256 MiB / .25 CPU),
	// not only the task's 1792 MiB / one CPU container.
	memory, cpus := int64(2<<30), int64(1_250_000_000)
	for _, item := range listed.Items {
		view, err := e.api.ContainerInspect(ctx, item.ID, client.ContainerInspectOptions{})
		if err != nil {
			return ErrPersonalBuildCapacity
		}
		h := view.Container.HostConfig
		if h == nil || h.Memory <= 0 || h.NanoCPUs <= 0 {
			return ErrPersonalBuildCapacity
		}
		if h.Memory > (14<<30)-memory || h.NanoCPUs > 7_000_000_000-cpus {
			return ErrPersonalBuildCapacity
		}
		memory += h.Memory
		cpus += h.NanoCPUs
	}
	return nil
}

func (e *PersonalBuildEngine) Create(ctx context.Context, taskID, token string, download bool) (*PersonalBuildContainer, error) {
	if !personalBuildIdentity(taskID, token) {
		return nil, errors.New("invalid personal build identity")
	}
	createCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ctx = createCtx
	if e.createGate != nil {
		gated, release, err := e.createGate(ctx)
		if err != nil {
			return nil, err
		}
		defer release()
		ctx = gated
	}
	if err := e.checkCapacity(ctx); err != nil {
		return nil, err
	}
	// Missing images are an operational error, never an implicit public pull.
	image, err := e.api.ImageInspect(ctx, e.image)
	if err != nil {
		return nil, errors.New("fixed personal build base image unavailable")
	}
	if image.Os != "linux" || image.Architecture != "amd64" {
		return nil, errors.New("personal skill builds currently require the fixed linux/amd64 base image")
	}
	stage := "offline"
	if download {
		stage = "download"
	}
	hostConfig := personalBuildHostConfig(download)
	hostConfig.Runtime = e.runtime
	created, err := e.api.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: "weknora-personal-" + stage + "-" + token, Image: e.image,
		Config:     &container.Config{User: "1000", Entrypoint: []string{"sleep", "infinity"}, Cmd: []string{}, WorkingDir: "/workspace", Env: []string{"HOME=/tmp", "PATH=/usr/local/bin:/usr/bin:/bin"}, Labels: map[string]string{personalBuildLabel: "true", personalTaskLabel: taskID, personalTokenLabel: token, "weknora.personal.stage": stage}},
		HostConfig: hostConfig,
	})
	if err != nil {
		return nil, errors.New("cannot create isolated personal build container")
	}
	if len(created.Warnings) != 0 {
		return nil, errors.New("personal build resource or platform warnings require review; task cleanup required")
	}
	c := &PersonalBuildContainer{engine: e, id: created.ID, taskID: taskID, token: token, download: download}
	if _, err = e.api.ContainerStart(ctx, c.id, client.ContainerStartOptions{}); err != nil {
		return nil, errors.New("cannot start isolated personal build container; task cleanup required")
	}
	return c, nil
}

// Stream executes only trusted builder commands. Input/output may be large
// but must already have caller-owned byte limits. stderr is never returned or
// logged because install scripts may print package content or business text.
func (c *PersonalBuildContainer) Stream(ctx context.Context, user string, argv, env []string, input io.Reader, output io.Writer) error {
	if c == nil || c.engine == nil || c.id == "" || len(argv) == 0 {
		return errors.New("invalid personal build command")
	}
	return streamPersonalCommand(ctx, c.engine.api, c.id, user, argv, env, input, output)
}

type personalExecAPI interface {
	ExecCreate(context.Context, string, client.ExecCreateOptions) (client.ExecCreateResult, error)
	ExecAttach(context.Context, string, client.ExecAttachOptions) (client.ExecAttachResult, error)
	ExecInspect(context.Context, string, client.ExecInspectOptions) (client.ExecInspectResult, error)
}

func streamPersonalCommand(ctx context.Context, api personalExecAPI, containerID, user string, argv, env []string, input io.Reader, output io.Writer) error {
	command, err := personalBuildCommand(argv, env)
	if err != nil {
		return err
	}
	created, err := api.ExecCreate(ctx, containerID, client.ExecCreateOptions{User: user, WorkingDir: "/workspace", Cmd: command, AttachStdin: input != nil, AttachStdout: true, AttachStderr: true})
	if err != nil {
		return errors.New("cannot create personal build command")
	}
	attached, err := api.ExecAttach(ctx, created.ID, client.ExecAttachOptions{})
	if err != nil {
		return errors.New("cannot attach personal build command")
	}
	var once sync.Once
	closeStream := func() { once.Do(attached.Close) }
	defer closeStream()
	stop := context.AfterFunc(ctx, closeStream)
	defer stop()
	if input == nil {
		input = &emptyPersonalReader{}
	}
	if output == nil {
		output = io.Discard
	}
	writeDone := make(chan error, 1)
	go func() {
		_, err := io.Copy(attached.Conn, input)
		if closer, ok := attached.Conn.(interface{ CloseWrite() error }); ok {
			_ = closer.CloseWrite()
		}
		writeDone <- err
	}()
	budget := int64(8 << 20)
	_, readErr := stdcopy.StdCopy(&personalBuildOutput{output, &budget}, &personalBuildOutput{io.Discard, &budget}, attached.Reader)
	closeStream()
	if closer, ok := input.(io.Closer); ok {
		_ = closer.Close()
	}
	select {
	case writeErr := <-writeDone:
		if readErr != nil || writeErr != nil {
			return errors.New("personal build stream interrupted")
		}
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(5 * time.Second):
		return errors.New("personal build input did not stop")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return waitPersonalExecExit(ctx, api, created.ID)
}

func (e *PersonalBuildEngine) waitExecExit(ctx context.Context, id string) error {
	return waitPersonalExecExit(ctx, e.api, id)
}

func waitPersonalExecExit(ctx context.Context, api personalExecAPI, id string) error {
	exitCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for {
		status, err := api.ExecInspect(exitCtx, id, client.ExecInspectOptions{})
		if err != nil {
			return errors.New("cannot confirm personal build command exit")
		}
		if !status.Running {
			if status.ExitCode != 0 {
				return errors.New("isolated personal build command failed")
			}
			return nil
		}
		select {
		case <-time.After(25 * time.Millisecond):
		case <-exitCtx.Done():
			return errors.New("personal build command exit not confirmed")
		}
	}
}

// Do not inherit image/process credentials or loader hooks. The explicit
// allowlist also makes accidentally passing os.Environ() a hard failure.
func personalBuildCommand(argv, env []string) ([]string, error) {
	command := []string{"/usr/bin/env", "-i", "HOME=/tmp", "PATH=/usr/local/bin:/usr/bin:/bin", "PIP_CONFIG_FILE=/dev/null", "PIP_DISABLE_PIP_VERSION_CHECK=1", "NPM_CONFIG_USERCONFIG=/dev/null", "NPM_CONFIG_GLOBALCONFIG=/etc/weknora-empty-global-npmrc"}
	for _, pair := range env {
		key, _, ok := strings.Cut(pair, "=")
		if !ok || len(pair) > 16<<10 || strings.ContainsRune(pair, 0) {
			return nil, errors.New("invalid personal build environment")
		}
		switch key {
		case "PATH", "HOME", "PYTHONNOUSERSITE", "PYTHONDONTWRITEBYTECODE", "PIP_CONFIG_FILE", "PIP_DISABLE_PIP_VERSION_CHECK", "NPM_CONFIG_USERCONFIG", "NPM_CONFIG_GLOBALCONFIG", "WEKNORA_SKILL_DIR", "WEKNORA_ARTIFACT_OUTPUT_DIR", "LANG", "LC_ALL":
		default:
			return nil, errors.New("credential or unsupported environment variable forbidden in personal build")
		}
		command = append(command, pair)
	}
	return append(command, argv...), nil
}

type emptyPersonalReader struct{}

func (*emptyPersonalReader) Read([]byte) (int, error) { return 0, io.EOF }

type personalBuildOutput struct {
	destination io.Writer
	left        *int64
}

func (w *personalBuildOutput) Write(p []byte) (int, error) {
	if int64(len(p)) > *w.left {
		return 0, errors.New("personal build output limit exceeded")
	}
	n, err := w.destination.Write(p)
	*w.left -= int64(n)
	return n, err
}

// FreezeAndArchive never exports a writable live process tree. Docker's archive
// API omits tmpfs on the deployed daemon, so AFTER pausing all untrusted code,
// create a trusted exporter in its PID namespace. /proc/1/root sees the paused
// task's actual mounts. Both PID 1 and the exporter use uid 1000, requiring no
// ptrace/DAC capability, host mount or Docker socket. No runtime session shares
// this namespace. The source is never unpaused before task deletion.
func (c *PersonalBuildContainer) FreezeAndArchive(ctx context.Context, source string) (io.ReadCloser, error) {
	if c == nil || c.engine == nil || c.id == "" || !personalBuildIdentity(c.taskID, c.token) {
		return nil, errors.New("invalid frozen personal task identity")
	}
	clean, validSkill := ValidatedSkillDirUnder(SkillsImageRoot, source)
	if source != "/workspace" && (!validSkill || clean != source) {
		return nil, errors.New("invalid personal archive root")
	}
	if _, err := c.engine.api.ContainerPause(ctx, c.id, client.ContainerPauseOptions{}); err != nil {
		return nil, errors.New("cannot freeze personal build before export")
	}
	return c.archiveFrozen(ctx, source)
}

func (c *PersonalBuildContainer) archiveFrozen(ctx context.Context, source string) (io.ReadCloser, error) {
	pids := int64(64)
	init := false // Target PID namespace already has its own frozen PID 1.
	created, err := c.engine.api.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: "weknora-personal-export-" + uuid.NewString(), Image: c.engine.image,
		Config:     &container.Config{User: "1000", Entrypoint: []string{"sleep", "infinity"}, Cmd: []string{}, WorkingDir: "/", Env: []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=/tmp"}, Labels: map[string]string{personalBuildLabel: "true", personalTaskLabel: c.taskID, personalTokenLabel: c.token, "weknora.personal.stage": "export"}},
		HostConfig: &container.HostConfig{ReadonlyRootfs: true, NetworkMode: "none", PidMode: container.PidMode("container:" + c.id), CapDrop: []string{"ALL"}, SecurityOpt: []string{"no-new-privileges"}, Init: &init, Runtime: c.engine.runtime, OomScoreAdj: 750, LogConfig: container.LogConfig{Type: "none"}, Resources: container.Resources{Memory: 256 << 20, MemorySwap: 256 << 20, NanoCPUs: 250_000_000, CPUShares: 64, PidsLimit: &pids}},
	})
	if err != nil {
		return nil, errors.New("cannot create trusted frozen-tree exporter")
	}
	if len(created.Warnings) != 0 {
		return nil, errors.New("trusted exporter resource warnings require task cleanup")
	}
	if _, err := c.engine.api.ContainerStart(ctx, created.ID, client.ContainerStartOptions{}); err != nil {
		return nil, errors.New("cannot start trusted frozen-tree exporter")
	}
	archiveCtx, cancel := context.WithCancel(ctx)
	cmd := []string{"/usr/bin/env", "-i", "PATH=/usr/local/bin:/usr/bin:/bin", "tar", "-C", "/proc/1/root" + path.Dir(source), "-cf", "-", "--", path.Base(source)}
	exec, err := c.engine.api.ExecCreate(archiveCtx, created.ID, client.ExecCreateOptions{User: "1000", WorkingDir: "/", Cmd: cmd, AttachStdout: true, AttachStderr: true})
	if err != nil {
		cancel()
		return nil, errors.New("cannot create trusted archive command")
	}
	attached, err := c.engine.api.ExecAttach(archiveCtx, exec.ID, client.ExecAttachOptions{})
	if err != nil {
		cancel()
		return nil, errors.New("cannot attach trusted archive command")
	}
	r, w := io.Pipe()
	var streamOnce sync.Once
	closeStream := func() { streamOnce.Do(func() { attached.Close(); w.CloseWithError(context.Canceled) }) }
	stopHook := context.AfterFunc(archiveCtx, closeStream)
	go func() {
		budget := int64(64 << 10)
		_, copyErr := stdcopy.StdCopy(w, &personalBuildOutput{io.Discard, &budget}, attached.Reader)
		if copyErr == nil {
			copyErr = c.engine.waitExecExit(archiveCtx, exec.ID)
		}
		w.CloseWithError(copyErr)
		attached.Close()
	}()
	return &personalArchiveReader{PipeReader: r, close: func() error {
		stopHook()
		cancel()
		closeStream()
		r.Close()
		cleanup, done := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer done()
		if _, err := c.engine.api.ContainerRemove(cleanup, created.ID, client.ContainerRemoveOptions{Force: true}); err != nil && !cerrdefs.IsNotFound(err) {
			return errors.New("trusted exporter cleanup failed")
		}
		return nil
	}}, nil
}

type personalArchiveReader struct {
	*io.PipeReader
	close func() error
	once  sync.Once
	err   error
}

func (r *personalArchiveReader) Close() error { r.once.Do(func() { r.err = r.close() }); return r.err }

func (e *PersonalBuildEngine) Cleanup(ctx context.Context, taskID, token string) error {
	if !personalBuildIdentity(taskID, token) {
		return errors.New("invalid personal cleanup identity")
	}
	filters := client.Filters{}.Add("label", personalBuildLabel+"=true").Add("label", personalTaskLabel+"="+taskID).Add("label", personalTokenLabel+"="+token)
	listed, err := e.api.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: filters})
	if err != nil {
		return errors.New("cannot list exact personal build resources")
	}
	for _, item := range listed.Items {
		if item.Labels[personalBuildLabel] != "true" || item.Labels[personalTaskLabel] != taskID || item.Labels[personalTokenLabel] != token {
			return errors.New("personal cleanup label mismatch")
		}
		if _, err := e.api.ContainerRemove(ctx, item.ID, client.ContainerRemoveOptions{Force: true}); err != nil && !cerrdefs.IsNotFound(err) {
			return errors.New("personal build container removal failed")
		}
	}
	remaining, err := e.api.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: filters})
	if err != nil || len(remaining.Items) != 0 {
		return errors.New("personal build cleanup not confirmed")
	}
	return nil
}

// Remove is a task-scoped phase handoff, not a session deletion.
func (c *PersonalBuildContainer) Remove(ctx context.Context) error {
	if c == nil || c.id == "" {
		return errors.New("invalid personal phase resource")
	}
	_, err := c.engine.api.ContainerRemove(ctx, c.id, client.ContainerRemoveOptions{Force: true})
	if err != nil && !cerrdefs.IsNotFound(err) {
		return errors.New("personal phase cleanup failed")
	}
	return nil
}

// StartDownloadBridge is unavailable on the offline build container. No helper
// binary, socket, private credential or network listener enters runtime images.
func (c *PersonalBuildContainer) StartDownloadBridge(ctx context.Context, helper io.Reader, fetcher skillbridge.Fetcher) (func(), error) {
	if !c.download || helper == nil || fetcher == nil {
		return nil, errors.New("download bridge forbidden for offline phase")
	}
	if err := c.Stream(ctx, "0", []string{"/bin/sh", "-c", "umask 077; dd of=" + personalHelperPath + " status=none && chmod 555 " + personalHelperPath}, nil, io.LimitReader(helper, (16<<20)+1), nil); err != nil {
		return nil, err
	}
	bridgeCtx, cancel := context.WithCancel(ctx)
	created, err := c.engine.api.ExecCreate(bridgeCtx, c.id, client.ExecCreateOptions{User: "65534", Cmd: []string{personalHelperPath}, AttachStdin: true, AttachStdout: true, AttachStderr: true})
	if err != nil {
		cancel()
		return nil, errors.New("cannot start personal download bridge")
	}
	attached, err := c.engine.api.ExecAttach(bridgeCtx, created.ID, client.ExecAttachOptions{})
	if err != nil {
		cancel()
		return nil, errors.New("cannot attach personal download bridge")
	}
	r, w := io.Pipe()
	var once sync.Once
	stop := func() { once.Do(func() { cancel(); attached.Close(); r.Close(); w.Close() }) }
	doneHook := context.AfterFunc(bridgeCtx, stop)
	go func() { _, err := stdcopy.StdCopy(w, io.Discard, attached.Reader); w.CloseWithError(err) }()
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- skillbridge.Controller(bridgeCtx, r, attached.Conn, fetcher, ready); stop() }()
	select {
	case <-ready:
		return func() { doneHook(); stop() }, nil
	case <-done:
		doneHook()
		stop()
		return nil, errors.New("personal download bridge did not become ready")
	case <-ctx.Done():
		doneHook()
		stop()
		return nil, ctx.Err()
	case <-time.After(10 * time.Second):
		doneHook()
		stop()
		return nil, fmt.Errorf("personal download bridge readiness timed out")
	}
}
