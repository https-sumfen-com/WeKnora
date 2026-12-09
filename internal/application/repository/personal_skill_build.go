package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/skillbundle"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// PersonalSkillBuildClaim is an internal worker capability, never an HTTP body.
// A new token fences an expired or cancelled worker from publishing a result.
type PersonalSkillBuildClaim struct {
	Task    types.PersonalSkillBuildTask
	Version types.PersonalSkillVersion
}

// BuildCleanupVersion is a controller-only capability lookup. The exact
// outstanding lease, task, owner and version must agree. Recovery uses this
// persisted backend even if the platform default was subsequently retargeted.
func (r *PersonalSkillBundleRepository) BuildCleanupVersion(ctx context.Context, taskID, token string) (*types.PersonalSkillVersion, error) {
	if taskID == "" || token == "" {
		return nil, ErrPersonalSkillStale
	}
	var version types.PersonalSkillVersion
	err := r.db.WithContext(ctx).Table("personal_skill_versions AS version").Select("version.*").
		Joins("JOIN personal_skill_build_tasks AS task ON task.version_id = version.id AND task.owner_user_id = version.owner_user_id AND task.install_id = version.install_id").
		Joins("JOIN personal_skill_build_leases AS lease ON lease.id = ? AND lease.task_id = task.id AND lease.token = task.lease_token", "build").
		Where("task.id = ? AND task.lease_token = ?", taskID, token).Take(&version).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrPersonalSkillStale
	}
	return &version, err
}

func (r *PersonalSkillBundleRepository) Dispatchable(ctx context.Context, now time.Time, limit int) ([]types.PersonalSkillBuildTask, error) {
	if limit <= 0 || limit > 100 {
		return nil, fmt.Errorf("invalid dispatch batch limit")
	}
	var tasks []types.PersonalSkillBuildTask
	err := r.db.WithContext(ctx).Where("status = ? AND cancel_requested = ? AND deadline_at > ? AND (enqueued_at IS NULL OR enqueued_at < ?)", types.PersonalSkillQueued, false, now, now.Add(-30*time.Second)).Order("created_at,id").Limit(limit).Find(&tasks).Error
	return tasks, err
}

// MarkDispatched follows queue acceptance. If this write fails, replay is safe:
// duplicate delivery still has to acquire the singleton lease and task token.
func (r *PersonalSkillBundleRepository) MarkDispatched(ctx context.Context, task types.PersonalSkillBuildTask, now time.Time) error {
	return r.db.WithContext(ctx).Model(&types.PersonalSkillBuildTask{}).Where("id = ? AND owner_user_id = ? AND generation = ? AND status = ?", task.ID, task.OwnerUserID, task.Generation, types.PersonalSkillQueued).Update("enqueued_at", now).Error
}

