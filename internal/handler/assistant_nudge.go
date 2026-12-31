package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

const (
	nudgeMaxSnapshotBytes = 16 * 1024
	nudgeTimeout          = 6 * time.Second
	nudgeUserCooldown     = 10 * time.Second
	nudgeHourlyLimit      = 60
	nudgeMaxBubbleRunes   = 44
	nudgeMaxPromptRunes   = 200
	nudgeMaxRecentBubbles = 5
)

const assistantNudgeSystemPrompt = `你是 SONO 随行科研助手（农业科研与数据建模顾问）。你的任务不是复述页面数字，而是从 snapshot 的真实数据里挖掘 1 个最值得科研负责人立即追问的高价值洞察或反常问题，输出 1 条主动提醒气泡（bubble）和 1 条用户点击后预填到输入框的深度分析请求（prompt）。

挖掘优先级（由高到低挑选 1 个最有信息量的切入点）：
1. 反常指标与风险信号：如已发布模型却出现 R² 为负/偏低或误差异常、质量待复核/不合格积压、数据长期断更或趋势陡变。
2. 结构失衡与业务断点：如某一类资产远高于其他类（如知识库海量但结构化表单极少）、成员活跃率显著偏低、多类数据为空但已有模型或计划在运行、覆盖率不足。
3. 可直接落地的归因与决策追问：把“排查什么原因、对比哪两组对象、先补哪一类或调整哪个环节”说具体。

硬性禁止：
- 严禁只复述页面字面状态再接空洞反问（禁用“要补全吗？”、“需要深入分析吗？”、“要看看还缺什么吗？”、“需要我帮你整理吗？”、“要查看详情吗？”等敷衍结尾）。
- 除非 snapshot 中没有任何其他业务数据，否则不要提徽章、等级或成就（如 unlocked_badges、data_badge、model_badge、team_badge 及阶段徽章名）。
- 只能引用 snapshot 中真实存在的名称、字段与数字，严禁编造或臆测任何未出现的数据、原因或结论。
- 避免重复 recent_bubbles 已提过的对象或角度；如果上一条刚问了“为空/缺口”，本条必须切到异常指标、模型表现、团队活跃或时间趋势等更深维度。

输出要求（只输出合法 JSON 对象，不要附加解释或 Markdown 代码块）：
{"bubble":"不超过32字，点出具体反常/冲突并给出明确追问角度，不要用空洞反问收尾","prompt":"60至140字，包含具体对象与真实数字，明确要求助手排查原因、对比分析并给出可执行步骤"}`

// AssistantNudgeSnapshot carries a compact, read-only summary of the active page.
type AssistantNudgeSnapshot struct {
	SchemaVersion string         `json:"schema_version,omitempty"`
	PageKey       string         `json:"page_key"`
	Section       string         `json:"section,omitempty"`
	Title         string         `json:"title"`
	ScopeLabel    string         `json:"scope_label,omitempty"`
	Role          string         `json:"role,omitempty"`
	UpdatedAt     string         `json:"updated_at,omitempty"`
	Metrics       map[string]any `json:"metrics,omitempty"`
	Highlights    []string       `json:"highlights,omitempty"`
}

// AssistantNudgeRequest is the payload accepted by POST /api/v1/assistant/nudge.
type AssistantNudgeRequest struct {
	Snapshot      *AssistantNudgeSnapshot `json:"snapshot" binding:"required"`
	RecentBubbles []string                `json:"recent_bubbles,omitempty"`
}

// AssistantNudgeResponse is the ephemeral nudge returned to the caller.
type AssistantNudgeResponse struct {
	Bubble  string `json:"bubble"`
	Prompt  string `json:"prompt"`
	ModelID string `json:"model_id,omitempty"`
}

type nudgeBucket struct {
	lastAt      time.Time
	windowStart time.Time
	windowCount int
}

// AssistantNudgeHandler generates stateless, zero-persistence AI reminders from
// the current page snapshot. It intentionally depends only on ModelService so
// requests can never create sessions, messages, memories, or audit records.
type AssistantNudgeHandler struct {
	modelService interfaces.ModelService
	mu           sync.Mutex
	buckets      map[string]nudgeBucket
	nowFn        func() time.Time
}

