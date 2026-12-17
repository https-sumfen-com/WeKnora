package handler

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/agent/skills"
	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/mcp"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// PersonalMarketplaceHandler never accepts provider credentials, target sandbox
// IDs or caller-supplied service definitions. Only published catalog IDs and
// their declared input fields enter this account-owned installation path.
type PersonalMarketplaceHandler struct {
	db       *gorm.DB
	installs *repository.PersonalMarketplaceRepository
	market   *CustomMarketplaceHandler
	manager  *mcp.MCPManager
}

func NewPersonalMarketplaceHandler(db *gorm.DB, manager *mcp.MCPManager) *PersonalMarketplaceHandler {
	return &PersonalMarketplaceHandler{db: db, installs: repository.NewPersonalMarketplaceRepository(db), market: NewCustomMarketplaceHandler(""), manager: manager}
}

func (h *PersonalMarketplaceHandler) authorize(c *gin.Context) (string, bool) {
	owner := types.PersonalMarketplaceUser(c.Request.Context())
	if owner == "" {
		_ = c.Error(apperrors.NewForbiddenError("个人市场安装需要登录个人账户"))
		return "", false
	}
	return owner, true
}

func (h *PersonalMarketplaceHandler) List(c *gin.Context) {
	if _, ok := h.authorize(c); !ok {
		return
	}
	rows, err := h.installs.List(c.Request.Context(), c.Query("kind"))
	if err != nil {
		_ = c.Error(apperrors.NewInternalServerError("无法读取个人安装记录"))
		return
	}
	if rows == nil {
		rows = []types.PersonalMarketplaceInstall{}
	}
	c.JSON(200, gin.H{"success": true, "data": rows})
}

func (h *PersonalMarketplaceHandler) Install(c *gin.Context) {
	owner, ok := h.authorize(c)
	if !ok {
		return
	}
	kind, id := c.Param("kind"), c.Param("id")
	if (kind != "skill" && kind != "mcp") || !marketplaceSafeIDRe.MatchString(id) {
		_ = c.Error(apperrors.NewBadRequestError("无效的市场资源"))
		return
	}
	if existing, err := h.installs.Get(c.Request.Context(), kind, id); err != nil {
		_ = c.Error(apperrors.NewInternalServerError("无法读取个人安装记录"))
		return
	} else if existing != nil {
		c.JSON(200, gin.H{"success": true, "data": existing})
		return
	}
	var request struct {
		Inputs map[string]string `json:"inputs"`
	}
	c.Request.Body = io.NopCloser(io.LimitReader(c.Request.Body, 64<<10))
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		_ = c.Error(apperrors.NewBadRequestError("安装参数无效"))
		return
	}
	if decoder.Decode(new(any)) != io.EOF {
		_ = c.Error(apperrors.NewBadRequestError("安装参数必须为单个 JSON 对象"))
		return
	}
	tenantID, _ := types.TenantIDFromContext(c.Request.Context())
	if tenantID == 0 {
		_ = c.Error(apperrors.NewForbiddenError("需要有效工作区"))
		return
	}
	now := time.Now()
	row := &types.PersonalMarketplaceInstall{ID: uuid.NewString(), OwnerUserID: owner,
		Kind: kind, MarketplaceID: id, TenantID: tenantID, CreatedAt: now, UpdatedAt: now}
	var connector *types.MCPService
	var err error
	if kind == "skill" {
		if len(request.Inputs) != 0 {
			_ = c.Error(apperrors.NewBadRequestError("该指令技能无需安装参数"))
			return
		}
		err = h.prepareSkill(row)
	} else {
		connector, err = h.prepareConnector(row, request.Inputs)
	}
	if err != nil {
		_ = c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	err = h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if connector != nil {
			if err := tx.Create(connector).Error; err != nil {
				return err
			}
		}
		return tx.Create(row).Error
	})
	if err != nil {
		// Concurrent identical clicks are idempotent. The failed transaction
		// cannot leave an unclaimed connector or a partial installation.
		if existing, lookupErr := h.installs.Get(c.Request.Context(), kind, id); lookupErr == nil && existing != nil {
			c.JSON(200, gin.H{"success": true, "data": existing})
			return
		}
		_ = c.Error(apperrors.NewInternalServerError("个人资源安装失败，未启用资源"))
		return
	}
	c.JSON(201, gin.H{"success": true, "data": row})
}

