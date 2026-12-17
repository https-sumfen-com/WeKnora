package types

import "time"

const (
	PersonalSkillQueued     = "queued"
	PersonalSkillValidating = "validating"
	PersonalSkillResolving  = "resolving"
	PersonalSkillBuilding   = "building"
	PersonalSkillVerifying  = "verifying"
	PersonalSkillReady      = "ready"
	PersonalSkillFailed     = "failed"
	PersonalSkillCancelled  = "cancelled"
)

func PersonalSkillTerminal(status string) bool {
	return status == PersonalSkillReady || status == PersonalSkillFailed || status == PersonalSkillCancelled
}

// PersonalSkillVersion is an immutable, account-owned source snapshot and its
// verified build result. Storage references and package contents are never
// returned as part of installation lists.
type PersonalSkillVersion struct {
	ID                 string    `gorm:"type:varchar(36);primaryKey" json:"id"`
	OwnerUserID        string    `gorm:"type:varchar(36);not null;index" json:"-"`
	InstallID          string    `gorm:"type:varchar(36);not null;index" json:"install_id"`
	Name               string    `gorm:"not null" json:"name"`
	Description        string    `gorm:"type:text;not null;default:''" json:"description"`
	Instructions       string    `gorm:"type:text;not null;default:''" json:"-"`
	Version            string    `gorm:"not null;default:''" json:"version"`
	ContentHash        string    `gorm:"type:varchar(64);not null" json:"content_hash"`
	SourceKind         string    `gorm:"type:varchar(8);not null" json:"source_kind"`
	SourceObjectJSON   string    `gorm:"type:text;not null" json:"-"`
	ManifestJSON       string    `gorm:"type:text;not null" json:"-"`
	DependencyLockJSON string    `gorm:"type:text;not null;default:''" json:"-"`
	PreparedObjectJSON string    `gorm:"type:text;not null;default:''" json:"-"`
	BaseImage          string    `gorm:"not null;default:''" json:"-"`
	BuildBackendJSON   string    `gorm:"type:text;not null;default:''" json:"-"`
	PlatformABI        string    `gorm:"not null;default:''" json:"-"`
	PreparedBytes      int64     `gorm:"not null;default:0" json:"prepared_bytes"`
	Status             string    `gorm:"type:varchar(16);not null;index" json:"status"`
	ErrorCode          string    `gorm:"type:varchar(64);not null;default:''" json:"error_code,omitempty"`
	ErrorMessage       string    `gorm:"type:text;not null;default:''" json:"error_message,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

func (PersonalSkillVersion) TableName() string { return "personal_skill_versions" }

// PersonalSkillBuildBackend captures the trusted connection at installation
// time, not a mutable platform-default pointer. It contains no key material or
// provider credentials: TLSCertPath points at the controller's private files,
// which are never staged into a build/runtime container or returned to users.
type PersonalSkillBuildBackend struct {
	Format       int    `json:"format"`
	Provider     string `json:"provider"`
	Host         string `json:"host"`
	TLSCertPath  string `json:"tls_cert_path"`
	AllowPrivate bool   `json:"allow_private"`
	Image        string `json:"image"`
	Runtime      string `json:"runtime,omitempty"`
}

// PersonalSkillBuildTask is the durable outbox and task ledger. A queue message
// contains only ID; consumers reload the owner/version and claim a fresh token.
type PersonalSkillBuildTask struct {
	ID              string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	OwnerUserID     string     `gorm:"type:varchar(36);not null;index" json:"-"`
	InstallID       string     `gorm:"type:varchar(36);not null;index" json:"install_id"`
	VersionID       string     `gorm:"type:varchar(36);not null;uniqueIndex" json:"version_id"`
	Status          string     `gorm:"type:varchar(16);not null;index" json:"status"`
	Generation      int64      `gorm:"not null;default:1" json:"-"`
	Attempts        int        `gorm:"not null;default:0" json:"attempts"`
	CancelRequested bool       `gorm:"not null;default:false" json:"-"`
	LeaseToken      string     `gorm:"type:varchar(36);not null;default:''" json:"-"`
	LeaseUntil      *time.Time `json:"-"`
	DeadlineAt      time.Time  `json:"-"`
	EnqueuedAt      *time.Time `json:"-"`
	ErrorCode       string     `gorm:"type:varchar(64);not null;default:''" json:"error_code,omitempty"`
	ErrorMessage    string     `gorm:"type:text;not null;default:''" json:"error_message,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

func (PersonalSkillBuildTask) TableName() string { return "personal_skill_build_tasks" }

// PersonalSkillSessionVersion pins a version, not an irrevocable grant. Every
// access must still check the live installation and the session's Web owner.
type PersonalSkillSessionVersion struct {
	OwnerUserID string    `gorm:"type:varchar(36);primaryKey" json:"-"`
	SessionID   string    `gorm:"type:varchar(36);primaryKey" json:"session_id"`
	InstallID   string    `gorm:"type:varchar(36);primaryKey" json:"install_id"`
	VersionID   string    `gorm:"type:varchar(36);not null;index" json:"version_id"`
	CreatedAt   time.Time `json:"created_at"`
}

func (PersonalSkillSessionVersion) TableName() string { return "personal_skill_session_versions" }

// The singleton lease makes the initial one-build limit GLOBAL, including
// installations with more than one application/queue worker process.
type PersonalSkillBuildLease struct {
	ID     string `gorm:"type:varchar(16);primaryKey"`
	TaskID string `gorm:"type:varchar(36);not null;default:''"`
	Token  string `gorm:"type:varchar(36);not null;default:''"`
	Until  *time.Time
}

func (PersonalSkillBuildLease) TableName() string { return "personal_skill_build_leases" }
