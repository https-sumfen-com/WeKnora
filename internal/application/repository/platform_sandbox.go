package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"gorm.io/gorm/clause"
)

// DefaultSandboxConfig never widens GetByID's tenant scope. A default is copied
// into the requesting workspace once per immutable configuration generation.
// Old generations remain addressable for pinned sessions and their cleanup.
func (r *tenantSandboxConfigRepository) DefaultSandboxConfig(ctx context.Context, tenantID uint64) (*types.TenantSandboxConfigEntity, error) {
	if tenantID == 0 {
		return nil, fmt.Errorf("platform sandbox: missing execution workspace")
	}
	head, err := r.GetByID(ctx, 0, types.PlatformSandboxHeadID)
	if err != nil || head == nil || head.Config == nil || !head.Config.PlatformDefaultEnabled {
		return nil, err
	}
	cfg := head.Config
	// Recheck stored invariants: neither manual edits nor an old publisher may
	// turn a platform default into a shared machine, volume or secret source.
	if cfg.SandboxType != "docker" || cfg.Docker == nil || cfg.AllocationMode != types.SandboxAllocationSession ||
		len(cfg.EnvVars) != 0 || cfg.VolumeMount != nil || cfg.SkillImage != nil || cfg.DesktopEnabled ||
		cfg.Docker.NetworkMode != "none" || cfg.Docker.CPULimit <= 0 || cfg.Docker.CPULimit > 2 ||
		cfg.Docker.MemoryLimitMB <= 0 || cfg.Docker.MemoryLimitMB > 2048 || cfg.Docker.PidsLimit <= 0 || cfg.Docker.PidsLimit > 512 {
		return nil, fmt.Errorf("platform sandbox: unsafe default configuration")
	}
	encoded, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	id := uuid.NewSHA1(uuid.MustParse(types.PlatformSandboxHeadID), append([]byte(strconv.FormatUint(tenantID, 10)+":"), encoded...)).String()
	if existing, err := r.GetByID(ctx, tenantID, id); err != nil || existing != nil {
		return existing, err
	}
	var copyCfg types.TenantSandboxConfig
	if err := json.Unmarshal(encoded, &copyCfg); err != nil {
		return nil, err
	}
	copyCfg.PlatformManaged = true
	copyCfg.PlatformDefaultEnabled = false
	row := &types.TenantSandboxConfigEntity{
		ID: id, TenantID: tenantID, Name: "平台默认沙箱-" + id[:8],
		Description: "平台统一提供；每个会话独立运行，配置由平台管理员维护。",
		SandboxType: "docker", Config: &copyCfg,
	}
	if err := r.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(row).Error; err != nil {
		return nil, err
	}
	result, err := r.GetByID(ctx, tenantID, id)
	if err == nil && (result == nil || result.Config == nil || !result.Config.PlatformManaged) {
		return nil, fmt.Errorf("platform sandbox: managed generation unavailable")
	}
	return result, err
}
