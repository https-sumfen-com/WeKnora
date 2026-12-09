package repository

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/skillbundle"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func testBuildResult(c *PersonalSkillBuildClaim) PersonalSkillBuildResult {
	return PersonalSkillBuildResult{PreparedObject: skillbundle.Object{VersionID: c.Task.VersionID, Kind: "prepared", BuildToken: c.Task.LeaseToken, SHA256: strings.Repeat("a", 64), Bytes: 32}, DependencyLockJSON: `{"python":[],"node":[]}`, ExpandedBytes: 128, PlatformABI: "linux/amd64:python3.12:node22"}
}

func TestPersonalBuildUninstallFencesPublicationButRetainsResourceLease(t *testing.T) {
	r, _, a, b := bundleLedger(t)
	now := time.Now()
	v := pendingVersion("a")
	v.BaseImage = "sandbox@sha256:" + strings.Repeat("b", 64)
	grant, task, err := r.Queue(a, "demo", v, time.Minute)
	require.NoError(t, err)
	claim, err := r.ClaimBuild(context.Background(), task.ID, now, time.Minute)
	require.NoError(t, err)
	_, other, err := r.Queue(b, "demo", pendingVersion("b"), time.Minute)
	require.NoError(t, err)
	require.ErrorIs(t, r.Uninstall(b, grant.ID), ErrPersonalSkillNotFound)
	require.NoError(t, r.Uninstall(a, grant.ID))
	saved, err := r.Task(a, task.ID)
	require.NoError(t, err)
	require.Equal(t, types.PersonalSkillCancelled, saved.Status)
	require.Equal(t, claim.Task.LeaseToken, saved.LeaseToken)
	require.ErrorIs(t, r.AdvanceBuild(context.Background(), claim, types.PersonalSkillResolving, now), ErrPersonalSkillStale)
	require.ErrorIs(t, r.PublishBuild(context.Background(), claim, testBuildResult(claim), now), ErrPersonalSkillStale)
	_, err = r.ClaimBuild(context.Background(), other.ID, now, time.Minute)
	require.ErrorIs(t, err, ErrPersonalSkillBusy)
	_, err = r.BuildCleanupVersion(context.Background(), task.ID, claim.Task.LeaseToken)
	require.NoError(t, err, "cleanup capability survives revoking the user grant")
	require.NoError(t, r.ReleaseBuildAfterCleanup(context.Background(), task.ID, claim.Task.LeaseToken, now))
	_, err = r.ClaimBuild(context.Background(), other.ID, now, time.Minute)
	require.NoError(t, err)
	require.ErrorIs(t, r.RetryBuild(a, task.ID, now, time.Minute), ErrPersonalSkillStale)
}

func TestPersonalBuildRepeatedReadySourceDoesNotQueueAnotherBuild(t *testing.T) {
	r, _, a, _ := bundleLedger(t)
	now := time.Now()
	v := pendingVersion("a")
	v.BaseImage = "sandbox@sha256:" + strings.Repeat("b", 64)
	grant, task, err := r.Queue(a, "demo", v, time.Minute)
	require.NoError(t, err)
	claim, err := r.ClaimBuild(context.Background(), task.ID, now, time.Minute)
	require.NoError(t, err)
	for _, stage := range []string{types.PersonalSkillResolving, types.PersonalSkillBuilding, types.PersonalSkillVerifying} {
		require.NoError(t, r.AdvanceBuild(context.Background(), claim, stage, now))
	}
	require.NoError(t, r.PublishBuild(context.Background(), claim, testBuildResult(claim), now))
	require.NoError(t, r.ReleaseBuildAfterCleanup(context.Background(), task.ID, claim.Task.LeaseToken, now))
	copy := pendingVersion("a")
	copy.BaseImage = v.BaseImage
	same, repeated, err := r.Queue(a, "demo", copy, time.Minute)
	require.NoError(t, err)
	require.Equal(t, grant.ID, same.ID)
	require.Equal(t, task.VersionID, same.ActiveVersionID)
	require.Equal(t, task.ID, repeated.ID)
	require.Equal(t, types.PersonalSkillReady, repeated.Status)
	copy.ContentHash = "upgraded-source"
	_, upgrade, err := r.Queue(a, "demo", copy, time.Minute)
	require.NoError(t, err)
	require.NotEqual(t, task.ID, upgrade.ID)
}