func (h *PersonalMarketplaceHandler) prepareSkill(row *types.PersonalMarketplaceInstall) error {
	items, err := h.market.scanSkills()
	if err != nil {
		return fmt.Errorf("技能市场暂不可用")
	}
	var item *MarketplaceSkillItem
	for i := range items {
		if items[i].ID == row.MarketplaceID {
			item = &items[i]
			break
		}
	}
	if item == nil {
		return fmt.Errorf("市场技能不存在")
	}
	if item.SourceKind != "dir" || item.HasScripts {
		return fmt.Errorf("该技能包含额外资源或脚本，需要平台提供审核后的运行环境")
	}
	dir := filepath.Join(h.market.resolveRootDir(), "skills", item.ID)
	files := listSkillDirBundleFiles(dir)
	for _, name := range files {
		if name != "SKILL.md" && name != "manifest.json" && name != "icon.svg" {
			return fmt.Errorf("该技能包含额外资源，需要平台审核运行环境")
		}
	}
	body, err := readPublishedMarketplaceFile(h.market.resolveRootDir(), filepath.Join("skills", item.ID, "SKILL.md"))
	if err != nil {
		return fmt.Errorf("无法读取市场技能")
	}
	parsed, err := skills.ParseSkillFile(string(body))
	if err != nil {
		return fmt.Errorf("技能说明无效")
	}
	row.Name, row.Description, row.Instructions, row.Version = parsed.Name, parsed.Description, parsed.Instructions, item.Version
	digest := sha256.Sum256(body)
	row.ContentHash = hex.EncodeToString(digest[:])
	return nil
}

func readPublishedMarketplaceFile(root, relative string) ([]byte, error) {
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	target, err := filepath.EvalSymlinks(filepath.Join(root, relative))
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("invalid marketplace path")
	}
	f, err := os.Open(target)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	body, err := io.ReadAll(io.LimitReader(f, (256<<10)+1))
	if len(body) > 256<<10 {
		return nil, fmt.Errorf("marketplace definition too large")
	}
	return body, err
}