// Expired queued tasks need a terminal state too; filtering them out of the
// outbox alone would leave the UI permanently displaying "queued".
func (r *PersonalSkillBundleRepository) ExpireQueuedBuilds(ctx context.Context, now time.Time) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var tasks []types.PersonalSkillBuildTask
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("status = ? AND deadline_at <= ? AND lease_token = ''", types.PersonalSkillQueued, now).Order("created_at,id").Limit(100).Find(&tasks).Error; err != nil {
			return err
		}
		for _, task := range tasks {
			failed := tx.Model(&types.PersonalSkillBuildTask{}).Where("id = ? AND status = ? AND generation = ?", task.ID, types.PersonalSkillQueued, task.Generation).Updates(map[string]any{"status": types.PersonalSkillFailed, "error_code": "installation_timeout", "error_message": "排队或安装超时，可重试"})
			if failed.Error != nil {
				return failed.Error
			}
			if failed.RowsAffected != 1 {
				continue
			}
			if err := tx.Model(&types.PersonalSkillVersion{}).Where("owner_user_id = ? AND id = ? AND status = ?", task.OwnerUserID, task.VersionID, types.PersonalSkillQueued).Updates(map[string]any{"status": types.PersonalSkillFailed, "error_code": "installation_timeout", "error_message": "排队或安装超时，可重试"}).Error; err != nil {
				return err
			}
			if err := tx.Model(&types.PersonalMarketplaceInstall{}).Where("owner_user_id = ? AND id = ? AND pending_version_id = ?", task.OwnerUserID, task.InstallID, task.VersionID).Update("pending_version_id", "").Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *PersonalSkillBundleRepository) ClaimBuild(ctx context.Context, id string, now time.Time, window time.Duration) (*PersonalSkillBuildClaim, error) {
	if window <= 0 || window > 2*time.Minute {
		return nil, fmt.Errorf("invalid build lease window")
	}
	var claim PersonalSkillBuildClaim
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&types.PersonalSkillBuildLease{ID: "build"}).Error; err != nil {
			return err
		}
		token, until := uuid.NewString(), now.Add(window)
		// Expiry is NOT permission to reuse the slot. A reaper must first
		// verify that the previous task's containers/networks were removed.
		locked := tx.Model(&types.PersonalSkillBuildLease{}).Where("id = ? AND task_id = ''", "build").Updates(map[string]any{"task_id": id, "token": token, "until": until})
		if locked.Error != nil {
			return locked.Error
		}
		if locked.RowsAffected != 1 {
			return ErrPersonalSkillBusy
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND status = ? AND cancel_requested = ? AND deadline_at > ? AND attempts < ?", id, types.PersonalSkillQueued, false, now, 3).First(&claim.Task).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrPersonalSkillStale
			}
			return err
		}
		var grant types.PersonalMarketplaceInstall
		if err := tx.Where("owner_user_id = ? AND id = ? AND pending_version_id = ?", claim.Task.OwnerUserID, claim.Task.InstallID, claim.Task.VersionID).First(&grant).Error; err != nil {
			return ErrPersonalSkillStale
		}
		if err := tx.Where("owner_user_id = ? AND id = ? AND install_id = ? AND status = ?", claim.Task.OwnerUserID, claim.Task.VersionID, claim.Task.InstallID, types.PersonalSkillQueued).First(&claim.Version).Error; err != nil {
			return ErrPersonalSkillStale
		}
		until = minTime(until, claim.Task.DeadlineAt)
		claim.Task.LeaseToken, claim.Task.LeaseUntil, claim.Task.Status = token, &until, types.PersonalSkillValidating
		claim.Task.Attempts++
		if err := tx.Model(&types.PersonalSkillBuildTask{}).Where("id = ? AND generation = ? AND status = ?", id, claim.Task.Generation, types.PersonalSkillQueued).Updates(map[string]any{"lease_token": token, "lease_until": until, "status": types.PersonalSkillValidating, "attempts": claim.Task.Attempts}).Error; err != nil {
			return err
		}
		return tx.Model(&types.PersonalSkillVersion{}).Where("owner_user_id = ? AND id = ?", claim.Task.OwnerUserID, claim.Task.VersionID).Update("status", types.PersonalSkillValidating).Error
	})
	if err != nil {
		return nil, err
	}
	return &claim, nil
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func livePersonalClaim(tx *gorm.DB, claim *PersonalSkillBuildClaim, now time.Time) error {
	if claim == nil || claim.Task.ID == "" || claim.Task.LeaseToken == "" {
		return ErrPersonalSkillStale
	}
	var lease types.PersonalSkillBuildLease
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND task_id = ? AND token = ? AND until > ?", "build", claim.Task.ID, claim.Task.LeaseToken, now).First(&lease).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrPersonalSkillStale
		}
		return err
	}
	var task types.PersonalSkillBuildTask
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND owner_user_id = ? AND version_id = ? AND generation = ? AND lease_token = ? AND lease_until > ? AND deadline_at > ? AND cancel_requested = ?",
		claim.Task.ID, claim.Task.OwnerUserID, claim.Task.VersionID, claim.Task.Generation, claim.Task.LeaseToken, now, now, false).First(&task).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrPersonalSkillStale
		}
		return err
	}
	if types.PersonalSkillTerminal(task.Status) {
		return ErrPersonalSkillStale
	}
	var grants int64
	if err := tx.Model(&types.PersonalMarketplaceInstall{}).Where("owner_user_id = ? AND id = ? AND pending_version_id = ?", task.OwnerUserID, task.InstallID, task.VersionID).Count(&grants).Error; err != nil {
		return err
	}
	if grants != 1 {
		return ErrPersonalSkillStale
	}
	return nil
}

