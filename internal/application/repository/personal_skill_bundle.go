package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/skillbundle"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrPersonalSkillNotFound = errors.New("personal skill not found")
	ErrPersonalSkillBusy     = errors.New("personal skill installation already in progress")
	ErrPersonalSkillStale    = errors.New("personal skill task no longer owns this version")
)

type PersonalSkillBundleRepository struct{ db *gorm.DB }

func NewPersonalSkillBundleRepository(db *gorm.DB) *PersonalSkillBundleRepository {
	return &PersonalSkillBundleRepository{db: db}
}

// Queue commits the immutable source, pending grant and durable outbox in one
// transaction. It never changes an existing executable instruction/version.
func (r *PersonalSkillBundleRepository) Queue(ctx context.Context, marketplaceID string, source *types.PersonalSkillVersion, timeout time.Duration) (*types.PersonalMarketplaceInstall, *types.PersonalSkillBuildTask, error) {
	owner := types.PersonalMarketplaceUser(ctx)
	if owner == "" || source == nil || source.OwnerUserID != owner || source.ID == "" || source.ContentHash == "" || source.SourceObjectJSON == "" || source.ManifestJSON == "" || !skillbundle.SafePath(source.Name) || strings.Contains(source.Name, "/") || marketplaceID == "" || timeout <= 0 {
		return nil, nil, fmt.Errorf("invalid personal skill queue request")
	}
	if source.SourceKind != "dir" && source.SourceKind != "zip" {
		return nil, nil, fmt.Errorf("invalid published source kind")
	}
	var install types.PersonalMarketplaceInstall
	var task types.PersonalSkillBuildTask
	version := *source
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("owner_user_id = ? AND kind = ? AND marketplace_id = ?", owner, "skill", marketplaceID).First(&install).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			tenantID, ok := types.TenantIDFromContext(ctx)
			if !ok || tenantID == 0 {
				return fmt.Errorf("valid workspace required")
			}
			install = types.PersonalMarketplaceInstall{ID: uuid.NewString(), OwnerUserID: owner, Kind: "skill", MarketplaceID: marketplaceID, TenantID: tenantID,
				Name: source.Name, Description: source.Description, SkillBundle: true}
			if err := tx.Create(&install).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if install.Name != version.Name {
			return fmt.Errorf("skill upgrades cannot change the canonical name; remove the old installation first")
		}
		if install.PendingVersionID != "" {
			if err := tx.Where("owner_user_id = ? AND version_id = ?", owner, install.PendingVersionID).First(&task).Error; err != nil {
				return err
			}
			var pending types.PersonalSkillVersion
			if err := tx.Where("owner_user_id = ? AND id = ?", owner, install.PendingVersionID).First(&pending).Error; err != nil {
				return err
			}
			if pending.ContentHash == version.ContentHash && pending.BaseImage == version.BaseImage && !types.PersonalSkillTerminal(task.Status) && !task.CancelRequested {
				return nil
			}
			return ErrPersonalSkillBusy
		}
		if install.ActiveVersionID != "" {
			var active types.PersonalSkillVersion
			if err := tx.Where("owner_user_id = ? AND id = ? AND install_id = ?", owner, install.ActiveVersionID, install.ID).First(&active).Error; err != nil {
				return err
			}
			if active.Status == types.PersonalSkillReady && active.ContentHash == version.ContentHash && active.BaseImage == version.BaseImage {
				return tx.Where("owner_user_id = ? AND version_id = ? AND status = ?", owner, active.ID, types.PersonalSkillReady).First(&task).Error
			}
		}
		// Two catalog slugs must not silently compete for one runtime directory.
		var conflicts int64
		if err := tx.Model(&types.PersonalMarketplaceInstall{}).Where("owner_user_id = ? AND kind = 'skill' AND name = ? AND id <> ?", owner, version.Name, install.ID).Count(&conflicts).Error; err != nil {
			return err
		}
		if conflicts != 0 {
			return fmt.Errorf("a different personal skill already uses this canonical name")
		}
		version.InstallID, version.Status = install.ID, types.PersonalSkillQueued
		version.PreparedObjectJSON, version.PreparedBytes = "", 0
		version.ErrorCode, version.ErrorMessage = "", ""
		if err := tx.Create(&version).Error; err != nil {
			return err
		}
		task = types.PersonalSkillBuildTask{ID: uuid.NewString(), OwnerUserID: owner, InstallID: install.ID, VersionID: version.ID,
			Status: types.PersonalSkillQueued, Generation: 1, DeadlineAt: time.Now().Add(timeout)}
		if err := tx.Create(&task).Error; err != nil {
			return err
		}
		result := tx.Model(&types.PersonalMarketplaceInstall{}).Where("owner_user_id = ? AND id = ? AND pending_version_id = ''", owner, install.ID).Update("pending_version_id", version.ID)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrPersonalSkillStale
		}
		install.PendingVersionID = version.ID
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return &install, &task, nil
}

