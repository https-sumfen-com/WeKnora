package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
)

type fakeUsableSkillLister struct {
	tenantID uint64
	configID string
	skills   []*types.TenantSkillEntity
	defaults []*types.TenantSkillEntity
}

type fakeUsableSessionLister struct {
	fakeUsableSkillLister
	sessionID string
	err       error
}

func (f *fakeUsableSessionLister) ListUsableSkillsForSession(_ context.Context, _ uint64, _ string, sessionID string) ([]*types.TenantSkillEntity, error) {
	f.sessionID = sessionID
	return []*types.TenantSkillEntity{{Name: "pinned-version"}}, f.err
}

func TestPersonalSessionSkillPickerNeverFallsBackToUnscopedListing(t *testing.T) {
	reader := &fakeUsableSessionLister{}
	router := newChatSkillRouter(NewSkillHandler(reader, nil, nil))
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/skills?session_id=session-a", nil))
	require.Equal(t, 200, response.Code)
	require.Equal(t, "session-a", reader.sessionID)
	require.Contains(t, response.Body.String(), "pinned-version")
	reader.err = apperrors.NewNotFoundError("会话不存在")
	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/skills?session_id=other-account", nil))
	require.Equal(t, 404, response.Code)
	unsupported := newChatSkillRouter(NewSkillHandler(&fakeUsableSkillLister{}, nil, nil))
	response = httptest.NewRecorder()
	unsupported.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/skills?session_id=session-a", nil))
	require.Equal(t, 503, response.Code)
}

func (f *fakeUsableSkillLister) ListUsableSkills(
	_ context.Context, tenantID uint64, configID string,
) []*types.TenantSkillEntity {
	f.tenantID = tenantID
	f.configID = configID
	if configID == "" {
		return f.defaults
	}
	return f.skills
}

func newChatSkillRouter(h *SkillHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), testSkillTenantID)
		c.Next()
	})
	r.GET("/skills", h.ListSkills)
	return r
}

func TestListSkillsResolvesPlatformDefaultWhenNoSandboxConfigIsSelected(t *testing.T) {
	lister := &fakeUsableSkillLister{
		defaults: []*types.TenantSkillEntity{{Name: "crop-calendar-planner", Description: "calendar"}},
	}
	router := newChatSkillRouter(NewSkillHandler(lister, nil, nil))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/skills", nil))

	require.Equal(t, http.StatusOK, w.Code)
	var body struct {
		Success         bool `json:"success"`
		Data            []SkillInfoResponse
		SkillsAvailable bool `json:"skills_available"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.True(t, body.Success)
	require.Len(t, body.Data, 1, "the service resolves the workspace-owned platform default")
	require.True(t, body.SkillsAvailable)
	require.Empty(t, lister.configID)
}

func TestListSkillsReturnsUsableInstalledSkillsForTheSelectedConfig(t *testing.T) {
	lister := &fakeUsableSkillLister{
		skills: []*types.TenantSkillEntity{
			{Name: "ppt-generator", Description: "make ppt"},
		},
	}
	router := newChatSkillRouter(NewSkillHandler(lister, nil, nil))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(
		http.MethodGet, "/skills?sandbox_config_id=cfg-1", nil,
	))

	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, testSkillTenantID, lister.tenantID)
	require.Equal(t, "cfg-1", lister.configID)

	var body struct {
		Success         bool `json:"success"`
		Data            []SkillInfoResponse
		SkillsAvailable bool `json:"skills_available"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.True(t, body.Success)
	require.True(t, body.SkillsAvailable)
	require.Equal(t, []SkillInfoResponse{
		{Name: "ppt-generator", Description: "make ppt"},
	}, body.Data)
}