func (r *PersonalSkillBundleRepository) HeartbeatBuild(ctx context.Context, claim *PersonalSkillBuildClaim, now time.Time, window time.Duration) error {
	if window <= 0 || window > 2*time.Minute {
		return fmt.Errorf("invalid build lease window")
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := livePersonalClaim(tx, claim, now); err != nil {
			return err
		}
		until := minTime(now.Add(window), claim.Task.DeadlineAt)
		if err := tx.Model(&types.PersonalSkillBuildTask{}).Where("id = ?", claim.Task.ID).Update("lease_until", until).Error; err != nil {
			return err
		}
		return tx.Model(&types.PersonalSkillBuildLease{}).Where("id = ? AND token = ?", "build", claim.Task.LeaseToken).Update("until", until).Error
	})
}

func (r *PersonalSkillBundleRepository) AdvanceBuild(ctx context.Context, claim *PersonalSkillBuildClaim, next string, now time.Time) error {
	previous := map[string]string{types.PersonalSkillResolving: types.PersonalSkillValidating, types.PersonalSkillBuilding: types.PersonalSkillResolving, types.PersonalSkillVerifying: types.PersonalSkillBuilding}[next]
	if previous == "" {
		return fmt.Errorf("invalid personal build stage transition")
	}
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := livePersonalClaim(tx, claim, now); err != nil {
			return err
		}
		for _, item := range []struct {
			model any
			id    string
		}{{&types.PersonalSkillBuildTask{}, claim.Task.ID}, {&types.PersonalSkillVersion{}, claim.Task.VersionID}} {
			result := tx.Model(item.model).Where("id = ? AND owner_user_id = ? AND status = ?", item.id, claim.Task.OwnerUserID, previous).Update("status", next)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return ErrPersonalSkillStale
			}
		}
		return nil
	})
	if err == nil {
		claim.Task.Status, claim.Version.Status = next, next
	}
	return err
}

type PersonalSkillBuildResult struct {
	PreparedObject     skillbundle.Object
	DependencyLockJSON string
	ExpandedBytes      int64
	PlatformABI        string
}

// PublishBuild only activates a verified immutable artifact. It intentionally
// leaves the worker slot held; ReleaseBuildAfterCleanup is a separate step.
func (r *PersonalSkillBundleRepository) PublishBuild(ctx context.Context, claim *PersonalSkillBuildClaim, result PersonalSkillBuildResult, now time.Time) error {
	if claim == nil || result.PreparedObject.Validate() != nil || result.PreparedObject.Kind != "prepared" || result.PreparedObject.VersionID != claim.Task.VersionID || result.PreparedObject.BuildToken != claim.Task.LeaseToken || claim.Task.LeaseToken == "" || result.PreparedObject.Bytes <= 0 || result.ExpandedBytes <= 0 || result.ExpandedBytes > 512<<20 || result.PlatformABI == "" || !json.Valid([]byte(result.DependencyLockJSON)) {
		return fmt.Errorf("invalid verified personal build result")
	}
	objectJSON, err := json.Marshal(result.PreparedObject)
	if err != nil {
		return err
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := livePersonalClaim(tx, claim, now); err != nil {
			return err
		}
		var source types.PersonalSkillVersion
		if err := tx.Where("id = ? AND owner_user_id = ? AND install_id = ? AND status = ?", claim.Task.VersionID, claim.Task.OwnerUserID, claim.Task.InstallID, types.PersonalSkillVerifying).First(&source).Error; err != nil {
			return ErrPersonalSkillStale
		}
		if source.BaseImage == "" {
			return fmt.Errorf("build source has no fixed base image")
		}
		version := tx.Model(&types.PersonalSkillVersion{}).Where("id = ? AND owner_user_id = ? AND status = ?", claim.Task.VersionID, claim.Task.OwnerUserID, types.PersonalSkillVerifying).Updates(map[string]any{
			"status": types.PersonalSkillReady, "prepared_object_json": string(objectJSON), "prepared_bytes": result.ExpandedBytes, "platform_abi": result.PlatformABI, "dependency_lock_json": result.DependencyLockJSON, "error_code": "", "error_message": ""})
		if version.Error != nil {
			return version.Error
		}
		if version.RowsAffected != 1 {
			return ErrPersonalSkillStale
		}
		grant := tx.Model(&types.PersonalMarketplaceInstall{}).Where("id = ? AND owner_user_id = ? AND pending_version_id = ?", claim.Task.InstallID, claim.Task.OwnerUserID, claim.Task.VersionID).Updates(map[string]any{
			"active_version_id": claim.Task.VersionID, "pending_version_id": "", "skill_bundle": true, "name": source.Name, "description": source.Description, "instructions": source.Instructions, "version": source.Version, "content_hash": source.ContentHash})
		if grant.Error != nil {
			return grant.Error
		}
		if grant.RowsAffected != 1 {
			return ErrPersonalSkillStale
		}
		task := tx.Model(&types.PersonalSkillBuildTask{}).Where("id = ? AND status = ?", claim.Task.ID, types.PersonalSkillVerifying).Update("status", types.PersonalSkillReady)
		if task.Error != nil {
			return task.Error
		}
		if task.RowsAffected != 1 {
			return ErrPersonalSkillStale
		}
		return nil
	})
}

