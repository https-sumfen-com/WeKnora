package repository

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/skillbundle"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Optional real-engine gate, deliberately separate from ordinary SQLite unit
// tests. Only the named local scratch DB/socket may be used; no test DDL can be
// accidentally directed at a network or production DSN.
func TestPersonalSkillPostgresRealMigrationAndConcurrentClaims(t *testing.T) {
	dsn := os.Getenv("WEKNORA_TEST_PERSONAL_PG_DSN")
	if dsn == "" {
		t.Skip("requires the isolated personal-skill PostgreSQL fixture")
	}
	require.True(t, strings.HasPrefix(dsn, "host=/tmp/weknora-personal-db-"))
	require.Contains(t, dsn, "dbname=weknora_personal_bundle_test ")
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = sqlDB.Close() })
	var database string
	var local bool
	require.NoError(t, db.Raw("SELECT current_database(), inet_server_addr() IS NULL").Row().Scan(&database, &local))
	require.Equal(t, "weknora_personal_bundle_test", database)
	require.True(t, local, "network PostgreSQL fixtures are forbidden")
	up, err := os.ReadFile("../../../migrations/versioned/000138_personal_skill_bundles.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(up)).Error, "real increment must also be repeatable")
	r := NewPersonalSkillBundleRepository(db)
	ownerA, ownerB := uuid.NewString(), uuid.NewString()
	base := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	a := types.WithPrincipal(base, types.Principal{Type: types.PrincipalWebUser, ID: ownerA})
	b := types.WithPrincipal(base, types.Principal{Type: types.PrincipalWebUser, ID: ownerB})
	versions := []*types.PersonalSkillVersion{pendingVersion(ownerA), pendingVersion(ownerB)}
	var tasks []*types.PersonalSkillBuildTask
	for i, ctx := range []context.Context{a, b} {
		versions[i].BaseImage = "sandbox@sha256:" + strings.Repeat("b", 64)
		_, task, err := r.Queue(ctx, "postgres-concurrency-demo", versions[i], time.Minute)
		require.NoError(t, err)
		tasks = append(tasks, task)
	}
	_, err = r.Task(b, tasks[0].ID)
	require.ErrorIs(t, err, ErrPersonalSkillNotFound)
	type outcome struct {
		claim *PersonalSkillBuildClaim
		err   error
	}
	results := make(chan outcome, 2)
	start := make(chan struct{})
	for _, task := range tasks {
		go func(id string) {
			<-start
			c, err := r.ClaimBuild(context.Background(), id, time.Now(), time.Minute)
			results <- outcome{c, err}
		}(task.ID)
	}
	close(start)
	winners, busy := 0, 0
	var winner *PersonalSkillBuildClaim
	for range 2 {
		result := <-results
		if result.err == nil {
			winners++
			winner = result.claim
		} else {
			require.True(t, errors.Is(result.err, ErrPersonalSkillBusy), result.err)
			busy++
		}
	}
	require.Equal(t, 1, winners)
	require.Equal(t, 1, busy)
	for _, stage := range []string{types.PersonalSkillResolving, types.PersonalSkillBuilding, types.PersonalSkillVerifying} {
		require.NoError(t, r.AdvanceBuild(context.Background(), winner, stage, time.Now()))
	}
	require.NoError(t, r.PublishBuild(context.Background(), winner, testBuildResult(winner), time.Now()))
	require.NoError(t, r.ReleaseBuildAfterCleanup(context.Background(), winner.Task.ID, winner.Task.LeaseToken, time.Now()))
	// Successful private data must make the actual destructive downgrade fail
	// transactionally, without losing the committed version.
	down, err := os.ReadFile("../../../migrations/versioned/000138_personal_skill_bundles.down.sql")
	require.NoError(t, err)
	tx := db.Begin()
	require.NoError(t, tx.Error)
	require.Error(t, tx.Exec(string(down)).Error)
	require.NoError(t, tx.Rollback().Error)
	var count int64
	require.NoError(t, db.Model(&types.PersonalSkillVersion{}).Where("id = ? AND status = ?", winner.Version.ID, types.PersonalSkillReady).Count(&count).Error)
	require.EqualValues(t, 1, count)
	// Primary-key INSERT, not SELECT absence, fences an ambiguous Queue
	// commit. Hold a real transaction uncommitted while the collector starts.
	for _, commit := range []bool{true, false} {
		t.Run(map[bool]string{true: "gc-waits-for-commit", false: "gc-waits-for-rollback"}[commit], func(t *testing.T) {
			v := pendingVersion(ownerA)
			v.InstallID, v.Status = uuid.NewString(), types.PersonalSkillQueued
			pending := db.Begin()
			require.NoError(t, pending.Error)
			t.Cleanup(func() { _ = pending.Rollback().Error })
			require.NoError(t, pending.Create(v).Error)
			task := types.PersonalSkillBuildTask{ID: uuid.NewString(), OwnerUserID: ownerA, InstallID: v.InstallID, VersionID: v.ID,
				Status: types.PersonalSkillQueued, Generation: 1, DeadlineAt: time.Now().Add(time.Minute)}
			require.NoError(t, pending.Create(&task).Error)
			type gcOutcome struct {
				keep bool
				err  error
			}
			result := make(chan gcOutcome, 1)
			gcCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			go func() { keep, err := r.RetainSource(gcCtx, ownerA, v.ID, time.Now()); result <- gcOutcome{keep, err} }()
			select {
			case got := <-result:
				t.Fatalf("collector did not wait for pending SQL outcome: %+v", got)
			case <-time.After(200 * time.Millisecond):
			}
			if commit {
				require.NoError(t, pending.Commit().Error)
			} else {
				require.NoError(t, pending.Rollback().Error)
			}
			got := <-result
			require.NoError(t, got.err)
			require.Equal(t, commit, got.keep, "committed producer retained; rolled-back source fenced")
			if !commit {
				_, _, err := r.Queue(a, "gc-fenced-"+v.ID, v, time.Minute)
				require.Error(t, err, "late Queue cannot reuse a tombstoned UUID")
			}
		})
	}
	t.Run("physical-gc-uses-real-postgres-retention", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "private")
		require.NoError(t, os.Mkdir(root, 0o700))
		store, err := skillbundle.NewLocalStore(root, skillbundle.StoreLimits{ObjectBytes: 4096, AccountBytes: 16384, TotalBytes: 32768}, func(ctx context.Context) string { return types.PersonalMarketplaceUser(ctx) })
		require.NoError(t, err)
		defer store.Close()
		future := time.Now().Add(48 * time.Hour)
		pin, queued, leased := pendingVersion(ownerA), pendingVersion(ownerB), pendingVersion(ownerB)
		for _, v := range []*types.PersonalSkillVersion{pin, queued, leased} {
			v.InstallID, v.Status = uuid.NewString(), types.PersonalSkillFailed
			require.NoError(t, db.Create(v).Error)
		}
		require.NoError(t, db.Create(&types.PersonalSkillSessionVersion{OwnerUserID: ownerA, SessionID: uuid.NewString(), InstallID: pin.InstallID, VersionID: pin.ID}).Error)
		for _, v := range []*types.PersonalSkillVersion{queued, leased} {
			status := types.PersonalSkillQueued
			if v == leased {
				status = types.PersonalSkillFailed
			}
			task := types.PersonalSkillBuildTask{ID: uuid.NewString(), OwnerUserID: v.OwnerUserID, InstallID: v.InstallID, VersionID: v.ID, Status: status, Generation: 1, DeadlineAt: time.Now().Add(-time.Hour)}
			require.NoError(t, db.Create(&task).Error)
			if v == leased {
				require.NoError(t, db.Create(&types.PersonalSkillBuildLease{ID: "gc-fixture", TaskID: task.ID, Token: uuid.NewString(), Until: &future}).Error)
			}
		}
		orphan := uuid.NewString()
		objects := map[string]*skillbundle.Object{}
		owners := map[string]string{orphan: ownerA, winner.Version.ID: winner.Task.OwnerUserID, pin.ID: ownerA, queued.ID: ownerB, leased.ID: ownerB}
		for version, owner := range owners {
			ctx := types.WithPrincipal(context.Background(), types.Principal{Type: types.PrincipalWebUser, ID: owner})
			lease, err := store.BeginSource(ctx, version)
			require.NoError(t, err)
			objects[version], err = store.Put(ctx, version, "source", strings.NewReader("only isolated source GC fixture"))
			require.NoError(t, err)
			require.NoError(t, lease.Close())
		}
		removed, size, err := store.CollectSources(context.Background(), future, 24*time.Hour, 25, r.RetainSource)
		require.NoError(t, err)
		require.Equal(t, 1, removed, "only the unreferenced source may be removed")
		require.Positive(t, size)
		for version, owner := range owners {
			ctx := types.WithPrincipal(context.Background(), types.Principal{Type: types.PrincipalWebUser, ID: owner})
			reader, err := store.Open(ctx, *objects[version])
			if version == orphan {
				require.ErrorIs(t, err, os.ErrNotExist)
			} else {
				require.NoError(t, err, "live grant, pin, queued task and cleanup lease must survive")
				require.NoError(t, reader.Close())
			}
		}
		var tombstone types.PersonalSkillVersion
		require.NoError(t, db.Take(&tombstone, "id = ?", orphan).Error)
		require.Equal(t, "source_gc", tombstone.ErrorCode)
	})
}
