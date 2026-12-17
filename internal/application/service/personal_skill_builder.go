package service

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/sandbox"
	"github.com/Tencent/WeKnora/internal/skillbridge"
	"github.com/Tencent/WeKnora/internal/skillbundle"
	"github.com/Tencent/WeKnora/internal/types"
)

type personalBuildFailure struct{ code, message string }

func (e *personalBuildFailure) Error() string                        { return e.code }
func (e *personalBuildFailure) PublicBuildFailure() (string, string) { return e.code, e.message }
func buildFailure(code, message string) error                        { return &personalBuildFailure{code, message} }

// DockerPersonalSkillBuilder is the production adapter of the durable worker.
// It neither commits an image nor updates a workspace/platform sandbox pointer.
// Dependencies and source are brought together only in the offline phase.
type DockerPersonalSkillBuilder struct {
	repo       *repository.PersonalSkillBundleRepository
	store      *skillbundle.LocalStore
	helperPath string
	createGate func(context.Context) (context.Context, func(), error)
}

func (b *DockerPersonalSkillBuilder) WithCreateGate(gate func(context.Context) (context.Context, func(), error)) *DockerPersonalSkillBuilder {
	b.createGate = gate
	return b
}

func NewDockerPersonalSkillBuilder(repo *repository.PersonalSkillBundleRepository, store *skillbundle.LocalStore, helperPath string) (*DockerPersonalSkillBuilder, error) {
	if repo == nil || store == nil || !filepath.IsAbs(helperPath) {
		return nil, errors.New("invalid personal Docker builder wiring")
	}
	return &DockerPersonalSkillBuilder{repo: repo, store: store, helperPath: helperPath}, nil
}

func personalBuildEngine(version *types.PersonalSkillVersion) (*sandbox.PersonalBuildEngine, error) {
	if version == nil || len(version.BuildBackendJSON) > 16<<10 {
		return nil, errors.New("invalid persisted personal build backend")
	}
	var backend types.PersonalSkillBuildBackend
	if json.Unmarshal([]byte(version.BuildBackendJSON), &backend) != nil || backend.Format != 1 || backend.Provider != "docker" || backend.Image != version.BaseImage || backend.Host == "" {
		return nil, errors.New("missing immutable personal build backend")
	}
	return sandbox.NewPersonalBuildEngine(&sandbox.Config{PlatformManaged: true, Type: sandbox.SandboxTypeDocker, DockerHost: backend.Host, DockerTLSCertPath: backend.TLSCertPath, AllowPrivateEndpoints: backend.AllowPrivate, DockerImage: backend.Image, DockerNetworkMode: "none", DockerRuntime: backend.Runtime}, version.BaseImage)
}

func (b *DockerPersonalSkillBuilder) Cleanup(ctx context.Context, taskID, token string) error {
	version, err := b.repo.BuildCleanupVersion(ctx, taskID, token)
	if err != nil {
		return err
	}
	engine, err := personalBuildEngine(version)
	if err != nil {
		return err
	}
	if err := engine.Cleanup(ctx, taskID, token); err != nil {
		return err
	}
	owner := types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: version.OwnerUserID})
	return b.store.CleanupStaging(owner, version.ID, token)
}

func (b *DockerPersonalSkillBuilder) Finalize(ctx context.Context, taskID, token string) error {
	version, err := b.repo.BuildCleanupVersion(ctx, taskID, token)
	if err != nil {
		return err
	}
	preserve := false
	if version.PreparedObjectJSON != "" {
		var object skillbundle.Object
		if json.Unmarshal([]byte(version.PreparedObjectJSON), &object) != nil || object.Validate() != nil || object.Kind != "prepared" || object.VersionID != version.ID || version.Status != types.PersonalSkillReady {
			return errors.New("ambiguous published personal artifact; cleanup lease retained")
		}
		preserve = object.BuildToken == token
	} else if version.Status == types.PersonalSkillReady {
		return errors.New("published personal artifact metadata missing; cleanup lease retained")
	}
	owner := types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: version.OwnerUserID})
	return b.store.FinalizeBuild(owner, version.ID, token, preserve)
}

