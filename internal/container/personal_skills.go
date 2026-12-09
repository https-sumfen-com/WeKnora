package container

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/sandbox"
	"github.com/Tencent/WeKnora/internal/sandbox/admission"
	"github.com/Tencent/WeKnora/internal/skillbundle"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

type personalSkillServices struct {
	policy    skillbundle.Policy
	installer *service.PersonalSkillInstaller
	runtime   *service.PersonalSkillRuntime
	worker    *service.PersonalSkillWorker
	redis     asynq.RedisConnOpt
}

func newPersonalSkillServices(policy skillbundle.Policy, db *gorm.DB, redisClient *redis.Client, configs repository.TenantSandboxConfigRepository, cleaner interfaces.ResourceCleaner, capacity admission.Registry) (*personalSkillServices, error) {
	services := &personalSkillServices{policy: policy}
	if !policy.RuntimeEnabled {
		return services, nil
	}
	if redisClient == nil {
		return nil, errors.New("personal skills require distributed Redis admission and a dedicated build queue")
	}
	store, err := skillbundle.NewLocalStore(policy.StoreDirectory, policy.StoreLimits, func(ctx context.Context) string { return types.PersonalMarketplaceUser(ctx) })
	if err != nil {
		return nil, err
	}
	cleaner.RegisterWithName("PersonalSkillStore", store.Close)
	versions, grants := repository.NewPersonalSkillBundleRepository(db), repository.NewPersonalMarketplaceRepository(db)
	installer, err := service.NewPersonalSkillInstaller(policy, store, versions, grants, handler.PublishedMarketplaceDirectory(), func(ctx context.Context) (types.PersonalSkillBuildBackend, error) {
		head, err := configs.GetByID(ctx, 0, types.PlatformSandboxHeadID)
		if err != nil || head == nil || head.Config == nil {
			return types.PersonalSkillBuildBackend{}, errors.New("platform sandbox unavailable")
		}
		cfg := head.Config
		if !cfg.PlatformDefaultEnabled || cfg.SandboxType != "docker" || cfg.Docker == nil || cfg.AllocationMode != types.SandboxAllocationSession || cfg.Docker.Image != policy.BaseImage || cfg.Docker.NetworkMode != "none" || !strings.HasPrefix(cfg.Docker.Host, "tcp://") || !filepath.IsAbs(cfg.Docker.TLSCertPath) || cfg.DesktopEnabled || cfg.SkillImage != nil || cfg.VolumeMount != nil || len(cfg.EnvVars) != 0 || cfg.Network != nil {
			return types.PersonalSkillBuildBackend{}, errors.New("unsafe personal platform backend")
		}
		return types.PersonalSkillBuildBackend{Format: 1, Provider: "docker", Host: cfg.Docker.Host, TLSCertPath: cfg.Docker.TLSCertPath, AllowPrivate: cfg.AllowPrivateEndpoints, Image: cfg.Docker.Image, Runtime: cfg.Docker.Runtime}, nil
	})
	if err != nil {
		return nil, err
	}
	services.installer = installer
	services.runtime = service.NewPersonalSkillRuntime(versions, grants, store, installer)
	if !policy.BuildEnabled {
		return services, nil
	}
	helper := strings.TrimSpace(os.Getenv("WEKNORA_PERSONAL_SKILL_PROXY_PATH"))
	if helper == "" {
		helper = "/app/bin/skill-proxy"
	}
	info, err := os.Stat(helper)
	if !filepath.IsAbs(helper) || err != nil || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
		return nil, errors.New("personal skill proxy binary missing or not executable")
	}
	builder, err := service.NewDockerPersonalSkillBuilder(versions, store, helper)
	if err != nil {
		return nil, err
	}
	options := redisClient.Options()
	builder.WithCreateGate(sandbox.PlatformSandboxCreateGate(capacity))
	services.redis = &asynq.RedisClientOpt{Addr: options.Addr, Username: options.Username, Password: options.Password, DB: options.DB, TLSConfig: options.TLSConfig, DialTimeout: options.DialTimeout, ReadTimeout: options.ReadTimeout, WriteTimeout: options.WriteTimeout}
	queue := asynq.NewClient(services.redis)
	cleaner.RegisterWithName("PersonalSkillQueue", queue.Close)
	services.worker = service.NewPersonalSkillWorker(versions, queue, builder)
	services.worker.WithSourceCollector(func(ctx context.Context, now time.Time) error {
		_, _, err := store.CollectSources(ctx, now, 24*time.Hour, 25, versions.RetainSource)
		return err
	})
	return services, nil
}

func startPersonalSkillWorkers(services *personalSkillServices, cleaner interfaces.ResourceCleaner) error {
	if services.worker == nil {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	server, err := services.worker.Start(ctx, services.redis, func(error) {
		logger.Warnf(ctx, "[personal-skills] background recovery incomplete; durable task and resource lease retained")
	})
	if err != nil {
		cancel()
		return err
	}
	cleaner.RegisterWithName("PersonalSkillWorker", func() error { cancel(); server.Shutdown(); return nil })
	return nil
}
