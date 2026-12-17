package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/skillbundle"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

type controlledPersonalBuilder struct {
	build       func(context.Context, *repository.PersonalSkillBuildClaim, func(string) error) (repository.PersonalSkillBuildResult, error)
	cleanupErr  error
	cleaned     int
	finalizeErr error
	finalized   int
}

func (b *controlledPersonalBuilder) Build(ctx context.Context, c *repository.PersonalSkillBuildClaim, stage func(string) error) (repository.PersonalSkillBuildResult, error) {
	return b.build(ctx, c, stage)
}
func (b *controlledPersonalBuilder) Cleanup(context.Context, string, string) error {
	b.cleaned++
	return b.cleanupErr
}

func (b *controlledPersonalBuilder) Finalize(context.Context, string, string) error {
	b.finalized++
	return b.finalizeErr
}

type controlledPersonalQueue struct {
	accepted int
	err      error
}

func (q *controlledPersonalQueue) EnqueueContext(context.Context, *asynq.Task, ...asynq.Option) (*asynq.TaskInfo, error) {
	if q.err != nil {
		return nil, q.err
	}
	q.accepted++
	return &asynq.TaskInfo{}, nil
}

func TestPersonalSkillWorkerRecoversLostQueueDeliveryAndActivatesVerifiedVersion(t *testing.T) {
	db := newPinTestDB(t)
	require.NoError(t, db.AutoMigrate(&types.PersonalMarketplaceInstall{}, &types.PersonalSkillVersion{}, &types.PersonalSkillBuildTask{}, &types.PersonalSkillBuildLease{}))
	repo := repository.NewPersonalSkillBundleRepository(db)
	owner := types.WithPrincipal(context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7)), types.Principal{Type: types.PrincipalWebUser, ID: "a"})
	version := &types.PersonalSkillVersion{ID: "version", OwnerUserID: "a", Name: "demo", Instructions: "ready instructions", ContentHash: strings.Repeat("a", 64), SourceKind: "zip", SourceObjectJSON: `{}`, ManifestJSON: `{}`, BaseImage: "sandbox@sha256:" + strings.Repeat("b", 64)}
	grant, task, err := repo.Queue(owner, "demo", version, time.Minute)
	require.NoError(t, err)
	queue := &controlledPersonalQueue{err: errors.New("offline")}
	builder := &controlledPersonalBuilder{build: func(ctx context.Context, c *repository.PersonalSkillBuildClaim, stage func(string) error) (repository.PersonalSkillBuildResult, error) {
		require.Equal(t, "a", types.PersonalMarketplaceUser(ctx))
		for _, s := range []string{types.PersonalSkillResolving, types.PersonalSkillBuilding, types.PersonalSkillVerifying} {
			if err := stage(s); err != nil {
				return repository.PersonalSkillBuildResult{}, err
			}
		}
		return repository.PersonalSkillBuildResult{PreparedObject: skillbundle.Object{VersionID: c.Task.VersionID, Kind: "prepared", BuildToken: c.Task.LeaseToken, SHA256: strings.Repeat("c", 64), Bytes: 32}, DependencyLockJSON: `{}`, ExpandedBytes: 128, PlatformABI: "linux/amd64"}, nil
	}}
	w := NewPersonalSkillWorker(repo, nil, builder)
	w.queue = queue
	require.Error(t, w.Reconcile(context.Background()))
	saved, err := repo.Task(owner, task.ID)
	require.NoError(t, err)
	require.Nil(t, saved.EnqueuedAt)
	queue.err = nil
	require.NoError(t, w.Reconcile(context.Background()))
	require.Equal(t, 1, queue.accepted)
	body := []byte(`{"task_id":"` + task.ID + `"}`)
	require.NoError(t, w.Handle(context.Background(), asynq.NewTask(types.TypePersonalSkillBuild, body)))
	require.Equal(t, 1, builder.cleaned)
	ready, err := repo.Resolve(owner, grant.ID, "")
	require.NoError(t, err)
	require.Equal(t, "ready instructions", ready.Instructions)
	require.NoError(t, w.Handle(context.Background(), asynq.NewTask(types.TypePersonalSkillBuild, body)), "duplicate event cannot rebuild a ready version")
	require.Equal(t, 1, builder.cleaned)
}

