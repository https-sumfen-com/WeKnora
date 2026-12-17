package types

import "time"

// PersonalMarketplaceInstall is an account-owned grant, not a workspace catalog
// entry or a sandbox image. Secrets live only on the private MCP service.
type PersonalMarketplaceInstall struct {
	ID            string `gorm:"type:varchar(36);primaryKey" json:"id"`
	OwnerUserID   string `gorm:"type:varchar(36);not null;uniqueIndex:idx_personal_marketplace_owner;index:idx_personal_skill_owner_name,unique,where:kind = 'skill' AND name <> ''" json:"-"`
	Kind          string `gorm:"type:varchar(16);not null;uniqueIndex:idx_personal_marketplace_owner" json:"kind"`
	MarketplaceID string `gorm:"type:varchar(128);not null;uniqueIndex:idx_personal_marketplace_owner" json:"marketplace_id"`
	TenantID      uint64 `json:"-"`
	Name          string `gorm:"index:idx_personal_skill_owner_name,unique,where:kind = 'skill' AND name <> ''" json:"name"`
	Description   string `json:"description"`
	Version       string `json:"version"`
	ContentHash   string `json:"content_hash"`
	Instructions  string `gorm:"type:text" json:"-"`
	MCPServiceID  string `gorm:"type:varchar(36)" json:"mcp_service_id,omitempty"`
	// Empty version IDs retain the existing instruction-only compatibility
	// path. A newly queued bundle is not an executable grant until activation.
	SkillBundle      bool                    `gorm:"not null;default:false" json:"skill_bundle,omitempty"`
	ActiveVersionID  string                  `gorm:"type:varchar(36);not null;default:''" json:"active_version_id,omitempty"`
	PendingVersionID string                  `gorm:"type:varchar(36);not null;default:''" json:"pending_version_id,omitempty"`
	BuildTask        *PersonalSkillBuildTask `gorm:"-" json:"build_task,omitempty"`
	CreatedAt        time.Time               `json:"created_at"`
	UpdatedAt        time.Time               `json:"updated_at"`
}

func (PersonalMarketplaceInstall) TableName() string { return "personal_marketplace_installs" }

// PersonalMarketplaceUser only accepts authenticated Web accounts. An API key,
// model argument, shared agent owner or tenant ID is not a personal identity.
func PersonalMarketplaceUser(ctx interface{ Value(any) any }) string {
	if ctx == nil {
		return ""
	}
	p, ok := ctx.Value(PrincipalContextKey).(Principal)
	if ok {
		if p.Type == PrincipalWebUser && p.Valid() {
			return p.ID
		}
		return ""
	}
	return ""
}