func (r *PersonalSkillBundleRepository) FailBuild(ctx context.Context, claim *PersonalSkillBuildClaim, code, message string, now time.Time) error {
	if len(code) > 64 || len(message) > 512 {
		return fmt.Errorf("build errors must be bounded and sanitized")
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := livePersonalClaim(tx, claim, now); err != nil {
			return err
		}
		if err := tx.Model(&types.PersonalSkillBuildTask{}).Where("id = ?", claim.Task.ID).Updates(map[string]any{"status": types.PersonalSkillFailed, "error_code": code, "error_message": message}).Error; err != nil {
			return err
		}
		if err := tx.Model(&types.PersonalSkillVersion{}).Where("id = ? AND owner_user_id = ?", claim.Task.VersionID, claim.Task.OwnerUserID).Updates(map[string]any{"status": types.PersonalSkillFailed, "error_code": code, "error_message": message}).Error; err != nil {
			return err
		}
		return tx.Model(&types.PersonalMarketplaceInstall{}).Where("id = ? AND owner_user_id = ? AND pending_version_id = ?", claim.Task.InstallID, claim.Task.OwnerUserID, claim.Task.VersionID).Update("pending_version_id", "").Error
	})
}

// ExpiredBuild is consumed only by the internal cleanup controller. An expired
// lease remains occupied until its own container/process cleanup is confirmed.
func (r *PersonalSkillBundleRepository) ExpiredBuild(ctx context.Context, now time.Time) (*types.PersonalSkillBuildLease, error) {
	var lease types.PersonalSkillBuildLease
	result := r.db.WithContext(ctx).Where("id = ? AND task_id <> '' AND until <= ?", "build", now).Limit(1).Find(&lease)
	if result.Error == nil && result.RowsAffected == 0 {
		return nil, nil
	}
	return &lease, result.Error
}

// FenceExpiredBuild serializes recovery with heartbeat/publication. Extending
// the cleanup deadline suppresses duplicate reapers; bumping the generation
// prevents the old worker from renewing or publishing during cleanup.
func (r *PersonalSkillBundleRepository) FenceExpiredBuild(ctx context.Context, lease types.PersonalSkillBuildLease, now time.Time) (bool, error) {
	claimed := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		lock := tx.Model(&types.PersonalSkillBuildLease{}).Where("id = ? AND task_id = ? AND token = ? AND until <= ?", "build", lease.TaskID, lease.Token, now).Update("until", now.Add(30*time.Second))
		if lock.Error != nil {
			return lock.Error
		}
		if lock.RowsAffected != 1 {
			return nil
		}
		claimed = true
		var task types.PersonalSkillBuildTask
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND lease_token = ?", lease.TaskID, lease.Token).First(&task).Error; err != nil {
			return err
		}
		updates := map[string]any{"generation": gorm.Expr("generation + 1")}
		if !types.PersonalSkillTerminal(task.Status) {
			updates["status"], updates["error_code"], updates["error_message"] = types.PersonalSkillFailed, "cleanup_pending", "安装进程中断，资源清理待恢复；未启用新版本"
			if err := tx.Model(&types.PersonalSkillVersion{}).Where("owner_user_id = ? AND id = ? AND status <> ?", task.OwnerUserID, task.VersionID, types.PersonalSkillReady).Updates(map[string]any{"status": types.PersonalSkillFailed, "error_code": "cleanup_pending", "error_message": "安装进程中断，资源清理待恢复；未启用新版本"}).Error; err != nil {
				return err
			}
			if err := tx.Model(&types.PersonalMarketplaceInstall{}).Where("owner_user_id = ? AND id = ? AND pending_version_id = ?", task.OwnerUserID, task.InstallID, task.VersionID).Update("pending_version_id", "").Error; err != nil {
				return err
			}
		}
		return tx.Model(&task).Updates(updates).Error
	})
	return claimed, err
}

