package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"time"

	"github.com/Tencent/WeKnora/internal/agent/skills"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/skillbundle"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
)

var (
	ErrPersonalSkillDisabled = errors.New("personal skill installation is disabled")
	ErrPersonalSkillSource   = errors.New("invalid published personal skill source")
	ErrPersonalSkillBackend  = errors.New("personal skill backend is unavailable")
)

// PersonalSkillInstaller accepts a published ID, never a client path, URL or
// archive. It snapshots data only; HTTP never executes source or waits for a
// dependency build. The durable outbox is replayed by the dedicated worker.
type PersonalSkillInstaller struct {
	policy          skillbundle.Policy
	store           *skillbundle.LocalStore
	versions        *repository.PersonalSkillBundleRepository
	grants          *repository.PersonalMarketplaceRepository
	marketDirectory string
	backend         func(context.Context) (types.PersonalSkillBuildBackend, error)
}

type PersonalSkillInstallation struct {
	Install *types.PersonalMarketplaceInstall `json:"install"`
	Task    *types.PersonalSkillBuildTask     `json:"task"`
}

func NewPersonalSkillInstaller(policy skillbundle.Policy, store *skillbundle.LocalStore, versions *repository.PersonalSkillBundleRepository, grants *repository.PersonalMarketplaceRepository, marketDirectory string, backend func(context.Context) (types.PersonalSkillBuildBackend, error)) (*PersonalSkillInstaller, error) {
	if store == nil || versions == nil || grants == nil || marketDirectory == "" || backend == nil || policy.BuildTimeout <= 0 {
		return nil, errors.New("invalid personal installer wiring")
	}
	return &PersonalSkillInstaller{policy: policy, store: store, versions: versions, grants: grants, marketDirectory: marketDirectory, backend: backend}, nil
}

func (s *PersonalSkillInstaller) Install(ctx context.Context, id string) (*PersonalSkillInstallation, error) {
	if !s.policy.InstallEnabled || !s.policy.BuildEnabled || !s.policy.RuntimeEnabled {
		return nil, ErrPersonalSkillDisabled
	}
	owner := types.PersonalMarketplaceUser(ctx)
	tenant, ok := types.TenantIDFromContext(ctx)
	if owner == "" || !ok || tenant == 0 {
		return nil, repository.ErrPersonalSkillNotFound
	}
	if !s.policy.AllowsInstall(owner) {
		return nil, ErrPersonalSkillDisabled
	}
	backend, err := s.backend(ctx)
	if err != nil || backend.Format != 1 || backend.Provider != "docker" || backend.Image != s.policy.BaseImage || !skillbundle.IsPinnedImage(backend.Image) || backend.Host == "" {
		return nil, ErrPersonalSkillBackend
	}
	backendJSON, err := json.Marshal(backend)
	if err != nil {
		return nil, ErrPersonalSkillBackend
	}
	versionID := uuid.NewString()
	lease, err := s.store.BeginSource(ctx, versionID)
	if err != nil {
		return nil, err
	}
	defer lease.Close()
	// A Queue error can mean an unacknowledged COMMIT. Only sources never
	// offered to SQL, or a positively acknowledged idempotent result, may be
	// discarded here. The DB-fenced collector handles ambiguous outcomes.
	mayDiscard := true
	defer func() {
		if mayDiscard {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			_ = lease.Discard(cleanup)
		}
	}()
	reader, writer := io.Pipe()
	type snapshotResult struct {
		manifest *skillbundle.Manifest
		kind     string
		err      error
	}
	done := make(chan snapshotResult, 1)
	go func() {
		manifest, kind, err := skillbundle.Published(ctx, s.marketDirectory, id, writer, skillbundle.DefaultLimits())
		_ = writer.CloseWithError(err)
		done <- snapshotResult{manifest, kind, err}
	}()
	object, putErr := s.store.Put(ctx, versionID, "source", reader)
	_ = reader.CloseWithError(putErr)
	source := <-done
	if putErr != nil || source.err != nil {
		if errors.Is(putErr, skillbundle.ErrQuota) {
			return nil, skillbundle.ErrQuota
		}
		return nil, ErrPersonalSkillSource
	}
	snapshotFile, err := s.store.Open(ctx, *object)
	if err != nil {
		return nil, ErrPersonalSkillSource
	}
	defer snapshotFile.Close()
	readAt, ok := snapshotFile.(io.ReaderAt)
	if !ok {
		return nil, ErrPersonalSkillSource
	}
	snapshot, err := skillbundle.OpenSnapshot(readAt, object.Bytes, *source.manifest)
	if err != nil {
		return nil, ErrPersonalSkillSource
	}
	body, err := readPersonalSourceFile(snapshot, "SKILL.md", 256<<10)
	if err != nil {
		return nil, ErrPersonalSkillSource
	}
	parsed, err := skills.ParseSkillFile(string(body))
	if err != nil {
		return nil, ErrPersonalSkillSource
	}
	objectJSON, _ := json.Marshal(object)
	manifestJSON, _ := json.Marshal(source.manifest)
	version := &types.PersonalSkillVersion{ID: versionID, OwnerUserID: owner, Name: parsed.Name, Description: parsed.Description,
		Instructions: parsed.Instructions, ContentHash: source.manifest.SHA256, SourceKind: source.kind,
		SourceObjectJSON: string(objectJSON), ManifestJSON: string(manifestJSON), BaseImage: backend.Image, BuildBackendJSON: string(backendJSON)}
	mayDiscard = false
	grant, task, err := s.versions.Queue(ctx, id, version, s.policy.BuildTimeout)
	if err != nil {
		return nil, err
	}
	mayDiscard = task.VersionID != versionID
	return &PersonalSkillInstallation{Install: grant, Task: task}, nil
}

