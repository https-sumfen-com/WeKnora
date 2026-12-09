package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func bundleLedger(t *testing.T) (*PersonalSkillBundleRepository, *gorm.DB, context.Context, context.Context) {
	t.Helper()
	_, db := newSandboxConfigTestRepo(t)
	require.NoError(t, db.AutoMigrate(&types.PersonalMarketplaceInstall{}, &types.PersonalSkillVersion{}, &types.PersonalSkillBuildTask{}, &types.PersonalSkillSessionVersion{}, &types.PersonalSkillBuildLease{}, &types.Session{}))
	base := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	a := types.WithPrincipal(base, types.Principal{Type: types.PrincipalWebUser, ID: "a"})
	b := types.WithPrincipal(base, types.Principal{Type: types.PrincipalWebUser, ID: "b"})
	return NewPersonalSkillBundleRepository(db), db, a, b
}

func pendingVersion(owner string) *types.PersonalSkillVersion {
	return &types.PersonalSkillVersion{ID: uuid.NewString(), OwnerUserID: owner, Name: "demo", Instructions: "private instructions", ContentHash: "source-digest", SourceKind: "zip", SourceObjectJSON: `{"kind":"source"}`, ManifestJSON: `{"format":1}`}
}

func TestPersonalBundleQueueIsAccountOwnedAndAtomic(t *testing.T) {
	r, db, a, b := bundleLedger(t)
	v := pendingVersion("a")
	grant, task, err := r.Queue(a, "demo", v, 15*time.Minute)
	require.NoError(t, err)
	require.True(t, grant.SkillBundle)
	require.Empty(t, grant.ActiveVersionID)
	require.Empty(t, grant.Instructions, "pending source is not an executable instruction grant")
	require.Equal(t, v.ID, grant.PendingVersionID)
	require.Equal(t, types.PersonalSkillQueued, task.Status)
	projector := &tenantSandboxConfigRepository{db: db}
	visible, err := projector.PersonalSkills(a, 7, "platform")
	require.NoError(t, err)
	require.Empty(t, visible, "a queued full package must not become a builtin executable skill")
	_, repeated, err := r.Queue(a, "demo", pendingVersion("a"), 15*time.Minute)
	require.NoError(t, err)
	require.Equal(t, task.ID, repeated.ID)
	_, err = r.Version(b, v.ID)
	require.ErrorIs(t, err, ErrPersonalSkillNotFound)
	_, err = r.Task(b, task.ID)
	require.ErrorIs(t, err, ErrPersonalSkillNotFound)
	require.ErrorIs(t, r.Cancel(b, task.ID), ErrPersonalSkillNotFound)
	_, _, err = r.Queue(b, "demo", v, time.Minute)
	require.Error(t, err)
	var count int64
	require.NoError(t, db.Model(&types.PersonalSkillVersion{}).Count(&count).Error)
	require.EqualValues(t, 1, count)
	require.NoError(t, r.Cancel(a, task.ID))
	cancelled, err := r.Task(a, task.ID)
	require.NoError(t, err)
	require.Equal(t, types.PersonalSkillCancelled, cancelled.Status)
	require.True(t, cancelled.CancelRequested)
	_, err = r.Resolve(a, grant.ID, "")
	require.ErrorIs(t, err, ErrPersonalSkillNotFound)
}

func TestPersonalBundleUpgradeAndCancelKeepLegacyGrant(t *testing.T) {
	r, db, a, _ := bundleLedger(t)
	legacy := &types.PersonalMarketplaceInstall{ID: uuid.NewString(), OwnerUserID: "a", Kind: "skill", MarketplaceID: "demo", TenantID: 7, Name: "demo", Instructions: "known-good"}
	require.NoError(t, db.Create(legacy).Error)
	grant, task, err := r.Queue(a, "demo", pendingVersion("a"), time.Minute)
	require.NoError(t, err)
	require.False(t, grant.SkillBundle)
	require.Equal(t, "known-good", grant.Instructions)
	projector := &tenantSandboxConfigRepository{db: db}
	visible, err := projector.PersonalSkills(a, 7, "platform")
	require.NoError(t, err)
	require.Len(t, visible, 1)
	require.Equal(t, "known-good", visible[0].Instructions, "pending upgrades retain the previous instruction grant")
	changed := pendingVersion("a")
	changed.ContentHash = "different"
	_, _, err = r.Queue(a, "demo", changed, time.Minute)
	require.ErrorIs(t, err, ErrPersonalSkillBusy)
	require.NoError(t, r.Cancel(a, task.ID))
	got, err := NewPersonalMarketplaceRepository(db).Get(a, "skill", "demo")
	require.NoError(t, err)
	require.Equal(t, "known-good", got.Instructions)
	require.Empty(t, got.PendingVersionID)
}

func TestPersonalBundleSessionPinDoesNotGrantOtherSessionsOrOutliveUninstall(t *testing.T) {
	r, db, a, b := bundleLedger(t)
	grant, _, err := r.Queue(a, "demo", pendingVersion("a"), time.Minute)
	require.NoError(t, err)
	firstID := grant.PendingVersionID
	require.NoError(t, db.Model(&types.PersonalSkillVersion{}).Where("id = ?", firstID).Updates(map[string]any{"status": types.PersonalSkillReady, "prepared_object_json": "verified"}).Error)
	require.NoError(t, db.Model(&types.PersonalMarketplaceInstall{}).Where("id = ?", grant.ID).Updates(map[string]any{"active_version_id": firstID, "pending_version_id": ""}).Error)
	sessionA := &types.Session{TenantID: 7, UserID: "a"}
	sessionB := &types.Session{TenantID: 7, UserID: "b"}
	require.NoError(t, db.Create(sessionA).Error)
	require.NoError(t, db.Create(sessionB).Error)
	first, err := r.Resolve(a, grant.ID, sessionA.ID)
	require.NoError(t, err)
	require.Equal(t, firstID, first.ID)
	_, err = r.Resolve(a, grant.ID, sessionB.ID)
	require.ErrorIs(t, err, ErrPersonalSkillNotFound)
	_, err = r.Resolve(b, grant.ID, sessionA.ID)
	require.ErrorIs(t, err, ErrPersonalSkillNotFound)
	otherSpace := context.WithValue(a, types.TenantIDContextKey, uint64(99))
	_, err = r.Resolve(otherSpace, grant.ID, sessionA.ID)
	require.ErrorIs(t, err, ErrPersonalSkillNotFound, "personal installation must not bypass the current session workspace")
	second := pendingVersion("a")
	second.InstallID, second.Status, second.PreparedObjectJSON = grant.ID, types.PersonalSkillReady, "verified-v2"
	require.NoError(t, db.Create(second).Error)
	require.NoError(t, db.Model(&types.PersonalMarketplaceInstall{}).Where("id = ?", grant.ID).Update("active_version_id", second.ID).Error)
	first, err = r.Resolve(a, grant.ID, sessionA.ID)
	require.NoError(t, err)
	require.Equal(t, firstID, first.ID, "a running session must retain its pinned version")
	latest, err := r.Resolve(a, grant.ID, "")
	require.NoError(t, err)
	require.Equal(t, second.ID, latest.ID)
	require.NoError(t, NewPersonalMarketplaceRepository(db).Delete(a, "skill", "demo"))
	_, err = r.Resolve(a, grant.ID, sessionA.ID)
	require.ErrorIs(t, err, ErrPersonalSkillNotFound)
}
