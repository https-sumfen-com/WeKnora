package service

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
)

// PersonalSkillBuildAdapter has two adapters: isolated Docker in production,
// and a controlled builder in recovery/state-machine tests. Implementations
// must label every resource with taskID+token and confirm cleanup before return.
type PersonalSkillBuildAdapter interface {
	Build(context.Context, *repository.PersonalSkillBuildClaim, func(string) error) (repository.PersonalSkillBuildResult, error)
	Cleanup(context.Context, string, string) error
	Finalize(context.Context, string, string) error
}

type personalSkillEnqueuer interface {
	EnqueueContext(context.Context, *asynq.Task, ...asynq.Option) (*asynq.TaskInfo, error)
}

// PersonalSkillWorker owns a separate mux/server. Nothing is attached to the
// core, shared, summary or question workers, including during feature rollout.
type PersonalSkillWorker struct {
	repo              *repository.PersonalSkillBundleRepository
	queue             personalSkillEnqueuer
	builder           PersonalSkillBuildAdapter
	clock             func() time.Time
	leaseWindow       time.Duration
	heartbeatInterval time.Duration
	collectSources    func(context.Context, time.Time) error
}

// WithSourceCollector is trusted container wiring, never a request parameter.
func (w *PersonalSkillWorker) WithSourceCollector(collect func(context.Context, time.Time) error) *PersonalSkillWorker {
	w.collectSources = collect
	return w
}

func NewPersonalSkillWorker(repo *repository.PersonalSkillBundleRepository, queue *asynq.Client, builder PersonalSkillBuildAdapter) *PersonalSkillWorker {
	w := &PersonalSkillWorker{repo: repo, builder: builder, clock: time.Now, leaseWindow: 30 * time.Second, heartbeatInterval: 10 * time.Second}
	if queue != nil {
		w.queue = queue
	}
	return w
}

