package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

const (
	defaultAgentpMCPName        = "agentp-mcp"
	defaultAgentpMCPTimeoutSec  = 60
	defaultAgentpPermTimeoutSec = 4
)

var agentpBuiltinConfigTime = time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)

// buildBuiltinAgentpMCPService constructs the env-configured virtual MCP service
// shared by both the built-in assistant and ordinary chats. Returns nil when
// AGENTP_MCP_URL is unset so deployments without agentp-mcp stay untouched.
func buildBuiltinAgentpMCPService(tenantID uint64) *types.MCPService {
	rawURL := strings.TrimSpace(os.Getenv("AGENTP_MCP_URL"))
	if rawURL == "" {
		return nil
	}
	name := strings.TrimSpace(os.Getenv("AGENTP_MCP_NAME"))
	if name == "" {
		name = defaultAgentpMCPName
	}
	transport := types.MCPTransportHTTPStreamable
	if strings.EqualFold(strings.TrimSpace(os.Getenv("AGENTP_MCP_TRANSPORT")), "sse") {
		transport = types.MCPTransportSSE
	}
	timeout := defaultAgentpMCPTimeoutSec
	if raw := strings.TrimSpace(os.Getenv("AGENTP_MCP_TIMEOUT_SEC")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 300 {
			timeout = n
		}
	}
	svcURL := rawURL
	return &types.MCPService{
		ID:            types.BuiltinAgentpMCPServiceID,
		TenantID:      tenantID,
		Name:          name,
		Description:   "SONO 科研团队监管、数据资产、模型进展与采集计划只读/受控查询服务（按当前用户权限鉴权）",
		UsageInstructions: "优先使用 page_context.host_snapshot 回答当前页面摘要问题；需要跨期统计、明细下钻、模型进展或受控操作时再发现并调用本服务工具。出现中文名称且缺 ID 时先调用 resolve_team_entities。",
		Enabled:       true,
		TransportType: transport,
		URL:           &svcURL,
		AdvancedConfig: &types.MCPAdvancedConfig{
			Timeout:    timeout,
			RetryCount: 1,
			RetryDelay: 1,
		},
		CreatedAt: agentpBuiltinConfigTime,
		UpdatedAt: agentpBuiltinConfigTime,
	}
}

// ResolveAgentpTeamMonitorAccess executes Plan B role gating against either
// AGENTP_PERMISSION_CHECK_URL (GET /team/monitor/permissions) or, when unset,
// the sibling /capabilities endpoint derived from AGENTP_MCP_URL (service-agentp 251c19a).
// Missing caller headers, invalid URL, timeout, or non-ok response all fail closed
// (non-admin: only the 4 member read-only tools are exposed).
func ResolveAgentpTeamMonitorAccess(ctx context.Context) context.Context {
	mcpURL := strings.TrimSpace(os.Getenv("AGENTP_MCP_URL"))
	if mcpURL == "" {
		return ctx
	}
	checkURL := strings.TrimSpace(os.Getenv("AGENTP_PERMISSION_CHECK_URL"))
	if checkURL == "" {
		checkURL = deriveAgentpCapabilitiesURL(mcpURL)
	}
	if checkURL == "" {
		return types.WithAgentpTeamMonitorAdmin(ctx, false)
	}
	headers, ok := types.SumfenCallerHeadersFromContext(ctx)
	if !ok || headers.Token == "" {
		logger.Infof(ctx, "[agentp-builtin] permission check skipped (missing caller token, fail-closed): has_headers=%v", ok)
		return types.WithAgentpTeamMonitorAdmin(ctx, false)
	}
	allowed := fetchAgentpTeamMonitorPermission(ctx, checkURL, headers)
	return types.WithAgentpTeamMonitorAdmin(ctx, allowed)
}

