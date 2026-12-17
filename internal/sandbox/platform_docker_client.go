package sandbox

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/sandbox/admission"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/moby/moby/client"
)

const platformSandboxLabel = "weknora_platform_sandbox"
const platformSandboxOwnerLabel = "weknora_platform_owner"

// Shared by session creation and the dedicated personal builder, across app
// replicas and pinned platform generations. It never pauses an existing call.
func PlatformSandboxCreateGate(reg admission.Registry) func(context.Context) (context.Context, func(), error) {
	return func(ctx context.Context) (context.Context, func(), error) {
		if reg == nil {
			return nil, nil, fmt.Errorf("platform capacity admission unavailable")
		}
		barrier, err := reg.Close(ctx, admission.Scope{Tag: "platform-sandbox-create", Name: "capacity"}, 2*time.Minute)
		if err != nil {
			return nil, nil, err
		}
		bound, stop := admission.Bind(ctx, barrier)
		return bound, func() { stop(); barrier.Release() }, nil
	}
}

// PlatformSandboxTLSDirEnv identifies a deployment-owned credential directory.
// A workspace cannot use it through another config or a connectivity probe.
const PlatformSandboxTLSDirEnv = "WEKNORA_PLATFORM_SANDBOX_TLS_DIR"

func protectedPlatformTLSPath(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	root := strings.TrimSpace(os.Getenv(PlatformSandboxTLSDirEnv))
	if root == "" {
		root = "/run/weknora-platform-sandbox"
	}
	canonical := func(s string) string {
		if resolved, err := filepath.EvalSymlinks(s); err == nil {
			return resolved
		}
		return filepath.Clean(s)
	}
	root, path = canonical(root), canonical(path)
	if a, err := os.Stat(root); err == nil {
		if b, err := os.Stat(path); err == nil && os.SameFile(a, b) {
			return true
		}
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// platformDockerClient adds a distributed create gate and bounded admission
// without changing the existing session binding, file, cancel or cleanup paths.
// The dedicated daemon's 16 GiB budget reserves at least 4 GiB for overhead.
type platformDockerClient struct {
	RemoteSandboxClient
	registry admission.Registry
}

func (c *platformDockerClient) Create(ctx context.Context, req RemoteCreateRequest) (RemoteSandboxHandle, error) {
	p, ok := types.PrincipalFromContext(ctx)
	if !ok || req.Metadata[remoteMetadataTenantID] == "" {
		return nil, fmt.Errorf("platform sandbox: verified execution owner required")
	}
	ownerScope := string(p.Type) + ":" + p.ID
	if p.Type != types.PrincipalWebUser {
		ownerScope = req.Metadata[remoteMetadataTenantID] + ":" + ownerScope
	}
	owner := fmt.Sprintf("%x", sha256.Sum256([]byte(ownerScope)))
	// One deployment-wide gate also covers old pinned generations after the
	// operator changes an endpoint spelling or rotates its certificate path.
	scope := admission.Scope{Tag: "platform-sandbox-create", Name: "capacity"}
	barrier, err := c.registry.Close(ctx, scope, 2*time.Minute)
	if err != nil {
		return nil, fmt.Errorf("platform sandbox: creation busy, retry shortly: %w", err)
	}
	defer barrier.Release()
	ctx, stop := admission.Bind(ctx, barrier)
	defer stop()
	if docker, ok := c.RemoteSandboxClient.(*DockerRemoteClient); ok {
		// Capacity refusals must still trigger reclamation; otherwise six
		// abandoned sessions could prevent the create that normally sweeps them.
		docker.sweepInBackground(ctx)
	}
	items, err := c.RemoteSandboxClient.List(ctx, RemoteListFilter{Metadata: map[string]string{platformSandboxLabel: "true"}})
	if err != nil {
		return nil, err
	}
	owned := 0
	for _, item := range items {
		if item.Metadata[platformSandboxOwnerLabel] == owner {
			owned++
		}
	}
	if len(items) >= 6 || owned >= 2 {
		return nil, fmt.Errorf("平台沙箱容量已达上限（平台 6 个、每用户 2 个会话），请结束旧会话或稍后重试")
	}
	if docker, ok := c.RemoteSandboxClient.(*DockerRemoteClient); ok {
		if err := docker.platformResourceHeadroom(ctx); err != nil {
			return nil, err
		}
	}
	if err := barrier.Check(); err != nil {
		return nil, err
	}
	req.Metadata = cloneMetadata(req.Metadata)
	req.Metadata[platformSandboxLabel] = "true"
	req.Metadata[platformSandboxOwnerLabel] = owner
	return c.RemoteSandboxClient.Create(ctx, req)
}

func (c *DockerRemoteClient) platformResourceHeadroom(ctx context.Context) error {
	items, err := c.api.ContainerList(ctx, client.ContainerListOptions{All: false})
	if err != nil {
		return fmt.Errorf("无法核对平台沙箱资源余量")
	}
	memory, cpus := c.settings.MemoryBytes, int64(c.settings.CPULimit*1e9)
	for _, item := range items.Items {
		view, err := c.api.ContainerInspect(ctx, item.ID, client.ContainerInspectOptions{})
		if err != nil || view.Container.HostConfig == nil {
			return fmt.Errorf("无法核对平台沙箱资源余量")
		}
		h := view.Container.HostConfig
		if h.Memory <= 0 || h.NanoCPUs <= 0 {
			return fmt.Errorf("平台存在未受限任务，暂不创建新的沙箱")
		}
		memory += h.Memory
		cpus += h.NanoCPUs
		if item.Labels[personalBuildLabel] == "true" && item.Labels["weknora.personal.stage"] != "export" {
			memory += 256 << 20
			cpus += 250_000_000
		}
	}
	if memory > 14<<30 || cpus > 7_000_000_000 {
		return fmt.Errorf("平台沙箱可用资源不足，请稍后重试；不会终止现有任务")
	}
	return nil
}
