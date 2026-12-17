package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/sandbox"
	"github.com/Tencent/WeKnora/internal/skillbundle"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type personalRuntimeTestManager struct {
	sandbox.Manager
	versions  []string
	sessions  []string
	onPrepare func()
}

func (m *personalRuntimeTestManager) PreparePersonalSkill(_ context.Context, session string, artifact sandbox.PersonalSkillArtifact) error {
	m.versions = append(m.versions, artifact.VersionID)
	m.sessions = append(m.sessions, session)
	if m.onPrepare != nil {
		m.onPrepare()
	}
	return nil
}

func TestPersonalRuntimeSourcePinsOnlyOnUseAndRechecksConsent(t *testing.T) {
	db := newPinTestDB(t)
	require.NoError(t, db.AutoMigrate(&types.PersonalMarketplaceInstall{}, &types.PersonalSkillVersion{}, &types.PersonalSkillBuildTask{}, &types.PersonalSkillBuildLease{}, &types.PersonalSkillSessionVersion{}, &types.Session{}, &types.TenantSandboxConfigEntity{}))
	a := types.WithPrincipal(context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7)), types.Principal{Type: types.PrincipalWebUser, ID: "a"})
	b := types.WithPrincipal(context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7)), types.Principal{Type: types.PrincipalWebUser, ID: "b"})
	repo := repository.NewPersonalSkillBundleRepository(db)
	grants := repository.NewPersonalMarketplaceRepository(db)
	image := "sandbox@sha256:" + strings.Repeat("b", 64)
	version := &types.PersonalSkillVersion{ID: uuid.NewString(), OwnerUserID: "a", Name: "demo", Instructions: "version one", ContentHash: strings.Repeat("a", 64), SourceKind: "zip", SourceObjectJSON: `{}`, ManifestJSON: `{}`, BaseImage: image}
	grant, task, err := repo.Queue(a, "demo", version, time.Minute)
	require.NoError(t, err)
	makeReady := func(v *types.PersonalSkillVersion) {
		object, _ := json.Marshal(skillbundle.Object{VersionID: v.ID, Kind: "prepared", BuildToken: uuid.NewString(), SHA256: strings.Repeat("c", 64), Bytes: 32})
		require.NoError(t, db.Model(&types.PersonalSkillVersion{}).Where("id = ?", v.ID).Updates(map[string]any{"status": types.PersonalSkillReady, "prepared_object_json": string(object), "prepared_bytes": 128, "platform_abi": "linux/amd64"}).Error)
		require.NoError(t, db.Model(&types.PersonalMarketplaceInstall{}).Where("id = ?", grant.ID).Updates(map[string]any{"active_version_id": v.ID, "pending_version_id": "", "skill_bundle": true}).Error)
	}
	makeReady(version)
	first, second, other := &types.Session{TenantID: 7, UserID: "a"}, &types.Session{TenantID: 7, UserID: "a"}, &types.Session{TenantID: 7, UserID: "b"}
	require.NoError(t, db.Create(first).Error)
	require.NoError(t, db.Create(second).Error)
	require.NoError(t, db.Create(other).Error)
	r := NewPersonalSkillRuntime(repo, grants, nil, nil)
	mgr := &personalRuntimeTestManager{}
	rows := []*types.TenantSkillEntity{{Name: "demo", PersonalInstallID: grant.ID, Enabled: true, Status: types.SkillStatusReady}}
	source := r.Source(a, first.ID, mgr, rows)
	metadata, err := source.DiscoverSkills()
	require.NoError(t, err)
	require.Len(t, metadata, 1)
	var pins int64
	require.NoError(t, db.Model(&types.PersonalSkillSessionVersion{}).Count(&pins).Error)
	require.Zero(t, pins, "discovery must not pin every installed skill")
	loaded, err := source.LoadSkillInstructions("demo")
	require.NoError(t, err)
	require.Equal(t, "version one", loaded.Instructions)
	_, err = source.LoadSkillInstructions("not-installed")
	require.Error(t, err)
	newVersion := *version
	newVersion.ID = uuid.NewString()
	newVersion.InstallID = grant.ID
	newVersion.Instructions = "version two"
	require.NoError(t, db.Create(&newVersion).Error)
	makeReady(&newVersion)
	loaded, err = source.LoadSkillInstructions("demo")
	require.NoError(t, err)
	require.Equal(t, "version one", loaded.Instructions)
	peek, err := repo.Peek(a, grant.ID, first.ID)
	require.NoError(t, err)
	require.Equal(t, version.ID, peek.ID)
	// A config still booting the old image must discover its pinned version,
	// not lose the skill because a newer account version uses another image.
	newImage := "sandbox@sha256:" + strings.Repeat("d", 64)
	require.NoError(t, db.Model(&types.PersonalSkillVersion{}).Where("id = ?", newVersion.ID).Update("base_image", newImage).Error)
	configs := repository.NewTenantSandboxConfigRepositoryWithPersonalBundles(db, true)
	require.NoError(t, configs.Create(a, &types.TenantSandboxConfigEntity{ID: "old-platform", TenantID: 7, SandboxType: "docker", Config: &types.TenantSandboxConfig{PlatformManaged: true, Docker: &types.DockerSandboxConfig{Image: image}}}))
	sessionReader := configs.(interface {
		PersonalSkillsForSession(context.Context, uint64, string, string) ([]*types.TenantSkillEntity, error)
	})
	pinnedRows, err := sessionReader.PersonalSkillsForSession(a, 7, "old-platform", first.ID)
	require.NoError(t, err)
	require.Len(t, pinnedRows, 1)
	require.Equal(t, "version one", pinnedRows[0].Instructions)
	lister := &TenantSkillService{configs: configs}
	listed, err := lister.ListUsableSkillsForSession(a, 7, "old-platform", first.ID)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	_, err = lister.ListUsableSkillsForSession(b, 7, "old-platform", first.ID)
	require.Error(t, err, "a session parameter never changes the authenticated account")
	listReader := configs.(interface {
		PersonalSkills(context.Context, uint64, string) ([]*types.TenantSkillEntity, error)
	})
	latestRows, err := listReader.PersonalSkills(a, 7, "old-platform")
	require.NoError(t, err)
	require.Empty(t, latestRows, "a new session on an incompatible image must not advertise the new version")
	latest := r.Source(a, second.ID, mgr, rows)
	loaded, err = latest.LoadSkillInstructions("demo")
	require.NoError(t, err)
	require.Equal(t, "version two", loaded.Instructions)
	prepare := source.(interface {
		PrepareSkill(context.Context, string, string) (string, error)
	})
	_, err = prepare.PrepareSkill(a, first.ID, "demo")
	require.NoError(t, err)
	require.Equal(t, version.ID, mgr.versions[0])
	_, err = prepare.PrepareSkill(a, second.ID, "demo")
	require.ErrorIs(t, err, repository.ErrPersonalSkillNotFound)
	_, err = prepare.PrepareSkill(b, first.ID, "demo")
	require.ErrorIs(t, err, repository.ErrPersonalSkillNotFound)
	stolen := r.Source(b, first.ID, mgr, rows)
	_, err = stolen.LoadSkillInstructions("demo")
	require.ErrorIs(t, err, repository.ErrPersonalSkillNotFound)
	wrongSession := r.Source(a, other.ID, mgr, rows)
	_, err = wrongSession.LoadSkillInstructions("demo")
	require.ErrorIs(t, err, repository.ErrPersonalSkillNotFound)
	// A revoke while a slow restore is finishing must still prevent execution.
	mgr.onPrepare = func() { require.NoError(t, repo.Uninstall(a, grant.ID)) }
	_, err = prepare.PrepareSkill(a, first.ID, "demo")
	require.ErrorIs(t, err, repository.ErrPersonalSkillNotFound)
	_, err = source.LoadSkillInstructions("demo")
	require.ErrorIs(t, err, repository.ErrPersonalSkillNotFound)
	_, err = repo.Task(a, task.ID)
	require.NoError(t, err, "history/cleanup ledger is retained")
}