func TestPersonalSkillWorkerDoesNotReleaseUnconfirmedCleanup(t *testing.T) {
	db := newPinTestDB(t)
	require.NoError(t, db.AutoMigrate(&types.PersonalMarketplaceInstall{}, &types.PersonalSkillVersion{}, &types.PersonalSkillBuildTask{}, &types.PersonalSkillBuildLease{}))
	repo := repository.NewPersonalSkillBundleRepository(db)
	owner := types.WithPrincipal(context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7)), types.Principal{Type: types.PrincipalWebUser, ID: "a"})
	_, task, err := repo.Queue(owner, "demo", &types.PersonalSkillVersion{ID: "version", OwnerUserID: "a", Name: "demo", ContentHash: "hash", SourceKind: "dir", SourceObjectJSON: `{}`, ManifestJSON: `{}`}, time.Minute)
	require.NoError(t, err)
	builder := &controlledPersonalBuilder{cleanupErr: errors.New("daemon unavailable"), build: func(context.Context, *repository.PersonalSkillBuildClaim, func(string) error) (repository.PersonalSkillBuildResult, error) {
		return repository.PersonalSkillBuildResult{}, errors.New("build failed")
	}}
	w := NewPersonalSkillWorker(repo, nil, builder)
	w.queue = &controlledPersonalQueue{}
	require.Error(t, w.Handle(context.Background(), asynq.NewTask(types.TypePersonalSkillBuild, []byte(`{"task_id":"`+task.ID+`"}`))))
	saved, err := repo.Task(owner, task.ID)
	require.NoError(t, err)
	require.NotEmpty(t, saved.LeaseToken, "unknown live resources keep the slot occupied")
	now := time.Now().Add(31 * time.Second)
	w.clock = func() time.Time { return now }
	builder.cleanupErr = nil
	require.NoError(t, w.Reconcile(context.Background()))
	saved, err = repo.Task(owner, task.ID)
	require.NoError(t, err)
	require.Equal(t, types.PersonalSkillFailed, saved.Status)
	require.Empty(t, saved.LeaseToken)
}

func TestPersonalSkillWorkerRetainsLeaseUntilArtifactFinalizationConfirmed(t *testing.T) {
	db := newPinTestDB(t)
	require.NoError(t, db.AutoMigrate(&types.PersonalMarketplaceInstall{}, &types.PersonalSkillVersion{}, &types.PersonalSkillBuildTask{}, &types.PersonalSkillBuildLease{}))
	repo := repository.NewPersonalSkillBundleRepository(db)
	owner := types.WithPrincipal(context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7)), types.Principal{Type: types.PrincipalWebUser, ID: "a"})
	_, task, err := repo.Queue(owner, "demo", &types.PersonalSkillVersion{ID: "version", OwnerUserID: "a", Name: "demo", ContentHash: "hash", SourceKind: "dir", SourceObjectJSON: `{}`, ManifestJSON: `{}`}, time.Minute)
	require.NoError(t, err)
	builder := &controlledPersonalBuilder{finalizeErr: errors.New("disk unavailable"), build: func(context.Context, *repository.PersonalSkillBuildClaim, func(string) error) (repository.PersonalSkillBuildResult, error) {
		return repository.PersonalSkillBuildResult{}, errors.New("cancelled build")
	}}
	w := NewPersonalSkillWorker(repo, nil, builder)
	w.queue = &controlledPersonalQueue{}
	require.Error(t, w.Handle(context.Background(), asynq.NewTask(types.TypePersonalSkillBuild, []byte(`{"task_id":"`+task.ID+`"}`))))
	saved, err := repo.Task(owner, task.ID)
	require.NoError(t, err)
	require.NotEmpty(t, saved.LeaseToken)
	require.Equal(t, 1, builder.finalized)
	builder.finalizeErr = nil
	w.clock = func() time.Time { return time.Now().Add(31 * time.Second) }
	require.NoError(t, w.Reconcile(context.Background()))
	saved, err = repo.Task(owner, task.ID)
	require.NoError(t, err)
	require.Empty(t, saved.LeaseToken)
	require.Equal(t, 2, builder.finalized)
}
