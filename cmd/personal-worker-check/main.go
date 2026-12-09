// Acceptance probe for the complete durable-worker/build-adapter boundary.
// Fixtures are published into a fresh private MARKET, never uploaded through
// a personal endpoint. No production DB, Redis, user data or credentials load.
package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/agent/skills"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/sandbox"
	"github.com/Tencent/WeKnora/internal/skillbundle"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func publishFixture(market, id string, node bool) error {
	files := map[string]string{"SKILL.md": "---\nname: " + id + "\ndescription: isolated acceptance fixture\n---\nRun scripts/main and read references/input.csv\n", "references/input.csv": "crop,cost\nrice,125\n"}
	if node {
		files["package.json"] = `{"name":"published-node-fixture","version":"1.0.0","dependencies":{"ms":"2.1.3"}}`
		files["scripts/main.js"] = `const fs=require('fs');const ms=require('ms');if(ms('2h')!==7200000||!fs.readFileSync('references/input.csv','utf8').includes('rice'))process.exit(1);fs.writeFileSync(process.env.WEKNORA_SKILL_OUTPUT_DIR+'/result.txt','7200000\n');`
		file, err := os.OpenFile(filepath.Join(market, "skills", id+".zip"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		defer file.Close()
		w := zip.NewWriter(file)
		for name, body := range files {
			out, err := w.Create("wrapper/" + name)
			if err != nil {
				return err
			}
			if _, err := io.WriteString(out, body); err != nil {
				return err
			}
		}
		return w.Close()
	}
	files["requirements.txt"] = "six==1.17.0\n"
	files["scripts/main.py"] = "import six,csv,pathlib,os\nassert six.__version__=='1.17.0'\nvalue=sum(int(row['cost']) for row in csv.DictReader(open('references/input.csv')))\nassert value==125\npathlib.Path(os.environ['WEKNORA_SKILL_OUTPUT_DIR'],'result.txt').write_text(str(value)+'\\n')\n"
	for name, body := range files {
		target := filepath.Join(market, "skills", id, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(target, []byte(body), 0o600); err != nil {
			return err
		}
	}
	return nil
}

func run(ctx context.Context, image, helper, redisSocket string) (resultErr error) {
	if !filepath.IsAbs(redisSocket) || filepath.Dir(redisSocket) != filepath.Dir(helper) || !strings.HasPrefix(filepath.Base(redisSocket), ".personal-probe-") || !strings.HasSuffix(redisSocket, ".sock") {
		return errors.New("a fresh private probe Redis socket beside the helper is required")
	}
	directory, err := os.MkdirTemp(filepath.Dir(helper), ".personal-worker-probe-")
	if err != nil {
		return err
	}
	retainForCleanup := false
	defer func() {
		if !retainForCleanup {
			os.RemoveAll(directory)
		}
	}()
	market := filepath.Join(directory, "market")
	if err := os.MkdirAll(filepath.Join(market, "skills"), 0o700); err != nil {
		return err
	}
	db, err := gorm.Open(sqlite.Open(filepath.Join(directory, "fixture.db")+"?_foreign_keys=on&_busy_timeout=5000"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	defer sqlDB.Close()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&types.PersonalMarketplaceInstall{}, &types.PersonalSkillVersion{}, &types.PersonalSkillBuildTask{}, &types.PersonalSkillBuildLease{}, &types.PersonalSkillSessionVersion{}, &types.Session{}); err != nil {
		return err
	}
	repo := repository.NewPersonalSkillBundleRepository(db)
	store, err := skillbundle.NewLocalStore(filepath.Join(directory, "store"), skillbundle.StoreLimits{ObjectBytes: 512 << 20, AccountBytes: 2 << 30, TotalBytes: 8 << 30}, func(ctx context.Context) string { return types.PersonalMarketplaceUser(ctx) })
	if err != nil {
		return err
	}
	defer store.Close()
	builder, err := service.NewDockerPersonalSkillBuilder(repo, store, helper)
	if err != nil {
		return err
	}
	redisOptions := &asynq.RedisClientOpt{Network: "unix", Addr: redisSocket}
	queue := asynq.NewClient(redisOptions)
	defer queue.Close()
	if err := queue.Ping(); err != nil {
		return errors.New("private probe Redis unavailable")
	}
	worker := service.NewPersonalSkillWorker(repo, queue, builder)
	workerCtx, stopWorker := context.WithCancel(ctx)
	server, err := worker.Start(workerCtx, redisOptions, func(error) { fmt.Println("personal_probe_recovery_retry") })
	if err != nil {
		stopWorker()
		return err
	}
	defer func() { stopWorker(); server.Shutdown() }()
	a := types.WithPrincipal(context.WithValue(ctx, types.TenantIDContextKey, uint64(7)), types.Principal{Type: types.PrincipalWebUser, ID: uuid.NewString()})
	b := types.WithPrincipal(context.WithValue(ctx, types.TenantIDContextKey, uint64(7)), types.Principal{Type: types.PrincipalWebUser, ID: uuid.NewString()})
	backend := types.PersonalSkillBuildBackend{Format: 1, Provider: "docker", Host: os.Getenv("DOCKER_HOST"), Image: image}
	installer, err := service.NewPersonalSkillInstaller(skillbundle.Policy{InstallEnabled: true, BuildEnabled: true, RuntimeEnabled: true, BaseImage: image, BuildTimeout: 15 * time.Minute}, store, repo, repository.NewPersonalMarketplaceRepository(db), market, func(context.Context) (types.PersonalSkillBuildBackend, error) { return backend, nil })
	if err != nil {
		return err
	}
	personalRuntime := service.NewPersonalSkillRuntime(repo, repository.NewPersonalMarketplaceRepository(db), store, installer)
	engine, err := sandbox.NewPersonalBuildEngine(&sandbox.Config{Type: sandbox.SandboxTypeDocker, PlatformManaged: true, DockerHost: backend.Host, DockerImage: image, DockerNetworkMode: "none"}, image)
	if err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		var tasks []types.PersonalSkillBuildTask
		if err := db.WithContext(cleanup).Find(&tasks).Error; err != nil {
			resultErr = errors.Join(resultErr, errors.New("probe cleanup inventory unavailable"))
			retainForCleanup = true
			return
		}
		for _, task := range tasks {
			if task.LeaseToken != "" {
				if err := engine.Cleanup(cleanup, task.ID, task.LeaseToken); err != nil {
					resultErr = errors.Join(resultErr, errors.New("probe task cleanup unconfirmed"))
					retainForCleanup = true
				}
			}
		}
	}()
	for _, node := range []bool{false, true} {
		id := "python-fixture"
		if node {
			id = "node-fixture"
		}
		if err := publishFixture(market, id, node); err != nil {
			return err
		}
		installation, err := installer.Install(a, id)
		if err != nil {
			return err
		}
		grant, task := installation.Install, installation.Task
		if err := worker.Reconcile(ctx); err != nil {
			return err
		}
		var saved *types.PersonalSkillBuildTask
		for {
			saved, err = repo.Task(a, task.ID)
			if err != nil {
				return err
			}
			if types.PersonalSkillTerminal(saved.Status) {
				break
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		}
		if saved.Status != types.PersonalSkillReady {
			return fmt.Errorf("%s did not become ready: %s / %s", id, saved.Status, saved.ErrorCode)
		}
		ready, err := repo.Resolve(a, grant.ID, "")
		if err != nil {
			return err
		}
		if _, err := repo.Resolve(b, grant.ID, ""); !errors.Is(err, repository.ErrPersonalSkillNotFound) {
			return errors.New("cross-account grant resolved")
		}
		var prepared skillbundle.Object
		if err := json.Unmarshal([]byte(ready.PreparedObjectJSON), &prepared); err != nil {
			return err
		}
		if other, err := store.Open(b, prepared); err == nil {
			other.Close()
			return errors.New("cross-account artifact read succeeded")
		}
		if err := func() (restoreErr error) {
			cfg := sandbox.DefaultConfig()
			cfg.Type = sandbox.SandboxTypeDocker
			cfg.PlatformManaged = true
			cfg.PersonalSkillRuntime = true
			cfg.DockerHost = backend.Host
			cfg.DockerImage = image
			cfg.DockerNetworkMode = "none"
			cfg.DockerMemoryBytes = 1 << 30
			cfg.DockerCPULimit = 1
			cfg.DockerPidsLimit = 256
			client, err := sandbox.NewDockerRemoteClient(cfg)
			if err != nil {
				return err
			}
			bindings := sandbox.NewMemorySessionSandboxBindingStore()
			manager, err := sandbox.NewSessionBoundManager(sandbox.SessionBoundManagerConfig{Config: cfg, Client: client, Store: bindings, Checker: sandbox.PermissiveSessionExistenceChecker{}, ConfigID: "personal-probe-" + uuid.NewString()})
			if err != nil {
				return err
			}
			var sessions []string
			defer func() {
				cleanup, cancel := context.WithTimeout(context.WithoutCancel(a), 25*time.Second)
				defer cancel()
				for _, session := range sessions {
					if err := manager.DestroySession(cleanup, session); err != nil {
						restoreErr = errors.Join(restoreErr, errors.New("runtime session cleanup unconfirmed"))
						retainForCleanup = true
					}
				}
			}()
			command := "python scripts/main.py"
			expected := "125"
			if node {
				command = "node scripts/main.js"
				expected = "7200000"
			}
			ids := map[string]bool{}
			for range 2 {
				session := &types.Session{TenantID: 7, UserID: types.PersonalMarketplaceUser(a)}
				if err := db.Create(session).Error; err != nil {
					return err
				}
				sessions = append(sessions, session.ID)
				exec := manager.SessionShellExecutor()
				check, err := exec.ExecShellCommand(a, session.ID, "test ! -e /workspace/output/result.txt && test ! -e "+sandbox.ShellQuote(sandbox.SkillsImageRoot+"/"+id+"/SKILL.md")+" && test \"$(id -u)\" = 1000", sandbox.SessionWorkspaceRoot, 15*time.Second, nil)
				if err != nil {
					return err
				}
				if check.ExitCode != 0 {
					return errors.New("session state or uid isolation failed")
				}
				rows := []*types.TenantSkillEntity{{Name: id, PersonalInstallID: grant.ID, Enabled: true, Status: types.SkillStatusReady}}
				managerSkills := skills.NewManager(&skills.ManagerConfig{Enabled: true}, manager).WithTenantSource(personalRuntime.Source(a, session.ID, manager, rows))
				if err := managerSkills.Initialize(a); err != nil {
					return err
				}
				wrapped, env, err := managerSkills.PrepareShellEnvironment(a, session.ID, id, "cd \"$WEKNORA_SKILL_DIR\" && "+command, nil)
				if err != nil {
					return err
				}
				result, err := exec.ExecShellCommand(a, session.ID, wrapped, sandbox.SessionWorkspaceRoot, 30*time.Second, env)
				if err != nil {
					return err
				}
				if result.ExitCode != 0 {
					return errors.New("prepared skill command failed")
				}
				output, err := manager.SessionFileStore().ReadSessionFile(a, session.ID, "/workspace/output/result.txt")
				if err != nil {
					return err
				}
				if strings.TrimSpace(string(output)) != expected {
					return errors.New("prepared skill produced incorrect output")
				}
				binding, err := bindings.Get(a, sandbox.SessionSandboxKey{TenantID: 7, SessionID: session.ID})
				if err != nil {
					return err
				}
				if binding == nil || ids[binding.SandboxID] {
					return errors.New("sessions share a runtime container")
				}
				ids[binding.SandboxID] = true
				// Reuse goes through the private uid-0 receipt, still rechecking
				// consent; it never extracts a tar into a user-writable directory.
				if _, _, err := managerSkills.PrepareShellEnvironment(a, session.ID, id, "true", nil); err != nil {
					return err
				}
			}
			return nil
		}(); err != nil {
			return fmt.Errorf("%s private artifact restore failed: %w", id, err)
		}
		fmt.Printf("personal_worker_%s_market_install_redis_build_two_session_runtime_passed\n", id)
	}
	return nil
}

func main() {
	image := flag.String("image", "", "fixed existing sandbox image")
	helper := flag.String("helper", "", "trusted proxy binary")
	redisSocket := flag.String("redis-socket", "", "new private probe Redis Unix socket (never production)")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	if err := run(ctx, *image, *helper, *redisSocket); err != nil {
		fmt.Fprintln(os.Stderr, "personal_worker_probe_failed:", err)
		os.Exit(1)
	}
	fmt.Println("personal_worker_probe_passed")
}
