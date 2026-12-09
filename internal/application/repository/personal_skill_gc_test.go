package repository

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestPersonalSourceGCFencesUnknownCommitAndLateQueue(t *testing.T) {
	r, db, a, _ := bundleLedger(t)
	v := pendingVersion("a")
	keep, err := r.RetainSource(context.Background(), "a", v.ID, time.Now())
	require.NoError(t, err)
	require.False(t, keep)
	_, _, err = r.Queue(a, "late-commit", v, time.Minute)
	require.Error(t, err, "a reclaimed UUID must never become an installation")
	var count int64
	require.NoError(t, db.Model(&types.PersonalMarketplaceInstall{}).Count(&count).Error)
	require.Zero(t, count, "Queue must roll back the grant too")
	keep, err = r.RetainSource(context.Background(), "b", v.ID, time.Now())
	require.Error(t, err)
	require.True(t, keep, "owner mismatch cannot authorize collection")
	keep, err = r.RetainSource(context.Background(), "a", "../not-a-uuid", time.Now())
	require.Error(t, err)
	require.True(t, keep)
}

func TestPersonalSourceGCRetainsReferencesAndUnfinishedProducers(t *testing.T) {
	for _, reference := range []string{"grant", "pin", "queued", "lease-token", "global-lease", "deadline", "none"} {
		t.Run(reference, func(t *testing.T) {
			r, db, a, _ := bundleLedger(t)
			v := pendingVersion("a")
			grant, task, err := r.Queue(a, "gc-fixture", v, time.Minute)
			require.NoError(t, err)
			now := time.Now().Add(48 * time.Hour)
			require.NoError(t, db.Model(task).Updates(map[string]any{"status": types.PersonalSkillFailed}).Error)
			if reference != "grant" {
				require.NoError(t, db.Delete(grant).Error)
			}
			switch reference {
			case "pin":
				require.NoError(t, db.Create(&types.PersonalSkillSessionVersion{OwnerUserID: "a", SessionID: uuid.NewString(), InstallID: grant.ID, VersionID: v.ID}).Error)
			case "queued":
				require.NoError(t, db.Model(task).Update("status", types.PersonalSkillQueued).Error)
			case "lease-token":
				require.NoError(t, db.Model(task).Update("lease_token", "unreleased").Error)
			case "global-lease":
				require.NoError(t, db.Create(&types.PersonalSkillBuildLease{ID: "build", TaskID: task.ID, Token: "unreleased"}).Error)
			case "deadline":
				require.NoError(t, db.Model(task).Update("deadline_at", now.Add(time.Minute)).Error)
			}
			keep, err := r.RetainSource(context.Background(), "a", v.ID, now)
			require.NoError(t, err)
			require.Equal(t, reference != "none", keep)
			row, err := r.Version(a, v.ID)
			require.NoError(t, err)
			require.Equal(t, v.ContentHash, row.ContentHash, "collector must not overwrite existing version data")
		})
	}
}

func TestPersonalSourceGCTombstoneHasNoExecutableGrant(t *testing.T) {
	r, db, a, _ := bundleLedger(t)
	id := uuid.NewString()
	keep, err := r.RetainSource(context.Background(), "a", id, time.Now())
	require.NoError(t, err)
	require.False(t, keep)
	row, err := r.Version(a, id)
	require.NoError(t, err)
	require.Equal(t, types.PersonalSkillFailed, row.Status)
	require.Equal(t, strings.Repeat("0", 64), row.ContentHash)
	require.Empty(t, row.PreparedObjectJSON)
	var tasks, grants int64
	require.NoError(t, db.Model(&types.PersonalSkillBuildTask{}).Count(&tasks).Error)
	require.NoError(t, db.Model(&types.PersonalMarketplaceInstall{}).Count(&grants).Error)
	require.Zero(t, tasks)
	require.Zero(t, grants)
}