func (h *PersonalMarketplaceHandler) prepareConnector(row *types.PersonalMarketplaceInstall, inputs map[string]string) (*types.MCPService, error) {
	items, err := h.market.scanMCP()
	if err != nil {
		return nil, fmt.Errorf("连接器市场暂不可用")
	}
	var item *MarketplaceMCPItem
	for i := range items {
		if items[i].ID == row.MarketplaceID {
			item = &items[i]
			break
		}
	}
	if item == nil {
		return nil, fmt.Errorf("市场连接器不存在")
	}
	if item.TransportType != "http-streamable" && item.TransportType != "sse" {
		return nil, fmt.Errorf("当前平台不支持 stdio 连接器；不会在应用主机运行启动命令")
	}
	effectiveInputs := make(map[string]string, len(inputs))
	for key, val := range inputs {
		effectiveInputs[key] = val
	}
	allowed := make(map[string]bool)
	autoNonSecretHeaders := make(map[string]bool)
	secret := false
	for _, field := range item.RequiredInputs {
		allowed[field.Key] = true
		if field.AutoSource == "weknora_user.id" && strings.TrimSpace(effectiveInputs[field.Key]) == "" {
			effectiveInputs[field.Key] = row.OwnerUserID
		}
		if field.AutoSource != "" && !field.Secret && strings.HasPrefix(field.Key, "headers.") {
			autoNonSecretHeaders[strings.TrimPrefix(field.Key, "headers.")] = true
		}
		if field.Required && strings.TrimSpace(effectiveInputs[field.Key]) == "" {
			return nil, fmt.Errorf("请填写必填项：%s", field.Label)
		}
		if field.Secret && effectiveInputs[field.Key] != "" {
			secret = true
		}
	}
	for key := range effectiveInputs {
		if !allowed[key] {
			return nil, fmt.Errorf("不支持的连接器参数")
		}
	}
	if secret && utils.GetAESKey() == nil {
		return nil, fmt.Errorf("平台未配置凭据加密，拒绝明文保存个人凭据")
	}
	payload := map[string]any{"url": item.URL, "transport_type": item.TransportType, "headers": item.Headers,
		"auth_config": item.AuthConfig, "advanced_config": item.AdvancedConfig}
	// Deep-copy the template; inputs may only replace declared configuration
	// fields, never service identity, owner, runtime or privilege flags.
	data, _ := json.Marshal(payload)
	templateDigest := sha256.Sum256(data)
	_ = json.Unmarshal(data, &payload)
	for key, value := range effectiveInputs {
		if strings.TrimSpace(value) == "" {
			continue
		}
		parts := strings.SplitN(key, ".", 2)
		if len(parts) == 1 {
			if key != "url" {
				return nil, fmt.Errorf("不支持的连接器参数")
			}
			payload[key] = value
			continue
		}
		if parts[0] != "headers" && parts[0] != "auth_config" {
			return nil, fmt.Errorf("不支持的连接器参数")
		}
		fields, _ := payload[parts[0]].(map[string]any)
		if fields == nil {
			fields = map[string]any{}
			payload[parts[0]] = fields
		}
		fields[parts[1]] = value
	}
	data, err = json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("连接器模板无效")
	}
	var svc types.MCPService
	if json.Unmarshal(data, &svc) != nil {
		return nil, fmt.Errorf("连接器模板无效")
	}
	svc.ID = uuid.NewString()
	svc.TenantID = row.TenantID
	svc.OwnerUserID = row.OwnerUserID
	svc.Name = item.Name + " [personal:" + row.ID[:8] + "]"
	svc.Description, svc.UsageInstructions, svc.Enabled = item.Description, item.UsageInstructions, true
	svc.CreatedAt, svc.UpdatedAt = row.CreatedAt, row.UpdatedAt
	if svc.AdvancedConfig == nil {
		svc.AdvancedConfig = types.GetDefaultAdvancedConfig()
	}
	if svc.URL == nil || strings.TrimSpace(*svc.URL) == "" {
		return nil, fmt.Errorf("连接器地址不能为空")
	}
	hasSensitiveHeaders := false
	for headerKey := range svc.Headers {
		if !autoNonSecretHeaders[headerKey] {
			hasSensitiveHeaders = true
			break
		}
	}
	if hasSensitiveHeaders || (svc.AuthConfig != nil && (svc.AuthConfig.APIKey != "" || svc.AuthConfig.Token != "" || svc.AuthConfig.ClientSecret != "" || len(svc.AuthConfig.CustomHeaders) > 0)) {
		if utils.GetAESKey() == nil {
			return nil, fmt.Errorf("平台未配置凭据加密，拒绝明文保存个人凭据")
		}
	}
	if mcp.ValidateServiceOutboundURLs(&svc) != nil {
		return nil, fmt.Errorf("连接器地址不符合平台网络安全策略")
	}
	row.Name, row.Description, row.MCPServiceID = item.Name, item.Description, svc.ID
	row.ContentHash = hex.EncodeToString(templateDigest[:])
	return &svc, nil
}

func (h *PersonalMarketplaceHandler) Uninstall(c *gin.Context) {
	owner, ok := h.authorize(c)
	if !ok {
		return
	}
	row, err := h.installs.Get(c.Request.Context(), c.Param("kind"), c.Param("id"))
	if err != nil {
		_ = c.Error(apperrors.NewInternalServerError("无法读取个人安装记录"))
		return
	}
	if row == nil {
		_ = c.Error(apperrors.NewNotFoundError("个人安装不存在"))
		return
	}
	err = h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if row.MCPServiceID != "" {
			if err := tx.Where("id = ? AND owner_user_id = ?", row.MCPServiceID, owner).Delete(&types.MCPService{}).Error; err != nil {
				return err
			}
		}
		return tx.Where("id = ? AND owner_user_id = ?", row.ID, owner).Delete(&types.PersonalMarketplaceInstall{}).Error
	})
	if err != nil {
		_ = c.Error(apperrors.NewInternalServerError("卸载失败，资源未变更"))
		return
	}
	if row.MCPServiceID != "" && h.manager != nil {
		_ = h.manager.CloseClient(row.MCPServiceID)
	}
	c.JSON(200, gin.H{"success": true})
}
