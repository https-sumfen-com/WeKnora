package repository

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// RetainSource is controller-only, called while holding the version's OS
// source lock. The INSERT is a primary-key barrier, not a SELECT-not-found
// heuristic: PostgreSQL waits for a concurrent, unacknowledged Queue COMMIT.
// Tombstones are never removed, so a late producer cannot reuse the UUID.
func (r *PersonalSkillBundleRepository) RetainSource(ctx context.Context, owner, versionID string, now time.Time) (bool, error) {
	if owner == "" || len(owner) > 36 || uuid.Validate(versionID) != nil {
		return true, errors.New("invalid source collection identity")
	}
	keep := true
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		tombstone := types.PersonalSkillVersion{ID: versionID, OwnerUserID: owner, SourceKind: "dir",
			ContentHash: strings.Repeat("0", 64), Status: types.PersonalSkillFailed, ErrorCode: "source_gc"}
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoNothing: true}).Create(&tombstone).Error; err != nil {
			return err
		}
		var version types.PersonalSkillVersion
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", versionID).Take(&version).Error; err != nil {
			return err
		}
		if version.OwnerUserID != owner {
			return ErrPersonalSkillNotFound
		}
		var count int64
		// Retain all versions of a live installation, including a failed
		// upgrade that can still be retried. This deliberately favors safety.
		if err := tx.Model(&types.PersonalMarketplaceInstall{}).Where("owner_user_id = ? AND id = ?", owner, version.InstallID).Count(&count).Error; err != nil || count != 0 {
			return err
		}
		// Pins outlive grants; preserve referenced history conservatively even
		// after a session has been soft-deleted. Session artifacts live elsewhere.
		if err := tx.Model(&types.PersonalSkillSessionVersion{}).Where("owner_user_id = ? AND version_id = ?", owner, versionID).Count(&count).Error; err != nil || count != 0 {
			return err
		}
		var tasks []types.PersonalSkillBuildTask
		if err := tx.Where("owner_user_id = ? AND version_id = ?", owner, versionID).Find(&tasks).Error; err != nil {
			return err
		}
		for _, task := range tasks {
			if !types.PersonalSkillTerminal(task.Status) || task.LeaseToken != "" || task.DeadlineAt.After(now) {
				return nil
			}
			if err := tx.Model(&types.PersonalSkillBuildLease{}).Where("task_id = ?", task.ID).Count(&count).Error; err != nil || count != 0 {
				return err
			}
		}
		keep = false
		return nil
	})
	if err != nil {
		return true, err
	}
	return keep, nil
}