func (s *PersonalSkillInstaller) Task(ctx context.Context, id string) (*types.PersonalSkillBuildTask, error) {
	return s.versions.Task(ctx, id)
}

func (s *PersonalSkillInstaller) LatestTask(ctx context.Context, installID string) (*types.PersonalSkillBuildTask, error) {
	return s.versions.LatestTask(ctx, installID)
}

func (s *PersonalSkillInstaller) Uninstall(ctx context.Context, installID string) error {
	return s.versions.Uninstall(ctx, installID)
}

func (s *PersonalSkillInstaller) Cancel(ctx context.Context, id string) (*types.PersonalSkillBuildTask, error) {
	if err := s.versions.Cancel(ctx, id); err != nil {
		return nil, err
	}
	return s.versions.Task(ctx, id)
}

func (s *PersonalSkillInstaller) Retry(ctx context.Context, id string) (*types.PersonalSkillBuildTask, error) {
	if !s.policy.AllowsInstall(types.PersonalMarketplaceUser(ctx)) {
		return nil, ErrPersonalSkillDisabled
	}
	if err := s.versions.RetryBuild(ctx, id, time.Now(), s.policy.BuildTimeout); err != nil {
		return nil, err
	}
	return s.versions.Task(ctx, id)
}

// VersionFiles/VersionFile use the account-owned immutable snapshot. They do
// not fall back to the now-mutable market tree, a shared image or a host path.
func (s *PersonalSkillInstaller) source(ctx context.Context, id string) (*skillbundle.SnapshotReader, *skillbundle.Manifest, io.Closer, error) {
	version, err := s.versions.Version(ctx, id)
	if err != nil {
		return nil, nil, nil, err
	}
	rows, err := s.grants.List(ctx, "skill")
	if err != nil {
		return nil, nil, nil, err
	}
	live := false
	for _, row := range rows {
		if row.ID == version.InstallID {
			live = true
			break
		}
	}
	if !live {
		return nil, nil, nil, repository.ErrPersonalSkillNotFound
	}
	var object skillbundle.Object
	var manifest skillbundle.Manifest
	if json.Unmarshal([]byte(version.SourceObjectJSON), &object) != nil || object.VersionID != version.ID || object.Kind != "source" || object.BuildToken != "" || json.Unmarshal([]byte(version.ManifestJSON), &manifest) != nil || manifest.SHA256 != version.ContentHash {
		return nil, nil, nil, ErrPersonalSkillSource
	}
	file, err := s.store.Open(ctx, object)
	if err != nil {
		return nil, nil, nil, ErrPersonalSkillSource
	}
	readAt, ok := file.(io.ReaderAt)
	if !ok {
		file.Close()
		return nil, nil, nil, ErrPersonalSkillSource
	}
	snapshot, err := skillbundle.OpenSnapshot(readAt, object.Bytes, manifest)
	if err != nil {
		file.Close()
		return nil, nil, nil, ErrPersonalSkillSource
	}
	return snapshot, &manifest, file, nil
}

func (s *PersonalSkillInstaller) VersionFiles(ctx context.Context, id string) ([]skillbundle.File, error) {
	_, manifest, closer, err := s.source(ctx, id)
	if err != nil {
		return nil, err
	}
	defer closer.Close()
	return manifest.Files, nil
}

func (s *PersonalSkillInstaller) VersionFile(ctx context.Context, id, name string) ([]byte, error) {
	return s.versionFile(ctx, id, name, 256<<10)
}

func (s *PersonalSkillInstaller) RuntimeFile(ctx context.Context, id, name string) ([]byte, error) {
	return s.versionFile(ctx, id, name, 32<<20)
}

func (s *PersonalSkillInstaller) versionFile(ctx context.Context, id, name string, limit int64) ([]byte, error) {
	if !skillbundle.SafePath(name) {
		return nil, fs.ErrNotExist
	}
	snapshot, _, closer, err := s.source(ctx, id)
	if err != nil {
		return nil, err
	}
	defer closer.Close()
	return readPersonalSourceFile(snapshot, name, limit)
}