// Start is called only after the platform feature configuration is validated.
// Merely constructing the disabled feature never starts queues or background
// work. The callback records bounded operational failures without task bodies.
func (w *PersonalSkillWorker) Start(ctx context.Context, opt asynq.RedisConnOpt, onError func(error)) (*asynq.Server, error) {
	if w == nil || w.repo == nil || w.queue == nil || w.builder == nil || w.heartbeatInterval <= 0 || w.leaseWindow <= w.heartbeatInterval {
		return nil, errors.New("personal skill worker is not configured")
	}
	srv := asynq.NewServer(opt, asynq.Config{Concurrency: 1, Queues: map[string]int{types.QueuePersonalSkills: 1}, ShutdownTimeout: 25 * time.Second})
	mux := asynq.NewServeMux()
	mux.HandleFunc(types.TypePersonalSkillBuild, func(taskCtx context.Context, task *asynq.Task) error {
		// Server shutdown must cancel construction immediately, leaving the
		// cleanup grace for this task's resources instead of waiting 15 minutes.
		runCtx, cancel := context.WithCancel(taskCtx)
		stop := context.AfterFunc(ctx, cancel)
		defer stop()
		defer cancel()
		return w.Handle(runCtx, task)
	})
	if err := srv.Start(mux); err != nil {
		return nil, err
	}
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			if err := w.Reconcile(ctx); err != nil && onError != nil && ctx.Err() == nil {
				onError(err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	go func() { <-ctx.Done(); srv.Shutdown() }()
	if w.collectSources != nil {
		go func() {
			ticker := time.NewTicker(time.Hour)
			defer ticker.Stop()
			for {
				collectCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
				err := w.collectSources(collectCtx, w.clock())
				cancel()
				if err != nil && onError != nil && ctx.Err() == nil {
					onError(err)
				}
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
	}
	return srv, nil
}

// Reconcile is replayable after application/Redis restarts. A queue acceptance
// followed by a failed DB acknowledgement is intentionally delivered again.
func (w *PersonalSkillWorker) Reconcile(ctx context.Context) error {
	now := w.clock()
	lease, err := w.repo.ExpiredBuild(ctx, now)
	if err != nil {
		return err
	}
	if lease != nil {
		fenced, err := w.repo.FenceExpiredBuild(ctx, *lease, now)
		if err != nil {
			return err
		}
		if fenced {
			cleanupCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
			err := w.builder.Cleanup(cleanupCtx, lease.TaskID, lease.Token)
			cancel()
			if err != nil {
				return errors.New("personal build recovery cleanup failed; slot retained")
			}
			if err := w.builder.Finalize(ctx, lease.TaskID, lease.Token); err != nil {
				return errors.New("personal build recovery artifact cleanup failed; slot retained")
			}
			if err := w.repo.ReleaseBuildAfterCleanup(ctx, lease.TaskID, lease.Token, w.clock()); err != nil {
				return err
			}
		}
	}
	if err := w.repo.ExpireQueuedBuilds(ctx, now); err != nil {
		return err
	}
	tasks, err := w.repo.Dispatchable(ctx, now, 100)
	if err != nil {
		return err
	}
	for _, task := range tasks {
		body, err := json.Marshal(types.PersonalSkillBuildPayload{TaskID: task.ID})
		if err != nil {
			return err
		}
		// No queue-side retry budget is spent merely waiting for a global
		// slot. The durable outbox replays a still-queued task every 30s.
		_, err = w.queue.EnqueueContext(ctx, asynq.NewTask(types.TypePersonalSkillBuild, body), asynq.Queue(types.QueuePersonalSkills), asynq.MaxRetry(0), asynq.Timeout(16*time.Minute))
		if err != nil {
			return errors.New("personal build queue unavailable; task retained for replay")
		}
		if err := w.repo.MarkDispatched(ctx, task, w.clock()); err != nil {
			return err
		}
	}
	return nil
}

func (w *PersonalSkillWorker) Handle(ctx context.Context, t *asynq.Task) error {
	var payload types.PersonalSkillBuildPayload
	if t == nil || len(t.Payload()) > 256 || json.Unmarshal(t.Payload(), &payload) != nil || payload.TaskID == "" {
		return asynq.SkipRetry
	}
	claim, err := w.repo.ClaimBuild(ctx, payload.TaskID, w.clock(), w.leaseWindow)
	if errors.Is(err, repository.ErrPersonalSkillBusy) || errors.Is(err, repository.ErrPersonalSkillStale) {
		return nil
	}
	if err != nil {
		return errors.New("cannot claim personal build; durable task retained")
	}
	// Scope comes exclusively from the server-created persisted task. No
	// principal, credential, URL or source body is accepted from the queue.
	accountCtx := types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: claim.Task.OwnerUserID})
	buildCtx, cancel := context.WithDeadline(accountCtx, claim.Task.DeadlineAt)
	defer cancel()
	stopHeartbeat := make(chan struct{})
	var heartbeat sync.WaitGroup
	heartbeat.Add(1)
	go func() {
		defer heartbeat.Done()
		ticker := time.NewTicker(w.heartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stopHeartbeat:
				return
			case <-buildCtx.Done():
				return
			case <-ticker.C:
				if err := w.repo.HeartbeatBuild(buildCtx, claim, w.clock(), w.leaseWindow); err != nil {
					cancel()
					return
				}
			}
		}
	}()
	defer func() { close(stopHeartbeat); heartbeat.Wait() }()
	result, buildErr := w.builder.Build(buildCtx, claim, func(stage string) error { return w.repo.AdvanceBuild(buildCtx, claim, stage, w.clock()) })
	// Cancellation of Docker exec alone does not stop container processes.
	// Always confirm task-scoped deletion before releasing the global slot.
	cleanupCtx, cleanupCancel := context.WithTimeout(context.WithoutCancel(accountCtx), 25*time.Second)
	cleanupErr := w.builder.Cleanup(cleanupCtx, claim.Task.ID, claim.Task.LeaseToken)
	cleanupCancel()
	if cleanupErr != nil {
		return errors.New("personal build cleanup failed; slot retained for recovery")
	}
	writeCtx, writeCancel := context.WithTimeout(context.WithoutCancel(accountCtx), 10*time.Second)
	defer writeCancel()
	if buildErr == nil && buildCtx.Err() == nil {
		err = w.repo.PublishBuild(writeCtx, claim, result, w.clock())
	} else {
		code, message := "build_failed", "依赖构建或验证失败，未启用新版本"
		var public interface{ PublicBuildFailure() (string, string) }
		if errors.As(buildErr, &public) {
			code, message = public.PublicBuildFailure()
		}
		if errors.Is(buildCtx.Err(), context.DeadlineExceeded) {
			code, message = "installation_timeout", "安装超时，可重试"
		}
		err = w.repo.FailBuild(writeCtx, claim, code, message, w.clock())
	}
	if err != nil && !errors.Is(err, repository.ErrPersonalSkillStale) {
		return errors.New("personal build result persistence failed; recovery will reconcile")
	}
	if err := w.builder.Finalize(writeCtx, claim.Task.ID, claim.Task.LeaseToken); err != nil {
		return errors.New("personal build artifact cleanup failed; slot retained for recovery")
	}
	if err := w.repo.ReleaseBuildAfterCleanup(writeCtx, claim.Task.ID, claim.Task.LeaseToken, w.clock()); err != nil && !errors.Is(err, repository.ErrPersonalSkillStale) {
		return err
	}
	return nil
}