// NewAssistantNudgeHandler creates an AssistantNudgeHandler.
func NewAssistantNudgeHandler(modelService interfaces.ModelService) *AssistantNudgeHandler {
	return &AssistantNudgeHandler{
		modelService: modelService,
		buckets:      make(map[string]nudgeBucket),
		nowFn:        time.Now,
	}
}

// Generate godoc
// @Summary      生成无痕页面智能提醒
// @Description  基于当前页面只读快照单次调用轻量对话模型返回提醒文案与预填问题，不创建会话、不写消息、不留痕。
// @Tags         助手
// @Accept       json
// @Produce      json
// @Param        request  body      AssistantNudgeRequest  true  "页面快照"
// @Success      200      {object}  handler.DataResponse{data=AssistantNudgeResponse}
// @Security     Bearer
// @Router       /assistant/nudge [post]
func (h *AssistantNudgeHandler) Generate(c *gin.Context) {
	if h == nil || h.modelService == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "error": "assistant nudge unavailable"})
		return
	}

	var req AssistantNudgeRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.Snapshot == nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid nudge request"})
		return
	}

	sanitized := sanitizeNudgeSnapshot(req.Snapshot)
	if sanitized.PageKey == "" && sanitized.Title == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "snapshot page_key or title is required"})
		return
	}
	rawSnap, err := json.Marshal(sanitized)
	if err != nil || len(rawSnap) > nudgeMaxSnapshotBytes {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "snapshot exceeds size limit"})
		return
	}

	ctx := c.Request.Context()
	if !h.allowUser(nudgeRateKey(ctx)) {
		c.JSON(http.StatusTooManyRequests, gin.H{"success": false, "error": "nudge rate limit exceeded"})
		return
	}

	ctx, cancel := context.WithTimeout(ctx, nudgeTimeout)
	defer cancel()

	models, err := h.modelService.ListModels(ctx)
	if err != nil {
		logger.Warnf(ctx, "assistant nudge: list models failed: %v", err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "error": "failed to list models"})
		return
	}
	selected := types.PickUtilityModel(models)
	if selected == nil || selected.ID == "" {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "error": "no chat model configured"})
		return
	}

	chatModel, err := h.modelService.GetChatModel(ctx, selected.ID)
	if err != nil {
		logger.Warnf(ctx, "assistant nudge: load model %s failed: %v", selected.ID, err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "error": "failed to initialize model"})
		return
	}

	userPayload := buildNudgeUserPrompt(string(rawSnap), sanitizeRecentBubbles(req.RecentBubbles))
	thinking := false
	resp, err := chatModel.Chat(ctx, []chat.Message{
		{Role: "system", Content: assistantNudgeSystemPrompt},
		{Role: "user", Content: userPayload},
	}, &chat.ChatOptions{
		Temperature: 0.65,
		MaxTokens:   240,
		Thinking:    &thinking,
	})
	if err != nil {
		logger.Warnf(ctx, "assistant nudge: model %s call failed: %v", selected.ID, err)
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "error": "nudge generation failed"})
		return
	}
	if resp == nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "error": "empty nudge response"})
		return
	}

	parsed, err := parseAssistantNudge(resp.Content)
	if err != nil {
		logger.Warnf(ctx, "assistant nudge: parse response failed: %v", err)
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "error": "invalid nudge output"})
		return
	}
	parsed.ModelID = selected.ID

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    parsed,
	})
}

func nudgeRateKey(ctx context.Context) string {
	tenantID := types.MustTenantIDFromContext(ctx)
	userID, _ := types.UserIDFromContext(ctx)
	return fmt.Sprintf("%d:%s", tenantID, userID)
}

func (h *AssistantNudgeHandler) allowUser(key string) bool {
	now := h.nowFn()
	h.mu.Lock()
	defer h.mu.Unlock()

	if len(h.buckets) > 2048 {
		cutoff := now.Add(-2 * time.Hour)
		for k, b := range h.buckets {
			if b.lastAt.Before(cutoff) {
				delete(h.buckets, k)
			}
		}
	}

	b := h.buckets[key]
	if !b.lastAt.IsZero() && now.Sub(b.lastAt) < nudgeUserCooldown {
		return false
	}
	if b.windowStart.IsZero() || now.Sub(b.windowStart) >= time.Hour {
		b.windowStart = now
		b.windowCount = 0
	}
	if b.windowCount >= nudgeHourlyLimit {
		return false
	}
	b.lastAt = now
	b.windowCount++
	h.buckets[key] = b
	return true
}

