package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/sandbox"
	"github.com/Tencent/WeKnora/internal/skillbridge"
	"github.com/Tencent/WeKnora/internal/skillbundle"
)

// preparePythonSources never stages the skill, scripts, references or user
// data. Static planning/download and PEP517 execution are separate containers.
// The resulting wheels enter the regular resolver as data, not as installed
// code. A source-only transitive/dynamic/system requirement fails closed.
func (b *DockerPersonalSkillBuilder) preparePythonSources(ctx context.Context, engine *sandbox.PersonalBuildEngine, claim *repository.PersonalSkillBuildClaim, declarations *skillbundle.DependencyDeclarations, fetcher skillbridge.Fetcher) (*skillbundle.StagedFile, *skillbridge.PythonSourcePlan, *skillbundle.PreparedManifest, error) {
	if len(declarations.Requirements) == 0 {
		return nil, nil, nil, nil
	}
	stage := func(limit int64) (*skillbundle.StagedFile, error) {
		return b.store.Stage(ctx, claim.Version.ID, claim.Task.LeaseToken, limit)
	}
	online, err := engine.Create(ctx, claim.Task.ID, claim.Task.LeaseToken, true)
	if err != nil {
		return nil, nil, nil, personalContainerFailure(err)
	}
	defer cleanupPersonalPythonPhase(ctx, online)
	if err := personalRun(ctx, online, "/unused", "mkdir -p /workspace/python", nil); err != nil {
		return nil, nil, nil, err
	}
	files := map[string][]byte{"python/requirements.txt": declarations.Requirements}
	if len(declarations.Constraints) > 0 {
		files["python/constraints.txt"] = declarations.Constraints
	}
	if err := seedPersonalFiles(ctx, online, "/workspace", files); err != nil {
		return nil, nil, nil, err
	}
	if err := seedPersonalFiles(ctx, online, "/tmp", map[string][]byte{"weknora-python-sources.py": skillbridge.PythonSourceHelper}); err != nil {
		return nil, nil, nil, err
	}
	helper, err := os.Open(b.helperPath)
	if err != nil {
		return nil, nil, nil, err
	}
	stop, err := online.StartDownloadBridge(ctx, helper, fetcher)
	helper.Close()
	if err != nil {
		return nil, nil, nil, err
	}
	defer stop()
	var output bytes.Buffer
	if err := personalRun(ctx, online, "/unused", "python3 -I /tmp/weknora-python-sources.py plan", &output); err != nil {
		return nil, nil, nil, buildFailure("python_source_plan_failed", "Python 源码依赖解析失败：仅支持受控源；构建依赖须有 wheel，缺失动态依赖、哈希锁定源码或系统库不会自动放宽网络")
	}
	stop()
	var plan skillbridge.PythonSourcePlan
	if output.Len() > 256<<10 || json.Unmarshal(output.Bytes(), &plan) != nil || plan.Format != 1 || len(plan.Sources) > 8 {
		return nil, nil, nil, errors.New("invalid static Python source plan")
	}
	if len(plan.Sources) == 0 {
		return nil, nil, nil, nil
	}
	archive, err := online.FreezeAndArchive(ctx, "/workspace")
	if err != nil {
		return nil, nil, nil, err
	}
	sources, err := stage(512 << 20)
	if err != nil {
		archive.Close()
		return nil, nil, nil, err
	}
	defer sources.Close()
	manifest, normalErr := skillbundle.NormalizePythonSourceDownloads(ctx, archive, sources)
	closeErr := archive.Close()
	if normalErr != nil || closeErr != nil {
		return nil, nil, nil, errors.New("Python source download validation failed")
	}
	if err := online.Remove(ctx); err != nil {
		return nil, nil, nil, err
	}
	// The downloader is GONE before any backend is imported. This environment
	// has no exec bridge/helper and sees only dependency source/cache files.
	offline, err := engine.Create(ctx, claim.Task.ID, claim.Task.LeaseToken, false)
	if err != nil {
		return nil, nil, nil, personalContainerFailure(err)
	}
	defer cleanupPersonalPythonPhase(ctx, offline)
	sealed, err := sources.Seal()
	if err != nil {
		return nil, nil, nil, err
	}
	if err := offline.Stream(ctx, "1000", []string{"tar", "-C", "/workspace", "-xf", "-"}, nil, sealed, nil); err != nil {
		return nil, nil, nil, err
	}
	if err := seedPersonalFiles(ctx, offline, "/tmp", map[string][]byte{"weknora-python-sources.py": skillbridge.PythonSourceHelper}); err != nil {
		return nil, nil, nil, err
	}
	if err := personalRun(ctx, offline, "/unused", "python3 -I /tmp/weknora-python-sources.py build", nil); err != nil {
		return nil, nil, nil, buildFailure("python_source_build_failed", "Python 依赖源码断网构建失败；可能缺少编译工具、系统库或额外动态构建依赖，未修改共享镜像或开放网络")
	}
	archive, err = offline.FreezeAndArchive(ctx, "/workspace")
	if err != nil {
		return nil, nil, nil, err
	}
	wheels, err := stage(512 << 20)
	if err != nil {
		archive.Close()
		return nil, nil, nil, err
	}
	ok := false
	defer func() {
		if !ok {
			wheels.Close()
		}
	}()
	built, normalErr := skillbundle.NormalizeBuiltPythonWheels(ctx, archive, wheels)
	closeErr = archive.Close()
	if normalErr != nil || closeErr != nil {
		return nil, nil, nil, errors.New("offline Python wheel export validation failed")
	}
	count := 0
	for _, entry := range built.Files {
		if entry.Kind == "file" && strings.HasSuffix(entry.Path, ".whl") {
			count++
		}
	}
	if count == 0 {
		return nil, nil, nil, errors.New("Python source build produced no wheels")
	}
	if err := offline.Remove(ctx); err != nil {
		return nil, nil, nil, err
	}
	ok = true
	return wheels, &plan, manifest, nil
}

// Best effort here; the worker still confirms task-wide cleanup and retains
// the singleton lease on any failure. Never make shutdown wait unboundedly.
func cleanupPersonalPythonPhase(ctx context.Context, phase *sandbox.PersonalBuildContainer) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 25*time.Second)
	defer cancel()
	_ = phase.Remove(cleanup)
}

func seedPersonalPythonWheels(ctx context.Context, target *sandbox.PersonalBuildContainer, wheels *skillbundle.StagedFile) error {
	if wheels == nil {
		return nil
	}
	input, err := wheels.Seal()
	if err != nil {
		return err
	}
	return target.Stream(ctx, "1000", []string{"tar", "-C", "/workspace", "-xf", "-"}, nil, input, io.Discard)
}