type personalDependencyLock struct {
	Format             int                           `json:"format"`
	SourceHash         string                        `json:"source_hash"`
	BaseImage          string                        `json:"base_image"`
	Platform           string                        `json:"platform"`
	PythonRequirements string                        `json:"python_requirements,omitempty"`
	PythonConstraints  string                        `json:"python_constraints,omitempty"`
	PythonSources      *skillbridge.PythonSourcePlan `json:"python_sources,omitempty"`
	PythonBuildCache   *skillbundle.PreparedManifest `json:"python_build_cache,omitempty"`
	NodeRuntime        *skillbridge.NodeRuntimeLock  `json:"node_runtime,omitempty"`
	NodeLock           json.RawMessage               `json:"node_lock,omitempty"`
	DownloadManifest   *skillbundle.PreparedManifest `json:"download_manifest,omitempty"`
}

func (b *DockerPersonalSkillBuilder) Build(ctx context.Context, claim *repository.PersonalSkillBuildClaim, stage func(string) error) (repository.PersonalSkillBuildResult, error) {
	var empty repository.PersonalSkillBuildResult
	if claim == nil || stage == nil || types.PersonalMarketplaceUser(ctx) != claim.Task.OwnerUserID || claim.Version.OwnerUserID != claim.Task.OwnerUserID || claim.Task.VersionID != claim.Version.ID || !skillbundle.SafePath(claim.Version.Name) || strings.Contains(claim.Version.Name, "/") {
		return empty, buildFailure("invalid_source", "安装任务或包归属无效")
	}
	engine, err := personalBuildEngine(&claim.Version)
	if err != nil {
		return empty, buildFailure("backend_unavailable", "个人技能构建环境未就绪，请联系管理员")
	}
	engine.WithCreateGate(b.createGate)
	var object skillbundle.Object
	var manifest skillbundle.Manifest
	if len(claim.Version.SourceObjectJSON) > 4096 || len(claim.Version.ManifestJSON) > 8<<20 || json.Unmarshal([]byte(claim.Version.SourceObjectJSON), &object) != nil || object.Validate() != nil || object.Kind != "source" || object.BuildToken != "" || object.VersionID != claim.Version.ID || json.Unmarshal([]byte(claim.Version.ManifestJSON), &manifest) != nil || manifest.SHA256 != claim.Version.ContentHash {
		return empty, buildFailure("invalid_source", "技能快照或摘要无效")
	}
	file, err := b.store.Open(ctx, object)
	if err != nil {
		return empty, buildFailure("source_unavailable", "个人技能快照不可读取或校验失败")
	}
	defer file.Close()
	reader, ok := file.(io.ReaderAt)
	if !ok {
		return empty, errors.New("private source store does not support bounded ZIP reading")
	}
	source, err := skillbundle.OpenSnapshot(reader, object.Bytes, manifest)
	if err != nil {
		return empty, buildFailure("invalid_source", "技能包含无效文件、摘要或预制运行目录")
	}
	declarations, err := skillbundle.ReadDependencyDeclarations(source)
	if err != nil {
		return empty, buildFailure("unsupported_dependencies", "依赖声明无效或包含非受控源，请检查 requirements.txt/package.json")
	}
	if source.HasFile("pyproject.toml") && !source.HasFile("requirements.txt") {
		return empty, buildFailure("unsupported_dependencies", "当前 Python 安装要求提供 requirements.txt，不单独解析 pyproject.toml")
	}
	var nodeLock []byte
	if source.HasFile("package-lock.json") {
		if len(declarations.PackageJSON) == 0 {
			return empty, buildFailure("invalid_node_lock", "package-lock.json 缺少 package.json")
		}
		raw, err := readPersonalSourceFile(source, "package-lock.json", 8<<20)
		if err != nil {
			return empty, buildFailure("invalid_node_lock", "Node 锁文件不可读取或过大")
		}
		nodeLock, err = skillbridge.SanitizeNodeLock(declarations.PackageJSON, raw)
		if err != nil {
			return empty, buildFailure("invalid_node_lock", "Node 锁文件不匹配或使用了非受控来源，请重新生成 npm 锁文件")
		}
	}
	if len(declarations.PackageJSON) > 0 && len(nodeLock) == 0 && (source.HasFile("yarn.lock") || source.HasFile("pnpm-lock.yaml")) {
		return empty, buildFailure("unsupported_dependencies", "当前仅支持 npm package-lock.json，请为市场包提供 npm 锁文件")
	}
	if err := stage(types.PersonalSkillResolving); err != nil {
		return empty, err
	}
	root := sandbox.SkillsImageRoot + "/" + claim.Version.Name
	needNode := len(declarations.PackageJSON) > 0 || source.HasExtension(".js", ".mjs", ".cjs", ".ts", ".tsx", ".jsx")
	needPython := source.HasFile("requirements.txt") || source.HasExtension(".py")
	lock := personalDependencyLock{Format: 1, SourceHash: manifest.SHA256, BaseImage: claim.Version.BaseImage, Platform: "linux/amd64", PythonRequirements: string(declarations.Requirements), PythonConstraints: string(declarations.Constraints)}
	fetcher := skillbridge.NewPackageFetcher()
	staging := func(ctx context.Context, limit int64) (*skillbundle.StagedFile, error) {
		return b.store.Stage(ctx, claim.Version.ID, claim.Task.LeaseToken, limit)
	}
	var tools *skillbundle.StagedFile
	if needNode {
		runtimeLock, err := skillbridge.ResolveNodeRuntime(ctx, fetcher, "linux/amd64")
		if err != nil {
			return empty, buildFailure("controlled_source_unavailable", "受控 Node 包源不可用或超时，可稍后重试")
		}
		lock.NodeRuntime = &runtimeLock
		tools, err = staging(ctx, 192<<20)
		if err != nil {
			return empty, buildFailure("storage_quota", "个人或平台存储预算不足，未开始构建")
		}
		defer tools.Close()
		if err := skillbridge.WriteNodeRuntime(ctx, fetcher, runtimeLock, tools, staging); err != nil {
			return empty, buildFailure("node_runtime_failed", "私有 Node 工具链下载、配额或完整性校验失败")
		}
	}
	var cache *skillbundle.StagedFile
	pythonWheels, pythonSources, pythonBuildCache, err := b.preparePythonSources(ctx, engine, claim, declarations, fetcher)
	if err != nil {
		return empty, err
	}
	if pythonWheels != nil {
		defer pythonWheels.Close()
	}
	lock.PythonSources, lock.PythonBuildCache = pythonSources, pythonBuildCache
	if len(declarations.Requirements) > 0 || len(declarations.PackageJSON) > 0 {
		download, err := engine.Create(ctx, claim.Task.ID, claim.Task.LeaseToken, true)
		if err != nil {
			return empty, personalContainerFailure(err)
		}
		if err := personalRun(ctx, download, root, "mkdir -p /workspace/python /workspace/wheels /workspace/node /workspace/npm-cache", nil); err != nil {
			return empty, err
		}
		if err := seedPersonalPythonWheels(ctx, download, pythonWheels); err != nil {
			return empty, err
		}
		if tools != nil {
			if err := seedPersonalTools(ctx, download, root, tools); err != nil {
				return empty, err
			}
		}
		files := map[string][]byte{}
		if len(declarations.Requirements) > 0 {
			files["python/requirements.txt"] = declarations.Requirements
		}
		if len(declarations.Constraints) > 0 {
			files["python/constraints.txt"] = declarations.Constraints
		}
		if len(declarations.PackageJSON) > 0 {
			files["node/package.json"] = declarations.PackageJSON
		}
		if len(nodeLock) > 0 {
			files["node/package-lock.json"] = nodeLock
		}
		if err := seedPersonalFiles(ctx, download, "/workspace", files); err != nil {
			return empty, err
		}
		helper, err := os.Open(b.helperPath)
		if err != nil {
			return empty, buildFailure("backend_unavailable", "平台下载工具缺失")
		}
		stop, err := download.StartDownloadBridge(ctx, helper, fetcher)
		helper.Close()
		if err != nil {
			return empty, buildFailure("download_bridge_failed", "隔离下载通道无法启动")
		}
		defer stop()
		if len(declarations.Requirements) > 0 {
			command := "python3 -I -m pip download --only-binary=:all: --find-links /workspace/wheels --dest /workspace/wheels --index-url http://127.0.0.1:8080/pypi/simple/ --trusted-host 127.0.0.1 -r /workspace/python/requirements.txt"
			if len(declarations.Constraints) > 0 {
				command += " -c /workspace/python/constraints.txt"
			}
			if err := personalRun(ctx, download, root, command, nil); err != nil {
				return empty, buildFailure("python_resolve_failed", "无法解析可离线安装的 Python wheel；请检查版本、平台或系统库要求")
			}
		}
		if len(declarations.PackageJSON) > 0 {
			verb := "install"
			if len(nodeLock) > 0 {
				verb = "ci"
			}
			command := "cd /workspace/node && npm " + verb + " --ignore-scripts --include=dev --no-audit --no-fund --cache /workspace/npm-cache --registry http://127.0.0.1:8080/npm/ && rm -rf -- /workspace/node/node_modules"
			if err := personalRun(ctx, download, root, command, nil); err != nil {
				return empty, buildFailure("node_resolve_failed", "Node 依赖或锁文件解析失败，仅支持受控 npm 包源")
			}
		}
		stop()
		archive, err := download.FreezeAndArchive(ctx, "/workspace")
		if err != nil {
			return empty, buildFailure("freeze_failed", "下载环境无法冻结，未使用未经验证的缓存")
		}
		cache, err = staging(ctx, 512<<20)
		if err != nil {
			archive.Close()
			return empty, buildFailure("storage_quota", "依赖缓存超出个人或平台预算")
		}
		defer cache.Close()
		lock.DownloadManifest, err = skillbundle.NormalizeDownloads(ctx, archive, cache)
		closeErr := archive.Close()
		if err != nil || closeErr != nil {
			return empty, buildFailure("cache_validation_failed", "下载缓存不完整或包含不允许的文件")
		}
		if len(declarations.PackageJSON) > 0 {
			completed, err := cache.Seal()
			if err != nil {
				return empty, err
			}
			raw, err := readPersonalTarFile(completed, "node/package-lock.json", 8<<20)
			if err != nil {
				return empty, buildFailure("invalid_node_lock", "下载阶段未生成有效 Node 锁文件")
			}
			nodeLock, err = skillbridge.SanitizeNodeLock(declarations.PackageJSON, raw)
			if err != nil {
				return empty, buildFailure("invalid_node_lock", "解析结果未通过受控锁文件校验")
			}
			lock.NodeLock = nodeLock
		}
		if err := download.Remove(ctx); err != nil {
			return empty, err
		}
	}
	if err := stage(types.PersonalSkillBuilding); err != nil {
		return empty, err
	}
	offline, err := engine.Create(ctx, claim.Task.ID, claim.Task.LeaseToken, false)
	if err != nil {
		return empty, personalContainerFailure(err)
	}
	if err := personalRun(ctx, offline, root, "mkdir -p "+sandbox.ShellQuote(root)+" /workspace/dependencies /workspace/output", nil); err != nil {
		return empty, err
	}
	if err := streamPersonalInput(ctx, offline, []string{"tar", "-C", root, "-xf", "-"}, source.WriteTar); err != nil {
		return empty, buildFailure("source_validation_failed", "完整技能快照导入或文件校验失败")
	}
	if tools != nil {
		if err := seedPersonalTools(ctx, offline, root, tools); err != nil {
			return empty, err
		}
	}
	if cache != nil {
		completed, err := cache.Seal()
		if err != nil {
			return empty, err
		}
		if err := offline.Stream(ctx, "1000", []string{"tar", "-C", "/workspace/dependencies", "-xf", "-"}, nil, completed, nil); err != nil {
			return empty, err
		}
	}
	if needPython {
		command := "python3 -I -m venv --copies " + sandbox.ShellQuote(root+"/.venv")
		if len(declarations.Requirements) > 0 {
			command += " && " + sandbox.ShellQuote(root+"/.venv/bin/python") + " -I -m pip install --no-index --find-links /workspace/dependencies/wheels -r /workspace/dependencies/python/requirements.txt"
			if len(declarations.Constraints) > 0 {
				command += " -c /workspace/dependencies/python/constraints.txt"
			}
		}
		command += " && " + sandbox.ShellQuote(root+"/.venv/bin/python") + " -I -m pip check"
		if err := personalRun(ctx, offline, root, command, nil); err != nil {
			return empty, buildFailure("python_install_failed", "Python 离线安装或依赖一致性检查失败，未启用版本")
		}
	}
	if len(declarations.PackageJSON) > 0 {
		if err := seedPersonalFiles(ctx, offline, root, map[string][]byte{"package-lock.json": nodeLock}); err != nil {
			return empty, err
		}
		command := "cd " + sandbox.ShellQuote(root) + " && npm ci --offline --ignore-scripts=false --engine-strict --include=dev --no-audit --no-fund --cache /workspace/dependencies/npm-cache --registry http://127.0.0.1:8080/npm/ && npm ls --offline --depth=0"
		if err := personalRun(ctx, offline, root, command, nil); err != nil {
			return empty, buildFailure("node_install_failed", "Node 离线安装或生命周期失败，请检查版本、系统库及额外联网要求")
		}
	}
	if err := stage(types.PersonalSkillVerifying); err != nil {
		return empty, err
	}
	archive, err := offline.FreezeAndArchive(ctx, root)
	if err != nil {
		return empty, buildFailure("freeze_failed", "无法冻结构建进程，未导出运行制品")
	}
	defer archive.Close()
	readerPipe, writer := io.Pipe()
	defer readerPipe.Close()
	type exported struct {
		manifest *skillbundle.PreparedManifest
		err      error
	}
	done := make(chan exported, 1)
	go func() {
		m, err := skillbundle.NormalizePrepared(ctx, archive, writer, claim.Version.Name)
		writer.CloseWithError(err)
		done <- exported{m, err}
	}()
	prepared, storeErr := b.store.Put(ctx, claim.Version.ID, "prepared", readerPipe, claim.Task.LeaseToken)
	readerPipe.CloseWithError(storeErr)
	export := <-done
	if export.err != nil || storeErr != nil {
		return empty, buildFailure("artifact_validation_failed", "运行制品类型、链接、大小、摘要或配额校验失败")
	}
	if err := archive.Close(); err != nil {
		return empty, err
	}
	lockJSON, err := json.Marshal(lock)
	if err != nil {
		return empty, err
	}
	return repository.PersonalSkillBuildResult{PreparedObject: *prepared, DependencyLockJSON: string(lockJSON), ExpandedBytes: export.manifest.TotalBytes, PlatformABI: lock.Platform}, nil
}