// The caller MUST confirm removal of all task-labelled resources first. Do not
// call merely because a heartbeat expired: that could start overlapping builds.
func (r *PersonalSkillBundleRepository) ReleaseBuildAfterCleanup(ctx context.Context, taskID, token string, now time.Time) error {
	if taskID == "" || token == "" {
		return ErrPersonalSkillStale
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var lease types.PersonalSkillBuildLease
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND task_id = ? AND token = ?", "build", taskID, token).First(&lease).Error; err != nil {
			return ErrPersonalSkillStale
		}
		var task types.PersonalSkillBuildTask
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND lease_token = ?", taskID, token).First(&task).Error; err != nil {
			return ErrPersonalSkillStale
		}
		if !types.PersonalSkillTerminal(task.Status) || (task.Status == types.PersonalSkillFailed && task.ErrorCode == "cleanup_pending") {
			if err := tx.Model(&task).Updates(map[string]any{"status": types.PersonalSkillFailed, "generation": gorm.Expr("generation + 1"), "error_code": "build_interrupted", "error_message": "安装进程中断，资源已回收，可重试"}).Error; err != nil {
				return err
			}
			if err := tx.Model(&types.PersonalSkillVersion{}).Where("owner_user_id = ? AND id = ? AND status <> ?", task.OwnerUserID, task.VersionID, types.PersonalSkillReady).Updates(map[string]any{"status": types.PersonalSkillFailed, "error_code": "build_interrupted", "error_message": "安装进程中断，资源已回收，可重试"}).Error; err != nil {
				return err
			}
			if err := tx.Model(&types.PersonalMarketplaceInstall{}).Where("owner_user_id = ? AND id = ? AND pending_version_id = ?", task.OwnerUserID, task.InstallID, task.VersionID).Update("pending_version_id", "").Error; err != nil {
				return err
			}
		}
		if err := tx.Model(&types.PersonalSkillBuildTask{}).Where("id = ? AND lease_token = ?", taskID, token).Updates(map[string]any{"lease_token": "", "lease_until": nil}).Error; err != nil {
			return err
		}
		return tx.Model(&types.PersonalSkillBuildLease{}).Where("id = ? AND token = ?", "build", token).Updates(map[string]any{"task_id": "", "token": "", "until": nil}).Error
	})
}

func (r *PersonalSkillBundleRepository) RetryBuild(ctx context.Context, id string, now time.Time, timeout time.Duration) error {
	owner := types.PersonalMarketplaceUser(ctx)
	if owner == "" || timeout <= 0 {
		return ErrPersonalSkillNotFound
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var task types.PersonalSkillBuildTask
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND owner_user_id = ?", id, owner).First(&task).Error; err != nil {
			return ErrPersonalSkillNotFound
		}
		if (task.Status != types.PersonalSkillFailed && task.Status != types.PersonalSkillCancelled) || task.LeaseToken != "" || task.Attempts >= 3 {
			return ErrPersonalSkillBusy
		}
		var latest types.PersonalSkillBuildTask
		if err := tx.Where("owner_user_id = ? AND install_id = ?", owner, task.InstallID).Order("created_at DESC,id DESC").First(&latest).Error; err != nil {
			return err
		}
		if latest.ID != task.ID {
			return ErrPersonalSkillStale
		}
		grant := tx.Model(&types.PersonalMarketplaceInstall{}).Where("id = ? AND owner_user_id = ? AND pending_version_id = ''", task.InstallID, owner).Update("pending_version_id", task.VersionID)
		if grant.Error != nil {
			return grant.Error
		}
		if grant.RowsAffected != 1 {
			return ErrPersonalSkillStale
		}
		if err := tx.Model(&task).Updates(map[string]any{"status": types.PersonalSkillQueued, "generation": gorm.Expr("generation + 1"), "cancel_requested": false, "enqueued_at": nil, "deadline_at": now.Add(timeout), "error_code": "", "error_message": ""}).Error; err != nil {
			return err
		}
		return tx.Model(&types.PersonalSkillVersion{}).Where("id = ? AND owner_user_id = ? AND status <> ?", task.VersionID, owner, types.PersonalSkillReady).Updates(map[string]any{"status": types.PersonalSkillQueued, "error_code": "", "error_message": ""}).Error
	})
}