func TestPersonalBuildLeaseIsGlobalAndRequiresConfirmedCleanup(t *testing.T) {
	r, db, a, b := bundleLedger(t)
	now := time.Now()
	first := pendingVersion("a")
	first.BaseImage = "sandbox@sha256:" + strings.Repeat("b", 64)
	first.BuildBackendJSON = `{"format":1,"provider":"docker","host":"tcp://original-backend:2376"}`
	_, one, err := r.Queue(a, "demo", first, time.Minute)
	require.NoError(t, err)
	_, two, err := r.Queue(b, "demo", pendingVersion("b"), time.Minute)
	require.NoError(t, err)
	claim, err := r.ClaimBuild(context.Background(), one.ID, now, 10*time.Second)
	require.NoError(t, err)
	claim.Version.BuildBackendJSON = "mutable worker copy must not choose cleanup server"
	cleanupSource, err := r.BuildCleanupVersion(context.Background(), one.ID, claim.Task.LeaseToken)
	require.NoError(t, err)
	require.Equal(t, first.BuildBackendJSON, cleanupSource.BuildBackendJSON)
	_, err = r.BuildCleanupVersion(context.Background(), one.ID, "wrong-token")
	require.ErrorIs(t, err, ErrPersonalSkillStale)
	_, err = r.ClaimBuild(context.Background(), two.ID, now, time.Minute)
	require.ErrorIs(t, err, ErrPersonalSkillBusy)
	_, err = r.ClaimBuild(context.Background(), two.ID, now.Add(11*time.Second), time.Minute)
	require.ErrorIs(t, err, ErrPersonalSkillBusy, "expiry is not proof the previous sandbox stopped")
	require.ErrorIs(t, r.HeartbeatBuild(context.Background(), claim, now.Add(11*time.Second), time.Minute), ErrPersonalSkillStale)
	lease, err := r.ExpiredBuild(context.Background(), now.Add(11*time.Second))
	require.NoError(t, err)
	require.Equal(t, one.ID, lease.TaskID)
	claimed, err := r.FenceExpiredBuild(context.Background(), *lease, now.Add(11*time.Second))
	require.NoError(t, err)
	require.True(t, claimed)
	interrupted, err := r.Task(a, one.ID)
	require.NoError(t, err)
	require.Equal(t, types.PersonalSkillFailed, interrupted.Status, "cleanup outage must not leave an infinite installing status")
	require.Equal(t, "cleanup_pending", interrupted.ErrorCode)
	require.NotEmpty(t, interrupted.LeaseToken, "failure visibility is not permission to overlap unreclaimed builds")
	require.NoError(t, r.ReleaseBuildAfterCleanup(context.Background(), claim.Task.ID, claim.Task.LeaseToken, now.Add(12*time.Second)))
	failed, err := r.Task(a, one.ID)
	require.NoError(t, err)
	require.Equal(t, types.PersonalSkillFailed, failed.Status)
	_, err = r.ClaimBuild(context.Background(), two.ID, now.Add(13*time.Second), time.Minute)
	require.NoError(t, err)
	var global types.PersonalSkillBuildLease
	require.NoError(t, db.First(&global, "id = ?", "build").Error)
	require.Equal(t, two.ID, global.TaskID)
}