func personalContainerFailure(err error) error {
	if errors.Is(err, sandbox.ErrPersonalBuildCapacity) {
		return buildFailure("build_capacity", "当前隔离构建资源不足，请稍后重试；未中止其他任务")
	}
	return buildFailure("backend_unavailable", "隔离构建环境不可用，未更改现有服务")
}

func personalRun(ctx context.Context, c *sandbox.PersonalBuildContainer, root, command string, out io.Writer) error {
	path := root + "/.weknora/runtime/bin:" + root + "/.venv/bin:" + root + "/node_modules/.bin:/usr/local/bin:/usr/bin:/bin"
	return c.Stream(ctx, "1000", []string{"/bin/bash", "--noprofile", "--norc", "-e", "-o", "pipefail", "-c", command}, []string{"PATH=" + path, "WEKNORA_SKILL_DIR=" + root, "WEKNORA_ARTIFACT_OUTPUT_DIR=/workspace/output"}, nil, out)
}

func streamPersonalInput(ctx context.Context, c *sandbox.PersonalBuildContainer, argv []string, produce func(context.Context, io.Writer) error) error {
	r, w := io.Pipe()
	defer r.Close()
	done := make(chan error, 1)
	go func() { err := produce(ctx, w); w.CloseWithError(err); done <- err }()
	execErr := c.Stream(ctx, "1000", argv, nil, r, nil)
	r.CloseWithError(execErr)
	if err := <-done; err != nil {
		return err
	}
	return execErr
}

