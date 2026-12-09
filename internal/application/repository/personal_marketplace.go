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

func (r *tenantSandboxConfigRepository) PersonalSkills(ctx context.Context, tenantID uint64, configID string) ([]*types.TenantSkillEntity, error) {
	if types.PersonalMarketplaceUser(ctx) == "" {
		return nil, nil
	}
	rows, err := NewPersonalMarketplaceRepository(r.db).List(ctx, "skill")
	if err != nil {
		return nil, err
	}
	result := make([]*types.TenantSkillEntity, 0, len(rows))
	for _, row := range rows {
		result = append(result, &types.TenantSkillEntity{ID: row.ID, TenantID: tenantID, SandboxConfigID: configID,
			Name: row.Name, Description: row.Description, Instructions: row.Instructions,
			Version: row.Version, Enabled: true, Builtin: true, Status: types.SkillStatusReady})
	}
	return result, nil
}
