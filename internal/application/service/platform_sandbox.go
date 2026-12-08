package service

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
)

func (s *TenantSandboxConfigService) PlatformDefault(ctx context.Context) (*types.TenantSandboxConfigEntity, error) {
	return s.repo.GetByID(ctx, 0, types.PlatformSandboxHeadID)
}

// PublishPlatformDefault creates a new generation on next use. Existing
// workspace copies and session pins are deliberately never updated in place.
func (s *TenantSandboxConfigService) PublishPlatformDefault(ctx context.Context, enabled bool, incoming *types.TenantSandboxConfig) (*types.TenantSandboxConfigEntity, error) {
	previous, err := s.PlatformDefault(ctx)
	if err != nil {
		return nil, err
	}
	if incoming == nil && previous != nil {
		incoming = previous.Config
	}
	if incoming == nil {
		return nil, apperrors.NewBadRequestError("platform sandbox configuration is required")
	}
	if incoming.AllocationMode != types.SandboxAllocationSession || incoming.SandboxType != "docker" || incoming.Docker == nil ||
		incoming.Docker.NetworkMode != "none" || incoming.DesktopEnabled || len(incoming.EnvVars) > 0 ||
		incoming.VolumeMount != nil || incoming.SkillImage != nil || incoming.Network != nil ||
		incoming.Docker.CPULimit <= 0 || incoming.Docker.CPULimit > 2 ||
		incoming.Docker.MemoryLimitMB <= 0 || incoming.Docker.MemoryLimitMB > 2048 ||
		incoming.Docker.PidsLimit <= 0 || incoming.Docker.PidsLimit > 512 ||
		!strings.Contains(incoming.Docker.Image, "@sha256:") ||
		!strings.HasPrefix(incoming.Docker.Host, "tcp://") || incoming.Docker.TLSCertPath == "" {
		return nil, apperrors.NewBadRequestError("platform sandbox requires session isolation, mTLS, an immutable image, no network/shared mounts/credentials, and bounded resources")
	}
	cfg, err := SanitizeSandboxConfig(incoming, nil)
	if err != nil {
		return nil, err
	}
	// Publishing runtime capacity is not consent to install marketplace skills.
	cfg.PlatformSkills = nil
	cfg.PlatformDefaultEnabled = enabled
	row := &types.TenantSandboxConfigEntity{ID: types.PlatformSandboxHeadID, TenantID: 0,
		Name: "__platform_default_sandbox__", Description: "平台默认沙箱发布指针", SandboxType: "docker", Config: cfg}
	if previous == nil {
		err = s.repo.Create(ctx, row)
	} else {
		row.CreatedAt = previous.CreatedAt
		row.UpdatedAt = time.Now()
		err = s.repo.Update(ctx, row)
	}
	return row, err
}

// A workspace administrator must not reuse the platform's control-plane
// credentials to bypass its resource and isolation policies.
func (s *TenantSandboxConfigService) rejectPlatformConnectionReuse(ctx context.Context, cfg *types.TenantSandboxConfig) error {
	if cfg == nil || cfg.Docker == nil {
		return nil
	}
	head, err := s.PlatformDefault(ctx)
	if err != nil {
		return err
	}
	if head == nil || head.Config == nil || head.Config.Docker == nil {
		return nil
	}
	p := head.Config.Docker
	if strings.TrimRight(cfg.Docker.Host, "/") == strings.TrimRight(p.Host, "/") ||
		(cfg.Docker.TLSCertPath != "" && filepath.Clean(cfg.Docker.TLSCertPath) == filepath.Clean(p.TLSCertPath)) {
		return apperrors.NewForbiddenError("平台沙箱连接只能通过受管默认配置使用")
	}
	return nil
}