func deriveAgentpCapabilitiesURL(mcpURL string) string {
	u, err := url.Parse(strings.TrimSpace(mcpURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	p := strings.TrimSuffix(u.Path, "/")
	if strings.HasSuffix(p, "/mcp") {
		p = strings.TrimSuffix(p, "/mcp") + "/capabilities"
	} else {
		p = p + "/capabilities"
	}
	u.Path = p
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func fetchAgentpTeamMonitorPermission(ctx context.Context, checkURL string, headers types.SumfenCallerHeaders) bool {
	reqCtx, cancel := context.WithTimeout(ctx, defaultAgentpPermTimeoutSec*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, checkURL, nil)
	if err != nil {
		return false
	}
	for k, v := range headers.HeaderMap() {
		req.Header.Set(k, v)
	}
	cfg := secutils.DefaultSSRFSafeHTTPClientConfig()
	cfg.SameOriginRedirectsOnly = true
	cfg.Timeout = defaultAgentpPermTimeoutSec * time.Second
	resp, err := secutils.NewSSRFSafeHTTPClient(cfg).Do(req)
	if err != nil {
		logger.Warnf(ctx, "[agentp-builtin] permission check failed (fail-closed): %v", err)
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		logger.Warnf(ctx, "[agentp-builtin] permission check non-200 (fail-closed): url=%s status=%d", checkURL, resp.StatusCode)
		return false
	}
	// Supports both service-agentp envelopes (commit 251c19a):
	// 1) GET /capabilities:             {"ok": true, "data": {"can_manage_team": bool, ...}}
	// 2) GET /team/monitor/permissions: {"code": 1, "data": {"can_manage_team": bool, ...}}
	var payload struct {
		OK   *bool `json:"ok"`
		Code *int  `json:"code"`
		Data *struct {
			CanManageTeam      *bool `json:"can_manage_team"`
			HasTeamMonitorMenu *bool `json:"has_team_monitor_menu"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil || payload.Data == nil {
		logger.Warnf(ctx, "[agentp-builtin] permission check invalid payload (fail-closed): url=%s err=%v has_data=%v", checkURL, err, payload.Data != nil)
		return false
	}
	if payload.OK != nil {
		if !*payload.OK {
			logger.Warnf(ctx, "[agentp-builtin] permission check ok=false (fail-closed): url=%s", checkURL)
			return false
		}
	} else if payload.Code != nil {
		if *payload.Code != 1 {
			logger.Warnf(ctx, "[agentp-builtin] permission check code!=1 (fail-closed): url=%s code=%d", checkURL, *payload.Code)
			return false
		}
	} else {
		logger.Warnf(ctx, "[agentp-builtin] permission check missing envelope status (fail-closed): url=%s", checkURL)
		return false
	}
	allowed := payload.Data.CanManageTeam != nil && *payload.Data.CanManageTeam
	logger.Infof(ctx, "[agentp-builtin] permission check ok: url=%s can_manage_team=%v", checkURL, allowed)
	return allowed
}

// wrapAgentpMCPLookup handles virtual built-in agentp-mcp lookups without DB I/O.
func wrapAgentpMCPLookup(tenantID uint64, base tools.MCPServiceLookup) tools.MCPServiceLookup {
	return func(ctx context.Context, tid uint64, id string) (*types.MCPService, error) {
		if id == types.BuiltinAgentpMCPServiceID {
			if tid == 0 {
				tid = tenantID
			}
			svc := buildBuiltinAgentpMCPService(tid)
			if svc == nil {
				return nil, nil
			}
			return svc, nil
		}
		if base == nil {
			return nil, nil
		}
		return base(ctx, tid, id)
	}
}

// wrapAgentpMCPMetadata skips DB metadata reads/writes for the virtual built-in service.
func wrapAgentpMCPMetadata(base *tools.MCPMetadataIO) *tools.MCPMetadataIO {
	return &tools.MCPMetadataIO{
		Get: func(ctx context.Context, tenantID uint64, serviceID string) (*types.MCPMetadata, error) {
			if serviceID == types.BuiltinAgentpMCPServiceID || base == nil || base.Get == nil {
				return nil, nil
			}
			return base.Get(ctx, tenantID, serviceID)
		},
		Put: func(ctx context.Context, tenantID uint64, serviceID string, defs []*types.MCPTool, instructions string) error {
			if serviceID == types.BuiltinAgentpMCPServiceID || base == nil || base.Put == nil {
				return nil
			}
			return base.Put(ctx, tenantID, serviceID, defs, instructions)
		},
	}
}

// resolveMCPMetadataIO safely unwraps MCPMetadataService even when absent.
func resolveMCPMetadataIO(svc interfaces.MCPServiceService) *tools.MCPMetadataIO {
	if meta, ok := svc.(interfaces.MCPMetadataService); ok {
		return wrapAgentpMCPMetadata(&tools.MCPMetadataIO{
			Get: meta.GetMCPMetadata,
			Put: meta.PersistMCPMetadata,
		})
	}
	return wrapAgentpMCPMetadata(nil)
}

// agentpBuiltinSkillInstructions returns the 2 instruction-only research team
// skills injected into both the assistant and ordinary chats for authorized
// team-monitor admins (Plan B). Legacy custom_skills/ is intentionally unused.
func agentpBuiltinSkillInstructions(ctx context.Context) string {
	if strings.TrimSpace(os.Getenv("AGENTP_MCP_URL")) == "" {
		return ""
	}
	if !types.IsAgentpTeamMonitorAdmin(ctx) {
		return ""
	}
	return strings.TrimSpace(`
## 内置科研团队技能指引（仅限具备团队监管权限的管理员）

1. **优先读取当前页快照**：若 <page_context> 已包含 <host_snapshot> 且信息足以回答，直接基于快照作答，不重复调用同一接口。
2. **Skill: research-team-summary（阶段成果 / PPT 提纲 / 论文材料与方法）**
   - 固定总览优先调用 get_team_stage_summary / get_team_badges / get_team_activity_series / get_plot_coverage_matrix / get_team_shares_summary。
   - 自定义分组或图表使用 aggregate_team_data（format="chart_series"）；农学实测数值统计使用 aggregate_observation_records；两期或快照对比使用 compare_team_periods。
   - 严禁编造样本量、精度或日期，缺失值明确标注「暂缺数据」；文末单列待补齐/待复核清单；统计纳入 model_output 与 toolbox，排除个人对话产物。
   - 若需保存正式阶段节点，须先复述标题、时间范围、统计范围与里程碑标记，获用户确认后再调用 create_stage_summary。
3. **Skill: research-team-progress（执行进度 / 缺陷分布 / 受控跟进）**
   - 出现人名、地块名、模型名且缺少 ID 时，先调用 resolve_team_entities（可传 include_filter_schema=true）。
   - 按需查询 get_plan_progress_summary / list_team_plans / list_member_activities / get_team_data_summary / list_team_models。
   - 写操作两步闭环：send_plan_reminder 须先 dry_run=true 预览，获确认后再传 dry_run=false 与 request_key；review_data_quality 须先调 get_data_asset_detail 核对最新 asset_version 与异常项，获确认后再写入；不绕过 24 小时节流。
4. **诚实表达缺失与降级**：若 on_time_rate、ab_pass_rate 为 null，或 meta.data_source 为本地兜底（stale=true），须如实说明，绝不补零猜测。
`)
}
