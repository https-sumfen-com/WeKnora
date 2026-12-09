package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type PersonalMarketplaceRepository struct{ db *gorm.DB }

func NewPersonalMarketplaceRepository(db *gorm.DB) *PersonalMarketplaceRepository {
	return &PersonalMarketplaceRepository{db: db}
}

func (r *PersonalMarketplaceRepository) List(ctx context.Context, kind string) ([]types.PersonalMarketplaceInstall, error) {
	owner := types.PersonalMarketplaceUser(ctx)
	if owner == "" {
		return nil, fmt.Errorf("authenticated personal account required")
	}
	q := r.db.WithContext(ctx).Where("owner_user_id = ?", owner)
	if kind != "" {
		q = q.Where("kind = ?", kind)
	}
	var rows []types.PersonalMarketplaceInstall
	err := q.Order("created_at DESC").Find(&rows).Error
	return rows, err
}

func (r *PersonalMarketplaceRepository) Put(ctx context.Context, row *types.PersonalMarketplaceInstall) error {
	owner := types.PersonalMarketplaceUser(ctx)
	if owner == "" || row.OwnerUserID != owner {
		return fmt.Errorf("personal install owner mismatch")
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "owner_user_id"}, {Name: "kind"}, {Name: "marketplace_id"}},
		DoNothing: true,
	}).Create(row).Error
}

func (r *PersonalMarketplaceRepository) Get(ctx context.Context, kind, marketplaceID string) (*types.PersonalMarketplaceInstall, error) {
	owner := types.PersonalMarketplaceUser(ctx)
	if owner == "" {
		return nil, fmt.Errorf("authenticated personal account required")
	}
	var row types.PersonalMarketplaceInstall
	err := r.db.WithContext(ctx).Where("owner_user_id = ? AND kind = ? AND marketplace_id = ?", owner, kind, marketplaceID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &row, err
}

func (r *PersonalMarketplaceRepository) Delete(ctx context.Context, kind, marketplaceID string) error {
	owner := types.PersonalMarketplaceUser(ctx)
	if owner == "" {
		return fmt.Errorf("authenticated personal account required")
	}
	return r.db.WithContext(ctx).Where("owner_user_id = ? AND kind = ? AND marketplace_id = ?", owner, kind, marketplaceID).Delete(&types.PersonalMarketplaceInstall{}).Error
}

func (r *PersonalMarketplaceRepository) GetSkillByID(ctx context.Context, id string) (*types.PersonalMarketplaceInstall, error) {
	owner := types.PersonalMarketplaceUser(ctx)
	if owner == "" {
		return nil, ErrPersonalSkillNotFound
	}
	var row types.PersonalMarketplaceInstall
	err := r.db.WithContext(ctx).Where("owner_user_id = ? AND kind = 'skill' AND id = ?", owner, id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrPersonalSkillNotFound
	}
	return &row, err
}

func (r *tenantSandboxConfigRepository) PersonalSkills(ctx context.Context, tenantID uint64, configID string) ([]*types.TenantSkillEntity, error) {
	return r.personalSkills(ctx, tenantID, configID, "")
}

func (r *tenantSandboxConfigRepository) PersonalSkillsForSession(ctx context.Context, tenantID uint64, configID, sessionID string) ([]*types.TenantSkillEntity, error) {
	return r.personalSkills(ctx, tenantID, configID, sessionID)
}

func (r *tenantSandboxConfigRepository) personalSkills(ctx context.Context, tenantID uint64, configID, sessionID string) ([]*types.TenantSkillEntity, error) {
	if types.PersonalMarketplaceUser(ctx) == "" {
		return nil, nil
	}
	rows, err := NewPersonalMarketplaceRepository(r.db).List(ctx, "skill")
	if err != nil {
		return nil, err
	}
	result := make([]*types.TenantSkillEntity, 0, len(rows))
	for _, row := range rows {
		personalID := ""
		if r.personalBundles {
			personalID = row.ID
		}
		if row.SkillBundle {
			if !r.personalBundles || row.ActiveVersionID == "" {
				continue
			}
			// Discovery must not pin all versions in a session. Resolve without
			// session here; the version-aware source pins only on actual use.
			version, err := NewPersonalSkillBundleRepository(r.db).Peek(ctx, row.ID, sessionID)
			if errors.Is(err, ErrPersonalSkillNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			config, err := r.GetByID(ctx, tenantID, configID)
			if err != nil {
				return nil, err
			}
			if config == nil || config.Config == nil || !config.Config.PlatformManaged || config.Config.Docker == nil || config.Config.Docker.Image != version.BaseImage {
				continue
			}
			row.Name, row.Description, row.Instructions, row.Version = version.Name, version.Description, version.Instructions, version.Version
		}
		result = append(result, &types.TenantSkillEntity{ID: row.ID, TenantID: tenantID, SandboxConfigID: configID,
			PersonalInstallID: personalID,
			Name:              row.Name, Description: row.Description, Instructions: row.Instructions,
			Version: row.Version, Enabled: true, Builtin: true, Status: types.SkillStatusReady})
	}
	return result, nil
}