func (r *PersonalSkillBundleRepository) LatestTask(ctx context.Context, installID string) (*types.PersonalSkillBuildTask, error) {
	owner := types.PersonalMarketplaceUser(ctx)
	if owner == "" {
		return nil, ErrPersonalSkillNotFound
	}
	var task types.PersonalSkillBuildTask
	err := r.db.WithContext(ctx).Where("owner_user_id = ? AND install_id = ?", owner, installID).Order("created_at DESC,id DESC").First(&task).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrPersonalSkillNotFound
	}
	return &task, err
}

// Uninstall revokes the grant and fences all unfinished publications in the
// same transaction. It deliberately retains versions, pins and the global
// resource lease; a worker/reaper must confirm cleanup before releasing it.
func (r *PersonalSkillBundleRepository) Uninstall(ctx context.Context, installID string) error {
	owner := types.PersonalMarketplaceUser(ctx)
	if owner == "" {
		return ErrPersonalSkillNotFound
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var grant types.PersonalMarketplaceInstall
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("owner_user_id = ? AND id = ? AND kind = 'skill' AND (skill_bundle = ? OR pending_version_id <> '')", owner, installID, true).First(&grant).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrPersonalSkillNotFound
			}
			return err
		}
		if err := tx.Model(&types.PersonalSkillBuildTask{}).Where("owner_user_id = ? AND install_id = ? AND status NOT IN ?", owner, installID, []string{types.PersonalSkillReady, types.PersonalSkillFailed, types.PersonalSkillCancelled}).Updates(map[string]any{"cancel_requested": true, "status": types.PersonalSkillCancelled, "generation": gorm.Expr("generation + 1")}).Error; err != nil {
			return err
		}
		if err := tx.Model(&types.PersonalSkillVersion{}).Where("owner_user_id = ? AND install_id = ? AND status NOT IN ?", owner, installID, []string{types.PersonalSkillReady, types.PersonalSkillFailed, types.PersonalSkillCancelled}).Update("status", types.PersonalSkillCancelled).Error; err != nil {
			return err
		}
		return tx.Where("id = ? AND owner_user_id = ?", installID, owner).Delete(&types.PersonalMarketplaceInstall{}).Error
	})
}

func (r *PersonalSkillBundleRepository) Version(ctx context.Context, id string) (*types.PersonalSkillVersion, error) {
	owner := types.PersonalMarketplaceUser(ctx)
	if owner == "" {
		return nil, ErrPersonalSkillNotFound
	}
	var row types.PersonalSkillVersion
	err := r.db.WithContext(ctx).Where("owner_user_id = ? AND id = ?", owner, id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrPersonalSkillNotFound
	}
	return &row, err
}

func (r *PersonalSkillBundleRepository) Task(ctx context.Context, id string) (*types.PersonalSkillBuildTask, error) {
	owner := types.PersonalMarketplaceUser(ctx)
	if owner == "" {
		return nil, ErrPersonalSkillNotFound
	}
	var row types.PersonalSkillBuildTask
	err := r.db.WithContext(ctx).Where("owner_user_id = ? AND id = ?", owner, id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrPersonalSkillNotFound
	}
	return &row, err
}

