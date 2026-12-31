package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

type stubNudgeChat struct {
	id        string
	reply     string
	err       error
	lastMsgs  []chat.Message
	lastOpts  *chat.ChatOptions
	callCount int
}

func (c *stubNudgeChat) Chat(_ context.Context, msgs []chat.Message, opts *chat.ChatOptions) (*types.ChatResponse, error) {
	c.callCount++
	c.lastMsgs = msgs
	c.lastOpts = opts
	if c.err != nil {
		return nil, c.err
	}
	return &types.ChatResponse{Content: c.reply}, nil
}

func (c *stubNudgeChat) ChatStream(context.Context, []chat.Message, *chat.ChatOptions) (<-chan types.StreamResponse, error) {
	return nil, nil
}

func (c *stubNudgeChat) GetModelName() string { return c.id }
func (c *stubNudgeChat) GetModelID() string   { return c.id }

type stubNudgeModelService struct {
	interfaces.ModelService
	models []*types.Model
	chats  map[string]*stubNudgeChat
}

func (s *stubNudgeModelService) ListModels(context.Context) ([]*types.Model, error) {
	return s.models, nil
}

func (s *stubNudgeModelService) GetChatModel(_ context.Context, id string) (chat.Chat, error) {
	return s.chats[id], nil
}

func newNudgeRequestContext(t *testing.T, body any, userID string) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/nudge", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	ctx := context.WithValue(req.Context(), types.TenantIDContextKey, uint64(42))
	ctx = context.WithValue(ctx, types.UserIDContextKey, userID)
	c.Request = req.WithContext(ctx)
	return c, rec
}

func TestAssistantNudgePrefersUtilityModelAndStripsSecrets(t *testing.T) {
	utilityChat := &stubNudgeChat{
		id:    "m-util",
		reply: "```json\n{\"bubble\":\"有3份数据待复核，要现在按优先级梳理吗？\",\"prompt\":\"请帮我按优先级梳理当前待复核的3份数据。\"}\n```",
	}
	defaultChat := &stubNudgeChat{id: "m-default", reply: `{"bubble":"fallback","prompt":"fallback"}`}

	h := NewAssistantNudgeHandler(&stubNudgeModelService{
		models: []*types.Model{
			{ID: "m-default", Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive, IsDefault: true},
			{ID: "m-util", Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive, DefaultFor: []string{"Utility"}},
		},
		chats: map[string]*stubNudgeChat{"m-util": utilityChat, "m-default": defaultChat},
	})

	c, rec := newNudgeRequestContext(t, map[string]any{
		"snapshot": map[string]any{
			"page_key": "team-monitor",
			"title":    "团队监管",
			"metrics": map[string]any{
				"total_assets":   40,
				"pending_review": 3,
				"api_key":        "SHOULD_NOT_LEAK",
				"user_token":     "SECRET_TOKEN",
			},
		},
		"recent_bubbles": []string{"旧提示"},
	}, "u-1")

	h.Generate(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", rec.Code, rec.Body.String())
	}
	if utilityChat.callCount != 1 || defaultChat.callCount != 0 {
		t.Fatalf("utility calls=%d default calls=%d, want 1 and 0", utilityChat.callCount, defaultChat.callCount)
	}
	if utilityChat.lastOpts == nil || utilityChat.lastOpts.Thinking == nil || *utilityChat.lastOpts.Thinking {
		t.Fatalf("expected Thinking=false, got %#v", utilityChat.lastOpts)
	}
	if utilityChat.lastOpts.MaxTokens <= 0 {
		t.Fatalf("expected positive MaxTokens, got %d", utilityChat.lastOpts.MaxTokens)
	}
	sent := utilityChat.lastMsgs[1].Content
	if strings.Contains(sent, "SHOULD_NOT_LEAK") || strings.Contains(sent, "SECRET_TOKEN") {
		t.Fatalf("sensitive keys leaked into model prompt: %s", sent)
	}
	if !strings.Contains(rec.Body.String(), "m-util") || !strings.Contains(rec.Body.String(), "有3份数据待复核") {
		t.Fatalf("unexpected response body: %s", rec.Body.String())
	}
}

func TestAssistantNudgeRateLimitAndNoModel(t *testing.T) {
	now := time.Date(2026, 12, 31, 15, 0, 0, 0, time.UTC)
	chatStub := &stubNudgeChat{id: "m-1", reply: `{"bubble":"要查看新增数据吗？","prompt":"请汇总近30天新增数据。"}`}
	h := NewAssistantNudgeHandler(&stubNudgeModelService{
		models: []*types.Model{{ID: "m-1", Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive, IsDefault: true}},
		chats:  map[string]*stubNudgeChat{"m-1": chatStub},
	})
	h.nowFn = func() time.Time { return now }

	body := map[string]any{"snapshot": map[string]any{"page_key": "workbench", "title": "工作台"}}
	c1, rec1 := newNudgeRequestContext(t, body, "u-1")
	h.Generate(c1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("first status = %d, want 200", rec1.Code)
	}

	c2, rec2 := newNudgeRequestContext(t, body, "u-1")
	h.Generate(c2)
	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("second status = %d, want 429", rec2.Code)
	}

	c3, rec3 := newNudgeRequestContext(t, body, "u-2")
	h.Generate(c3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("different user status = %d, want 200", rec3.Code)
	}

	empty := NewAssistantNudgeHandler(&stubNudgeModelService{})
	c4, rec4 := newNudgeRequestContext(t, body, "u-3")
	empty.Generate(c4)
	if rec4.Code != http.StatusServiceUnavailable {
		t.Fatalf("no model status = %d, want 503", rec4.Code)
	}
}