func seedPersonalFiles(ctx context.Context, c *sandbox.PersonalBuildContainer, directory string, files map[string][]byte) error {
	return streamPersonalInput(ctx, c, []string{"tar", "-C", directory, "-xf", "-"}, func(ctx context.Context, out io.Writer) error {
		w := tar.NewWriter(out)
		for name, body := range files {
			if !skillbundle.SafePath(name) || len(body) > 8<<20 {
				return errors.New("invalid generated personal dependency file")
			}
			if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
				return err
			}
			if _, err := w.Write(body); err != nil {
				return err
			}
		}
		return w.Close()
	})
}

func seedPersonalTools(ctx context.Context, c *sandbox.PersonalBuildContainer, root string, tools *skillbundle.StagedFile) error {
	if err := personalRun(ctx, c, root, "mkdir -p "+sandbox.ShellQuote(root+"/.weknora/runtime"), nil); err != nil {
		return err
	}
	r, err := tools.Seal()
	if err != nil {
		return err
	}
	return c.Stream(ctx, "1000", []string{"tar", "-C", root + "/.weknora/runtime", "-xf", "-"}, nil, r, nil)
}

func readPersonalSourceFile(source *skillbundle.SnapshotReader, name string, limit int64) ([]byte, error) {
	f, err := source.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	body, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(body)) > limit {
		return nil, errors.New("personal source metadata exceeds limit")
	}
	return body, nil
}

func readPersonalTarFile(source io.Reader, name string, limit int64) ([]byte, error) {
	r := tar.NewReader(source)
	for {
		h, err := r.Next()
		if err != nil {
			return nil, err
		}
		if h.Name != name {
			continue
		}
		if h.Typeflag != tar.TypeReg || h.Size > limit {
			return nil, errors.New("invalid dependency metadata file")
		}
		return io.ReadAll(io.LimitReader(r, limit+1))
	}
}
