//go:build docker_integration

package service

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/agent/skills"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/sandbox"
	"github.com/Tencent/WeKnora/internal/sandbox/admission"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// This runs the actual resolver, workspace materialization, session pin, Redis
// binding/admission and Docker file/shell paths. It writes no production rows.
func TestPlatformDefaultDockerIsolationIntegration(t *testing.T) {
	image, host := os.Getenv("DOCKER_INTEGRATION_IMAGE"), os.Getenv("DOCKER_INTEGRATION_HOST")
	if image == "" || host == "" {
		t.Skip("dedicated Docker daemon and image required")
	}
	t.Setenv(sandbox.DockerBackendEnabledEnv, "true")
	sandbox.SetDockerBackendEnabled(true)
	t.Cleanup(sandbox.ClearDockerBackendEnabledOverride)
	db := newPinTestDB(t)
	require.NoError(t, db.AutoMigrate(&types.TenantSandboxConfigEntity{}, &types.PersonalMarketplaceInstall{}))
	configs := repository.NewTenantSandboxConfigRepository(db)
	head := &types.TenantSandboxConfigEntity{ID: types.PlatformSandboxHeadID, TenantID: 0,
		Name: "__platform_default_sandbox__", SandboxType: "docker",
		Config: &types.TenantSandboxConfig{SandboxType: "docker", PlatformDefaultEnabled: true,
			AllocationMode: types.SandboxAllocationSession, Docker: &types.DockerSandboxConfig{
				Image: image, Host: host, NetworkMode: "none", CPULimit: 2, MemoryLimitMB: 2048, PidsLimit: 512, IdleTTLSeconds: 900},
			PlatformSkills: []types.PlatformSandboxSkill{
				{Name: "crop-calendar-planner", Description: "农事日历", Instructions: "按提供的阶段天数生成日历"},
				{Name: "farming-cost-profit-analyzer", Description: "成本分析", Instructions: "按提供的测试数据计算成本及利润"},
			}}}
	require.NoError(t, configs.Create(context.Background(), head))
	redisServer := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	t.Cleanup(func() { _ = rc.Close() })
	bindings, err := sandbox.NewRedisSessionSandboxBindingStore(rc, "platform-acceptance")
	require.NoError(t, err)
	resolver, err := sandbox.NewTenantSandboxResolver(sandbox.TenantSandboxResolverDeps{
		GlobalConfig: sandbox.DefaultConfig(), Loader: NewTenantSandboxConfigLoader(configs),
		Store: bindings, Checker: sandbox.PermissiveSessionExistenceChecker{},
		Admission: admission.NewRedis(rc, "platform-acceptance:"),
	})
	require.NoError(t, err)
	pinner := NewSessionSandboxPinner(db)
	type actor struct {
		tenant        uint64
		user, session string
		ctx           context.Context
		manager       *sandbox.SessionBoundManager
		pin           SandboxPin
	}
	actors := make([]actor, 3)
	for i, tenant := range []uint64{101, 202, 101} {
		a := &actors[i]
		a.tenant, a.user, a.session = tenant, uuid.NewString(), uuid.NewString()
		a.ctx = types.WithSandboxTenantID(types.WithPrincipal(context.Background(), types.Principal{Type: types.PrincipalWebUser, ID: a.user}), tenant)
		_, uninstalled := skillsForRun(a.ctx, pinner, configs, nil, tenant, "", "")
		require.Empty(t, uninstalled, "publishing a platform runtime must not auto-install skills")
		// Each actor explicitly installs the test skills. A shared platform
		// configuration alone no longer makes either skill available.
		for _, skill := range head.Config.PlatformSkills {
			require.NoError(t, repository.NewPersonalMarketplaceRepository(db).Put(a.ctx, &types.PersonalMarketplaceInstall{
				ID: uuid.NewString(), OwnerUserID: a.user, TenantID: tenant, Kind: "skill", MarketplaceID: skill.Name,
				Name: skill.Name, Description: skill.Description, Instructions: skill.Instructions,
			}))
		}
		require.NoError(t, db.Model(&types.Session{}).Create(map[string]any{"id": a.session, "tenant_id": tenant, "user_id": a.user}).Error)
		mgr, pin, err := resolveSandboxForExecution(a.ctx, resolver, nil, pinner, tenant, a.session, "", nil)
		require.NoError(t, err)
		a.manager, a.pin = mgr.(*sandbox.SessionBoundManager), pin
		current := a
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(current.ctx, 30*time.Second)
			defer cancel()
			require.NoError(t, current.manager.DestroySession(ctx, current.session))
		})
		_, rows := skillsForRun(a.ctx, pinner, configs, repository.NewTenantSkillRepository(db), tenant, a.session, "")
		require.Len(t, rows, 2)
		require.Equal(t, tenant, rows[0].TenantID)
	}
	require.NotEqual(t, actors[0].pin.ConfigID, actors[1].pin.ConfigID)
	require.Equal(t, actors[0].pin.ConfigID, actors[2].pin.ConfigID, "one workspace may share configuration but not machines")
	exec := func(a actor, command string) *sandbox.ExecuteResult {
		r, err := a.manager.SessionShellExecutor().ExecShellCommand(a.ctx, a.session, command, sandbox.SessionWorkspaceRoot, 30*time.Second, nil)
		require.NoError(t, err)
		require.True(t, r.IsSuccess(), "%+v", r)
		return r
	}
	execSkill := func(a actor, name, command string) *sandbox.ExecuteResult {
		_, rows := skillsForRun(a.ctx, pinner, configs, nil, a.tenant, a.session, "")
		manager := skills.NewManager(&skills.ManagerConfig{Enabled: true}, a.manager)
		manager.WithTenantSource(skills.NewTenantSkillSource(rows, nil))
		require.NoError(t, manager.Initialize(a.ctx))
		wrapped, env, err := manager.PrepareShellEnvironment(a.ctx, a.session, name, command, nil)
		require.NoError(t, err)
		r, err := a.manager.SessionShellExecutor().ExecShellCommand(a.ctx, a.session, wrapped, sandbox.SessionWorkspaceRoot, 30*time.Second, env)
		require.NoError(t, err)
		require.True(t, r.IsSuccess(), "%+v", r)
		return r
	}
	calendar := `python - <<'PY'
from datetime import date,timedelta
from pathlib import Path
import csv
Path('/workspace/private-owner').write_text('A')
with open('/workspace/output/calendar.csv','w') as f:
 w=csv.writer(f);w.writerow(['stage','date','basis'])
 for stage,offset in [('sowing',0),('inspection',15),('harvest',90)]:w.writerow([stage,(date(2027,3,1)+timedelta(days=offset)).isoformat(),'acceptance-test assumption'])
print('calendar-ok')
PY`
	cost := `python - <<'PY'
from pathlib import Path
from decimal import Decimal as D
import csv
Path('/workspace/private-owner').write_text('B')
cost=D('20000'); quantity=D('10')*D('1000'); revenue=quantity*D('2.5')
assert revenue-cost==D('5000') and cost/quantity==D('2')
with open('/workspace/output/cost.csv','w') as f:
 w=csv.writer(f);w.writerows([['metric','value'],['cost',str(cost)],['revenue',str(revenue)],['profit',str(revenue-cost)],['break_even_price',str(cost/quantity)]])
print('cost-ok')
PY`
	require.Contains(t, execSkill(actors[0], "crop-calendar-planner", calendar).Stdout, "calendar-ok")
	require.Contains(t, execSkill(actors[1], "farming-cost-profit-analyzer", cost).Stdout, "cost-ok")
	exec(actors[2], "test ! -e /workspace/private-owner && printf C > /workspace/private-owner")
	for i, expected := range []string{"A", "B", "C"} {
		require.Equal(t, expected, strings.TrimSpace(exec(actors[i], "cat /workspace/private-owner").Stdout))
	}
	exec(actors[1], "test ! -e /workspace/output/calendar.csv")
	for _, file := range []struct {
		actor          int
		path, contains string
	}{{0, "calendar.csv", "2027-03-01"}, {1, "cost.csv", "profit,5000"}} {
		data, err := actors[file.actor].manager.SessionFileStore().ReadSessionFile(actors[file.actor].ctx, actors[file.actor].session, "/workspace/output/"+file.path)
		require.NoError(t, err)
		require.Contains(t, string(data), file.contains)
	}
	require.NoError(t, repository.NewPersonalMarketplaceRepository(db).Delete(actors[0].ctx, "skill", "crop-calendar-planner"))
	_, remaining := skillsForRun(actors[0].ctx, pinner, configs, nil, actors[0].tenant, actors[0].session, "")
	blocked := skills.NewManager(&skills.ManagerConfig{Enabled: true}, actors[0].manager)
	blocked.WithTenantSource(skills.NewTenantSkillSource(remaining, nil))
	require.NoError(t, blocked.Initialize(actors[0].ctx))
	_, _, err = blocked.PrepareShellEnvironment(actors[0].ctx, actors[0].session, "crop-calendar-planner", "true", nil)
	require.Error(t, err, "an existing container must not preserve revoked named-skill access")
	require.Contains(t, execSkill(actors[2], "crop-calendar-planner", "printf still-installed").Stdout, "still-installed")
	require.Contains(t, exec(actors[0], "cat /workspace/output/calendar.csv").Stdout, "2027-03-01", "uninstall preserves existing artifacts")
	ids := map[string]bool{}
	for _, a := range actors {
		b, err := bindings.Get(a.ctx, sandbox.SessionSandboxKey{TenantID: a.tenant, SessionID: a.session})
		require.NoError(t, err)
		require.NotNil(t, b)
		require.False(t, ids[b.SandboxID])
		ids[b.SandboxID] = true
	}
	cancelCtx, cancel := context.WithCancel(actors[0].ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = actors[0].manager.SessionShellExecutor().ExecShellCommand(cancelCtx, actors[0].session, "sleep 20", sandbox.SessionWorkspaceRoot, 30*time.Second, nil)
	}()
	time.Sleep(300 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(8 * time.Second):
		t.Fatal("cancel did not finish")
	}
	require.Equal(t, "B", strings.TrimSpace(exec(actors[1], "cat /workspace/private-owner").Stdout))
	denied, err := actors[0].manager.SessionShellExecutor().ExecShellCommand(actors[0].ctx, actors[0].session, "touch /etc/acceptance-forbidden", sandbox.SessionWorkspaceRoot, 10*time.Second, nil)
	require.NoError(t, err)
	require.False(t, denied.IsSuccess(), "image root must be read-only")
	t.Log(fmt.Sprintf("validated %d isolated containers, both sample skill computations, artifacts, and cancellation", len(ids)))
}