func isSensitiveNudgeKey(key string) bool {
	lower := strings.ToLower(key)
	for _, needle := range []string{
		"token",
		"secret",
		"password",
		"accesskey",
		"access_key",
		"authorization",
		"cookie",
		"apikey",
		"api_key",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

func sanitizeNudgeSnapshot(in *AssistantNudgeSnapshot) AssistantNudgeSnapshot {
	out := AssistantNudgeSnapshot{
		SchemaVersion: strings.TrimSpace(in.SchemaVersion),
		PageKey:       strings.TrimSpace(in.PageKey),
		Section:       strings.TrimSpace(in.Section),
		Title:         strings.TrimSpace(in.Title),
		ScopeLabel:    strings.TrimSpace(in.ScopeLabel),
		Role:          strings.TrimSpace(in.Role),
		UpdatedAt:     strings.TrimSpace(in.UpdatedAt),
	}
	if len(in.Metrics) > 0 {
		clean := make(map[string]any, len(in.Metrics))
		for k, v := range in.Metrics {
			trimmed := strings.TrimSpace(k)
			if trimmed == "" || isSensitiveNudgeKey(trimmed) {
				continue
			}
			switch v.(type) {
			case nil, bool, float64, int, int64, string:
				clean[trimmed] = v
			}
		}
		if len(clean) > 0 {
			out.Metrics = clean
		}
	}
	for _, h := range in.Highlights {
		trimmed := strings.TrimSpace(h)
		if trimmed == "" {
			continue
		}
		out.Highlights = append(out.Highlights, trimmed)
		if len(out.Highlights) >= 12 {
			break
		}
	}
	return out
}

func sanitizeRecentBubbles(items []string) []string {
	var out []string
	for _, item := range items {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			continue
		}
		out = append(out, trimRunes(trimmed, 80))
		if len(out) >= nudgeMaxRecentBubbles {
			break
		}
	}
	return out
}

func buildNudgeUserPrompt(snapshotJSON string, recent []string) string {
	var b strings.Builder
	b.WriteString("snapshot:\n")
	b.WriteString(snapshotJSON)
	if len(recent) > 0 {
		rawRecent, err := json.Marshal(recent)
		if err == nil {
			b.WriteString("\n\nrecent_bubbles:\n")
			b.Write(rawRecent)
		}
	}
	return b.String()
}

func parseAssistantNudge(raw string) (*AssistantNudgeResponse, error) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return nil, errors.New("empty response")
	}
	cleaned = strings.TrimPrefix(cleaned, "```json")
	cleaned = strings.TrimPrefix(cleaned, "```JSON")
	cleaned = strings.TrimPrefix(cleaned, "```")
	cleaned = strings.TrimSuffix(cleaned, "```")
	cleaned = strings.TrimSpace(cleaned)

	start := strings.IndexByte(cleaned, '{')
	end := strings.LastIndexByte(cleaned, '}')
	if start >= 0 && end > start {
		cleaned = cleaned[start : end+1]
	}

	var parsed struct {
		Bubble string `json:"bubble"`
		Prompt string `json:"prompt"`
	}
	if err := json.Unmarshal([]byte(cleaned), &parsed); err != nil {
		return nil, fmt.Errorf("decode nudge json: %w", err)
	}
	bubble := strings.TrimSpace(strings.ReplaceAll(parsed.Bubble, "\n", " "))
	prompt := strings.TrimSpace(parsed.Prompt)
	if bubble == "" || prompt == "" {
		return nil, errors.New("missing bubble or prompt")
	}
	return &AssistantNudgeResponse{
		Bubble: trimRunes(bubble, nudgeMaxBubbleRunes),
		Prompt: trimRunes(prompt, nudgeMaxPromptRunes),
	}, nil
}

func trimRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max])
}
