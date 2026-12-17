package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func personalMarketplaceTestHandler(t *testing.T) (*PersonalMarketplaceHandler, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.PersonalMarketplaceInstall{}, &types.MCPService{}))
	h := NewPersonalMarketplaceHandler(db, nil)
	h.market = NewCustomMarketplaceHandler("../../marketplace")
	return h, db
}

func personalMarketplaceRequest(h *PersonalMarketplaceHandler, owner, method, path, body string) *httptest.ResponseRecorder {
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.GET("/personal", h.List)
	r.POST("/personal/:kind/:id", h.Install)
	r.DELETE("/personal/:kind/:id", h.Uninstall)
	r.GET("/personal/:kind/:id/definition", h.InstructionDefinition)
	r.GET("/tasks/:task_id", h.BundleTask)
	r.POST("/tasks/:task_id/cancel", h.CancelBundleTask)
	r.POST("/tasks/:task_id/retry", h.RetryBundleTask)
	r.GET("/versions/:version_id/files", h.BundleFiles)
	r.GET("/versions/:version_id/file", h.BundleFile)
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	if owner != "" {
		ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: owner})
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	r.ServeHTTP(response, req)
	return response
}

func TestPersonalMarketplaceMemberInstallAndAccountIsolation(t *testing.T) {
	h, db := personalMarketplaceTestHandler(t)
	path := "/personal/skill/crop-calendar-planner"
	response := personalMarketplaceRequest(h, "a", http.MethodPost, path, `{}`)
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	response = personalMarketplaceRequest(h, "a", http.MethodPost, path, `{}`)
	require.Equal(t, http.StatusOK, response.Code, "repeated install must be idempotent")
	response = personalMarketplaceRequest(h, "b", http.MethodGet, "/personal?kind=skill", "")
	require.JSONEq(t, `{"success":true,"data":[]}`, response.Body.String())
	response = personalMarketplaceRequest(h, "b", http.MethodDelete, path, "")
	require.Equal(t, http.StatusNotFound, response.Code)
	rows, err := repository.NewPersonalMarketplaceRepository(db).List(types.WithPrincipal(context.Background(), types.Principal{Type: types.PrincipalWebUser, ID: "a"}), "skill")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	response = personalMarketplaceRequest(h, "a", http.MethodDelete, path, "")
	require.Equal(t, http.StatusOK, response.Code)
	response = personalMarketplaceRequest(h, "a", http.MethodGet, "/personal?kind=skill", "")
	require.JSONEq(t, `{"success":true,"data":[]}`, response.Body.String())
}

func TestPersonalMarketplaceRejectsUntrustedIdentityAndConfiguration(t *testing.T) {
	h, _ := personalMarketplaceTestHandler(t)
	response := personalMarketplaceRequest(h, "", http.MethodPost, "/personal/skill/crop-calendar-planner", `{}`)
	require.Equal(t, http.StatusForbidden, response.Code)
	response = personalMarketplaceRequest(h, "a", http.MethodPost, "/personal/skill/crop-calendar-planner", `{"owner_user_id":"b"}`)
	require.Equal(t, http.StatusBadRequest, response.Code)
	response = personalMarketplaceRequest(h, "a", http.MethodPost, "/personal/mcp/not-published", `{"inputs":{"owner_user_id":"b"}}`)
	require.Equal(t, http.StatusBadRequest, response.Code)
	response = personalMarketplaceRequest(h, "a", http.MethodPost, "/personal/skill/crop-calendar-planner", `{} {"owner_user_id":"b"}`)
	require.Equal(t, http.StatusBadRequest, response.Code)
}

func TestPersonalMarketplaceRejectsCustomSourcesEvenWhenAlreadyInstalled(t *testing.T) {
	h, _ := personalMarketplaceTestHandler(t)
	path := "/personal/skill/crop-calendar-planner"
	response := personalMarketplaceRequest(h, "a", http.MethodPost, path, `{}`)
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	for _, body := range []string{
		`{"bundle_url":"https://untrusted.example/skill.zip"}`,
		`{"archive_base64":"user-provided"}`,
		`{"owner_user_id":"b"}`,
		`{"sandbox_config_ids":["shared"]}`,
		`{"inputs":{"bundle_url":"https://untrusted.example/skill.zip"}}`,
		`{} {"archive_base64":"user-provided"}`,
	} {
		response = personalMarketplaceRequest(h, "a", http.MethodPost, path, body)
		require.Equal(t, http.StatusBadRequest, response.Code, body)
	}
	response = personalMarketplaceRequest(h, "a", http.MethodPost, path, `{}`)
	require.Equal(t, http.StatusOK, response.Code, "valid repeated installs remain idempotent")
}

func TestPersonalMarketplaceRejectsUnsupportedOrUnsafeConnectorsWithoutPartialWrites(t *testing.T) {
	h, db := personalMarketplaceTestHandler(t)
	utils.SetSSRFWhitelistFromRaw("8.8.8.8")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	t.Setenv("SYSTEM_AES_KEY", "")
	response := personalMarketplaceRequest(h, "a", http.MethodPost, "/personal/mcp/xag-open-agri-mcp",
		`{"inputs":{"url":"https://8.8.8.8/mcp","auth_config.token":"test-only"}}`)
	require.Equal(t, http.StatusBadRequest, response.Code)
	require.Contains(t, response.Body.String(), "加密")
	t.Setenv("SYSTEM_AES_KEY", "12345678901234567890123456789012")
	response = personalMarketplaceRequest(h, "a", http.MethodPost, "/personal/mcp/xag-open-agri-mcp",
		`{"inputs":{"url":"http://127.0.0.1/mcp","auth_config.token":"test-only"}}`)
	require.Equal(t, http.StatusBadRequest, response.Code)
	response = personalMarketplaceRequest(h, "a", http.MethodPost, "/personal/mcp/open-meteo-agri-mcp", `{}`)
	require.Equal(t, http.StatusBadRequest, response.Code)
	require.Contains(t, response.Body.String(), "stdio")
	var count int64
	require.NoError(t, db.Model(&types.PersonalMarketplaceInstall{}).Count(&count).Error)
	require.Zero(t, count)
	require.NoError(t, db.Model(&types.MCPService{}).Count(&count).Error)
	require.Zero(t, count)
}