func TestPersonalBuildCancellationRetryFencesOldWorker(t *testing.T) {
	r, _, a, b := bundleLedger(t)
	now := time.Now()
	v := pendingVersion("a")
	v.BaseImage = "sandbox@sha256:" + strings.Repeat("b", 64)
	grant, task, err := r.Queue(a, "demo", v, time.Minute)
	require.NoError(t, err)
	old, err := r.ClaimBuild(context.Background(), task.ID, now, time.Minute)
	require.NoError(t, err)
	require.NoError(t, r.Cancel(a, task.ID))
	require.ErrorIs(t, r.RetryBuild(a, task.ID, now, time.Minute), ErrPersonalSkillBusy, "retry must wait until old task cleanup completes")
	require.ErrorIs(t, r.RetryBuild(b, task.ID, now, time.Minute), ErrPersonalSkillNotFound)
	require.ErrorIs(t, r.AdvanceBuild(context.Background(), old, types.PersonalSkillResolving, now), ErrPersonalSkillStale)
	require.NoError(t, r.ReleaseBuildAfterCleanup(context.Background(), task.ID, old.Task.LeaseToken, now))
	require.NoError(t, r.RetryBuild(a, task.ID, now, time.Minute))
	current, err := r.ClaimBuild(context.Background(), task.ID, now, time.Minute)
	require.NoError(t, err)
	require.NotEqual(t, old.Task.LeaseToken, current.Task.LeaseToken)
	require.ErrorIs(t, r.PublishBuild(context.Background(), old, testBuildResult(old), now), ErrPersonalSkillStale)
	for _, stage := range []string{types.PersonalSkillResolving, types.PersonalSkillBuilding, types.PersonalSkillVerifying} {
		require.NoError(t, r.AdvanceBuild(context.Background(), current, stage, now))
	}
	wrongGeneration := testBuildResult(current)
	wrongGeneration.PreparedObject.BuildToken = old.Task.LeaseToken
	require.Error(t, r.PublishBuild(context.Background(), current, wrongGeneration, now), "current task cannot publish an old attempt's orphan artifact")
	current.Version.Instructions = "tampered worker copy"
	require.NoError(t, r.PublishBuild(context.Background(), current, testBuildResult(current), now))
	ready, err := r.Resolve(a, grant.ID, "")
	require.NoError(t, err)
	require.Equal(t, "private instructions", ready.Instructions)
	require.NoError(t, r.ReleaseBuildAfterCleanup(context.Background(), task.ID, current.Task.LeaseToken, now))
	require.ErrorIs(t, r.RetryBuild(a, task.ID, now, time.Minute), ErrPersonalSkillBusy, "ready versions cannot be rebuilt in place")
}

func TestPersonalBuildOutboxReplayFailureAndQueuedTimeout(t *testing.T) {
	r, _, a, _ := bundleLedger(t)
	now := time.Now()
	legacy := pendingVersion("a")
	grant, task, err := r.Queue(a, "demo", legacy, time.Minute)
	require.NoError(t, err)
	rows, err := r.Dispatchable(context.Background(), now, 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.NoError(t, r.MarkDispatched(context.Background(), *task, now))
	rows, err = r.Dispatchable(context.Background(), now.Add(time.Second), 10)
	require.NoError(t, err)
	require.Empty(t, rows)
	rows, err = r.Dispatchable(context.Background(), now.Add(31*time.Second), 10)
	require.NoError(t, err)
	require.Len(t, rows, 1, "lost delivery must be replayable")
	require.NoError(t, r.ExpireQueuedBuilds(context.Background(), now.Add(2*time.Minute)))
	failed, err := r.Task(a, task.ID)
	require.NoError(t, err)
	require.Equal(t, types.PersonalSkillFailed, failed.Status)
	_, err = r.Resolve(a, grant.ID, "")
	require.ErrorIs(t, err, ErrPersonalSkillNotFound)
	require.NoError(t, r.RetryBuild(a, task.ID, now.Add(2*time.Minute), time.Minute))
	claim, err := r.ClaimBuild(context.Background(), task.ID, now.Add(2*time.Minute), time.Minute)
	require.NoError(t, err)
	require.Error(t, r.AdvanceBuild(context.Background(), claim, types.PersonalSkillVerifying, now.Add(2*time.Minute)), "cannot skip validation and dependency resolution")
	require.NoError(t, r.FailBuild(context.Background(), claim, "missing_dependency", "依赖不可用", now.Add(2*time.Minute)))
	require.NoError(t, r.ReleaseBuildAfterCleanup(context.Background(), claim.Task.ID, claim.Task.LeaseToken, now.Add(2*time.Minute)))
}