// Cancel revokes publication immediately but deliberately does not release the
// global build lease: only the worker/reaper can confirm its containers stopped.
func (r *PersonalSkillBundleRepository) Cancel(ctx context.Context, id string) error {
	owner := types.PersonalMarketplaceUser(ctx)
	if owner == "" {
		return ErrPersonalSkillNotFound
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var task types.PersonalSkillBuildTask
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND owner_user_id = ?", id, owner).First(&task).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrPersonalSkillNotFound
			}
			return err
		}
		if types.PersonalSkillTerminal(task.Status) {
			return nil
		}
		if err := tx.Model(&task).Updates(map[string]any{"cancel_requested": true, "status": types.PersonalSkillCancelled, "generation": gorm.Expr("generation + 1")}).Error; err != nil {
			return err
		}
		if err := tx.Model(&types.PersonalSkillVersion{}).Where("owner_user_id = ? AND id = ? AND status <> ?", owner, task.VersionID, types.PersonalSkillReady).Update("status", types.PersonalSkillCancelled).Error; err != nil {
			return err
		}
		return tx.Model(&types.PersonalMarketplaceInstall{}).Where("owner_user_id = ? AND id = ? AND pending_version_id = ?", owner, task.InstallID, task.VersionID).Update("pending_version_id", "").Error
	})
}

// Resolve pins the first ready version used in a session. A pin is rechecked
// against a live account-owned grant, so uninstall never leaves a back door.
func (r *PersonalSkillBundleRepository) Resolve(ctx context.Context, installID, sessionID string) (*types.PersonalSkillVersion, error) {
	return r.resolve(ctx, installID, sessionID, true)
}

// Peek follows an existing session pin without creating one during listing.
func (r *PersonalSkillBundleRepository) Peek(ctx context.Context, installID, sessionID string) (*types.PersonalSkillVersion, error) {
	return r.resolve(ctx, installID, sessionID, false)
}

func (r *PersonalSkillBundleRepository) resolve(ctx context.Context, installID, sessionID string, pinOnUse bool) (*types.PersonalSkillVersion, error) {
	owner := types.PersonalMarketplaceUser(ctx)
	if owner == "" {
		return nil, ErrPersonalSkillNotFound
	}
	var version types.PersonalSkillVersion
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var install types.PersonalMarketplaceInstall
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND owner_user_id = ? AND kind = 'skill' AND skill_bundle = ? AND active_version_id <> ''", installID, owner, true).First(&install).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrPersonalSkillNotFound
			}
			return err
		}
		versionID := install.ActiveVersionID
		if sessionID != "" {
			tenantID, ok := types.TenantIDFromContext(ctx)
			if !ok || tenantID == 0 {
				return ErrPersonalSkillNotFound
			}
			var session types.Session
			if err := tx.Where("id = ? AND user_id = ? AND tenant_id = ?", sessionID, owner, tenantID).First(&session).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrPersonalSkillNotFound
				}
				return err
			}
			var pin types.PersonalSkillSessionVersion
			err := tx.Where("owner_user_id = ? AND session_id = ? AND install_id = ?", owner, sessionID, installID).First(&pin).Error
			if err == nil {
				versionID = pin.VersionID
			} else if errors.Is(err, gorm.ErrRecordNotFound) {
				if pinOnUse {
					pin = types.PersonalSkillSessionVersion{OwnerUserID: owner, SessionID: sessionID, InstallID: installID, VersionID: versionID}
					if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&pin).Error; err != nil {
						return err
					}
					if err := tx.Where("owner_user_id = ? AND session_id = ? AND install_id = ?", owner, sessionID, installID).First(&pin).Error; err != nil {
						return err
					}
					versionID = pin.VersionID
				}
			} else {
				return err
			}
		}
		if err := tx.Where("id = ? AND owner_user_id = ? AND install_id = ? AND status = ? AND prepared_object_json <> ''", versionID, owner, installID, types.PersonalSkillReady).First(&version).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrPersonalSkillNotFound
			}
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &version, nil
}