func TestPersonalMarketplacePublishedInstructionSkillsNeedNoSandboxMutation(t *testing.T) {
	h, _ := personalMarketplaceTestHandler(t)
	items, err := h.market.scanSkills()
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(items), 30)
	for _, item := range items {
		if item.HasScripts {
			continue
		}
		row := &types.PersonalMarketplaceInstall{MarketplaceID: item.ID}
		require.NoError(t, h.prepareSkill(row), item.ID)
		require.NotEmpty(t, row.Instructions)
		require.Len(t, row.ContentHash, 64)
	}
}

func TestPersonalMarketplaceConnectorInstallIsPrivateAndAtomic(t *testing.T) {
	h, db := personalMarketplaceTestHandler(t)
	// Deterministic validation without DNS or upstream calls in the offline SDK.
	utils.SetSSRFWhitelistFromRaw("8.8.8.8")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	// Template values are provided by the owner, never copied from another
	// user's connector; persistence must encrypt them without logging bodies.
	t.Setenv("SYSTEM_AES_KEY", "12345678901234567890123456789012")
	path := "/personal/mcp/xag-open-agri-mcp"
	response := personalMarketplaceRequest(h, "a", http.MethodPost, path, `{"inputs":{"url":"https://8.8.8.8/mcp","auth_config.token":"test-personal-secret"}}`)
	if response.Code != http.StatusCreated {
		t.Fatalf("install failed: %d %s", response.Code, response.Body.String())
	}
	var view struct {
		Data types.PersonalMarketplaceInstall `json:"data"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &view))
	var svc types.MCPService
	require.NoError(t, db.First(&svc, "id = ?", view.Data.MCPServiceID).Error)
	require.Equal(t, "a", svc.OwnerUserID)
	require.False(t, svc.IsBuiltin)
	var encrypted string
	require.NoError(t, db.Raw("SELECT auth_config FROM mcp_services WHERE id = ?", svc.ID).Scan(&encrypted).Error)
	require.NotContains(t, encrypted, "test-personal-secret")
	response = personalMarketplaceRequest(h, "b", http.MethodDelete, path, "")
	require.Equal(t, http.StatusNotFound, response.Code)
	require.NoError(t, db.First(&svc, "id = ?", view.Data.MCPServiceID).Error)
	response = personalMarketplaceRequest(h, "a", http.MethodDelete, path, "")
	require.Equal(t, http.StatusOK, response.Code)
	require.ErrorIs(t, db.First(&types.MCPService{}, "id = ?", view.Data.MCPServiceID).Error, gorm.ErrRecordNotFound)
}

func TestPersonalMarketplaceAgriResearchToolboxOneClickInstall(t *testing.T) {
	h, db := personalMarketplaceTestHandler(t)
	utils.SetSSRFWhitelistFromRaw("api.sumfen.com")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	// Non-secret auto_source identity header must succeed even without SYSTEM_AES_KEY.
	t.Setenv("SYSTEM_AES_KEY", "")

	// 1. Companion Skill installs cleanly in one click
	skillResp := personalMarketplaceRequest(h, "2748", http.MethodPost, "/personal/skill/agri-research-toolbox", `{}`)
	require.Equal(t, http.StatusCreated, skillResp.Code, skillResp.Body.String())

	// 2. MCP connector installs in one click using cached weknora_user.id passed in headers.X-Company-User-Id
	mcpResp := personalMarketplaceRequest(
		h, "2748", http.MethodPost, "/personal/mcp/agri-research-toolbox",
		`{"inputs":{"headers.X-Company-User-Id":"2748"}}`,
	)
	require.Equal(t, http.StatusCreated, mcpResp.Code, mcpResp.Body.String())
	var view struct {
		Data types.PersonalMarketplaceInstall `json:"data"`
	}
	require.NoError(t, json.Unmarshal(mcpResp.Body.Bytes(), &view))
	var svc types.MCPService
	require.NoError(t, db.First(&svc, "id = ?", view.Data.MCPServiceID).Error)
	require.NotNil(t, svc.URL)
	require.Equal(t, "https://api.sumfen.com/mlgrowth/mcp/", *svc.URL)
	require.Equal(t, types.MCPTransportHTTPStreamable, svc.TransportType)
	require.Equal(t, "2748", svc.Headers["X-Company-User-Id"])
	require.NotNil(t, svc.AdvancedConfig)
	require.Equal(t, 180, svc.AdvancedConfig.Timeout)

	// 3. Direct API call omitting inputs falls back to authenticated OwnerUserID cleanly
	fallbackResp := personalMarketplaceRequest(h, "user-fallback-99", http.MethodPost, "/personal/mcp/agri-research-toolbox", `{}`)
	require.Equal(t, http.StatusCreated, fallbackResp.Code, fallbackResp.Body.String())
	var fallbackView struct {
		Data types.PersonalMarketplaceInstall `json:"data"`
	}
	require.NoError(t, json.Unmarshal(fallbackResp.Body.Bytes(), &fallbackView))
	var fallbackSvc types.MCPService
	require.NoError(t, db.First(&fallbackSvc, "id = ?", fallbackView.Data.MCPServiceID).Error)
	require.Equal(t, "user-fallback-99", fallbackSvc.Headers["X-Company-User-Id"])
}
