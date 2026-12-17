package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"

	"github.com/Tencent/WeKnora/internal/agent/skills"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/sandbox"
	"github.com/Tencent/WeKnora/internal/skillbundle"
	"github.com/Tencent/WeKnora/internal/types"
)

// PersonalSkillRuntime is shared platform infrastructure; all data methods
// derive the Web account on each operation. It never grants installation.
type PersonalSkillRuntime struct {
	versions *repository.PersonalSkillBundleRepository
	grants   *repository.PersonalMarketplaceRepository
	store    *skillbundle.LocalStore
	files    *PersonalSkillInstaller
}

func NewPersonalSkillRuntime(versions *repository.PersonalSkillBundleRepository, grants *repository.PersonalMarketplaceRepository, store *skillbundle.LocalStore, files *PersonalSkillInstaller) *PersonalSkillRuntime {
	return &PersonalSkillRuntime{versions: versions, grants: grants, store: store, files: files}
}

type personalRunSource struct {
	runtime   *PersonalSkillRuntime
	ctx       context.Context
	sessionID string
	manager   sandbox.Manager
	order     []string
	installs  map[string]string
}

var _ skills.SkillSource = (*personalRunSource)(nil)

func (r *PersonalSkillRuntime) Source(ctx context.Context, sessionID string, manager sandbox.Manager, rows []*types.TenantSkillEntity) skills.SkillSource {
	s := &personalRunSource{runtime: r, ctx: ctx, sessionID: sessionID, manager: manager, installs: make(map[string]string)}
	for _, row := range rows {
		if row == nil || row.PersonalInstallID == "" || !row.Enabled || row.Status != types.SkillStatusReady || !sandbox.IsValidSkillName(row.Name) {
			continue
		}
		if _, exists := s.installs[row.Name]; exists {
			continue
		}
		s.order = append(s.order, row.Name)
		s.installs[row.Name] = row.PersonalInstallID
	}
	return s
}

func (s *personalRunSource) grant(name string) (*types.PersonalMarketplaceInstall, error) {
	id, ok := s.installs[name]
	if !ok {
		return nil, repository.ErrPersonalSkillNotFound
	}
	grant, err := s.runtime.grants.GetSkillByID(s.ctx, id)
	if err != nil {
		return nil, err
	}
	if grant.Name != name {
		return nil, repository.ErrPersonalSkillNotFound
	}
	return grant, nil
}

func (s *personalRunSource) version(name string) (*types.PersonalMarketplaceInstall, *types.PersonalSkillVersion, error) {
	grant, err := s.grant(name)
	if err != nil {
		return nil, nil, err
	}
	if !grant.SkillBundle {
		return grant, nil, nil
	}
	version, err := s.runtime.versions.Resolve(s.ctx, grant.ID, s.sessionID)
	if err != nil {
		return nil, nil, err
	}
	return grant, version, nil
}

func (s *personalRunSource) DiscoverSkills() ([]*skills.SkillMetadata, error) {
	result := make([]*skills.SkillMetadata, 0, len(s.order))
	for _, name := range s.order {
		grant, err := s.grant(name)
		if errors.Is(err, repository.ErrPersonalSkillNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if grant.SkillBundle {
			if _, err := s.runtime.versions.Peek(s.ctx, grant.ID, s.sessionID); errors.Is(err, repository.ErrPersonalSkillNotFound) {
				continue
			} else if err != nil {
				return nil, err
			}
		}
		dir, _ := sandbox.SkillDirFor(name)
		result = append(result, &skills.SkillMetadata{Name: name, Description: grant.Description, BasePath: dir})
	}
	return result, nil
}

func (s *personalRunSource) LoadSkillInstructions(name string) (*skills.Skill, error) {
	grant, version, err := s.version(name)
	if err != nil {
		return nil, err
	}
	dir, _ := sandbox.SkillDirFor(name)
	description, instructions := grant.Description, grant.Instructions
	if version != nil {
		description, instructions = version.Description, version.Instructions
	}
	return &skills.Skill{Name: name, Description: description, Instructions: instructions, BasePath: dir, FilePath: path.Join(dir, "SKILL.md"), Loaded: true}, nil
}

func (s *personalRunSource) LoadSkillFile(name, relative string) (*skills.SkillFile, error) {
	_, version, err := s.version(name)
	if err != nil {
		return nil, err
	}
	if version == nil {
		return nil, fmt.Errorf("instruction-only skill has no bundled resource")
	}
	body, err := s.runtime.files.RuntimeFile(s.ctx, version.ID, relative)
	if err != nil {
		return nil, err
	}
	dir, _ := sandbox.SkillDirFor(name)
	return &skills.SkillFile{Name: relative, Path: path.Join(dir, relative), Content: string(body), IsScript: skills.IsScript(relative)}, nil
}

func (s *personalRunSource) ListSkillFiles(name string) ([]string, error) {
	_, version, err := s.version(name)
	if err != nil {
		return nil, err
	}
	if version == nil {
		return []string{"SKILL.md"}, nil
	}
	files, err := s.runtime.files.VersionFiles(s.ctx, version.ID)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(files))
	for _, file := range files {
		names = append(names, file.Path)
	}
	return names, nil
}

func (s *personalRunSource) GetSkillBasePath(name string) (string, error) {
	if _, _, err := s.version(name); err != nil {
		return "", err
	}
	return sandbox.SkillDirFor(name)
}

func (s *personalRunSource) RemoteScriptPath(name, relative string) (string, error) {
	file, err := s.LoadSkillFile(name, relative)
	if err != nil {
		return "", err
	}
	return file.Path, nil
}

func (s *personalRunSource) PrepareSkill(ctx context.Context, sessionID, name string) (string, error) {
	if sessionID == "" || sessionID != s.sessionID || types.PersonalMarketplaceUser(ctx) == "" || types.PersonalMarketplaceUser(ctx) != types.PersonalMarketplaceUser(s.ctx) {
		return "", repository.ErrPersonalSkillNotFound
	}
	_, version, err := s.version(name)
	if err != nil {
		return "", err
	}
	dir, _ := sandbox.SkillDirFor(name)
	if version == nil {
		return dir, nil
	}
	preparer, ok := s.manager.(sandbox.PersonalSkillPreparer)
	if !ok {
		return "", errors.New("当前对话不支持完整个人技能，请新建平台沙箱对话")
	}
	var object skillbundle.Object
	if len(version.PreparedObjectJSON) > 4096 || json.Unmarshal([]byte(version.PreparedObjectJSON), &object) != nil || object.Validate() != nil || object.Kind != "prepared" || object.VersionID != version.ID || object.BuildToken == "" || version.PlatformABI != "linux/amd64" {
		return "", errors.New("个人技能制品或运行环境无效")
	}
	if err := preparer.PreparePersonalSkill(ctx, sessionID, sandbox.PersonalSkillArtifact{Name: name, VersionID: version.ID, BaseImage: version.BaseImage, SHA256: object.SHA256, Bytes: object.Bytes, ExpandedBytes: version.PreparedBytes, Open: func(readCtx context.Context) (io.ReadCloser, error) { return s.runtime.store.Open(readCtx, object) }}); err != nil {
		return "", err
	}
	// Recheck after potentially slow preparation. An uninstall/upgrade must
	// not turn a late response into an authorization grant.
	current, err := s.runtime.versions.Resolve(ctx, version.InstallID, sessionID)
	if err != nil || current.ID != version.ID {
		return "", repository.ErrPersonalSkillNotFound
	}
	return dir, nil
}
