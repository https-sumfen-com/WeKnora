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
)

const platformSandboxLabel = "weknora_platform_sandbox"
const platformSandboxOwnerLabel = "weknora_platform_owner"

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
	if err := barrier.Check(); err != nil {
		return nil, err
	}
	req.Metadata = cloneMetadata(req.Metadata)
	req.Metadata[platformSandboxLabel] = "true"
	req.Metadata[platformSandboxOwnerLabel] = owner
	return c.RemoteSandboxClient.Create(ctx, req)
}
