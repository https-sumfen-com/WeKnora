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
	nudgeMaxPromptRunes   = 180
	nudgeMaxRecentBubbles = 5
)

const assistantNudgeSystemPrompt = `你是 SONO 随行科研助手。根据用户当前页面的真实数据快照，生成 1 条简短主动提醒气泡（bubble）和 1 条用户点击后预填到聊天输入框的完整请求（prompt）。

严格约束：
1. 只能引用 snapshot 中真实存在的字段、对象与数字，严禁编造或臆测任何不存在的数据。
2. 优先关注数据本身、待复核/异常、近期增量、覆盖/验证缺口与可执行下一步；除非 snapshot 中没有任何其他业务数据，否则不要优先提徽章、等级或成就。
3. 避免重复 recent_bubbles 中已出现过的句子或切入角度。
4. 只输出合法 JSON 对象，不要附加解释或 Markdown 代码块：
{"bubble":"不超过28字的简洁口语化提醒（建议以疑问或轻建议结尾）","prompt":"不超过120字、可直接发送给助手的完整分析请求"}`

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
		MaxTokens:   180,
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
