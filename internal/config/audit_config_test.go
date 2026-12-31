package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestApplyAuditDefaults_DefaultRetainIndefinitely(t *testing.T) {
	t.Setenv("WEKNORA_AUDIT_RETENTION_DAYS", "")
	t.Setenv("AUDIT_LOG_RETENTION_DAYS", "")

	cfg := &Config{}
	applyAuditDefaults(cfg)

	require.NotNil(t, cfg.Audit)
	require.Equal(t, 0, cfg.Audit.RetentionDays)
}

func TestApplyAuditDefaults_PreservesExplicitYAMLValue(t *testing.T) {
	t.Setenv("WEKNORA_AUDIT_RETENTION_DAYS", "")
	t.Setenv("AUDIT_LOG_RETENTION_DAYS", "")

	cfg := &Config{Audit: &AuditConfig{RetentionDays: 30}}
	applyAuditDefaults(cfg)

	require.Equal(t, 30, cfg.Audit.RetentionDays)
}

func TestApplyAuditDefaults_EnvOverrides(t *testing.T) {
	t.Run("AUDIT_LOG_RETENTION_DAYS overrides default", func(t *testing.T) {
		t.Setenv("WEKNORA_AUDIT_RETENTION_DAYS", "")
		t.Setenv("AUDIT_LOG_RETENTION_DAYS", "45")

		cfg := &Config{}
		applyAuditDefaults(cfg)

		require.Equal(t, 45, cfg.Audit.RetentionDays)
	})

	t.Run("WEKNORA_AUDIT_RETENTION_DAYS overrides default and alias", func(t *testing.T) {
		t.Setenv("WEKNORA_AUDIT_RETENTION_DAYS", "60")
		t.Setenv("AUDIT_LOG_RETENTION_DAYS", "45")

		cfg := &Config{}
		applyAuditDefaults(cfg)

		require.Equal(t, 60, cfg.Audit.RetentionDays)
	})

	t.Run("explicit zero via env disables purge", func(t *testing.T) {
		t.Setenv("WEKNORA_AUDIT_RETENTION_DAYS", "")
		t.Setenv("AUDIT_LOG_RETENTION_DAYS", "0")

		cfg := &Config{Audit: &AuditConfig{RetentionDays: 30}}
		applyAuditDefaults(cfg)

		require.Equal(t, 0, cfg.Audit.RetentionDays)
	})

	t.Run("invalid or negative env values are ignored", func(t *testing.T) {
		t.Setenv("WEKNORA_AUDIT_RETENTION_DAYS", "")
		t.Setenv("AUDIT_LOG_RETENTION_DAYS", "-5")

		cfg := &Config{Audit: &AuditConfig{RetentionDays: 15}}
		applyAuditDefaults(cfg)

		require.Equal(t, 15, cfg.Audit.RetentionDays)
	})
}

func TestValidateConfig_RejectsNegativeAuditRetentionDays(t *testing.T) {
	cfg := &Config{
		KnowledgeBase: &KnowledgeBaseConfig{
			ChunkSize:    512,
			ChunkOverlap: 64,
		},
		Audit: &AuditConfig{RetentionDays: -1},
	}
	err := ValidateConfig(cfg)
	require.Error(t, err)
	require.Contains(t, err.Error(), "audit.retention_days")
}
