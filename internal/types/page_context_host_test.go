package types

import (
	"strings"
	"testing"
)

func TestHostPageSnapshotValidate_AcceptsValidAndStripsSensitiveKeys(t *testing.T) {
	snap := &HostPageSnapshot{
		SchemaVersion: "1.0",
		PageKey:       "team-monitor",
		Title:         "团队监管 · 综合概览",
		Role:          "manager",
		Metrics: map[string]any{
			"total_assets": 96,
			"token":        "should-be-removed",
			"accessKeyId":  "should-be-removed",
			"ab_pass_rate": 100.0,
		},
		Highlights: []string{"数据资产 Ⅱ 成卷"},
	}
	if err := snap.Validate(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, exists := snap.Metrics["token"]; exists {
		t.Fatalf("expected token key to be stripped")
	}
	if _, exists := snap.Metrics["accessKeyId"]; exists {
		t.Fatalf("expected accessKeyId key to be stripped")
	}
	if snap.Metrics["total_assets"] != 96 {
		t.Fatalf("expected total_assets to remain intact")
	}
}

func TestHostPageSnapshotValidate_RejectsOversizedPayload(t *testing.T) {
	snap := &HostPageSnapshot{
		SchemaVersion: "1.0",
		PageKey:       "team-monitor",
		Highlights:    []string{strings.Repeat("x", MaxPageContextHostSnapshotBytes+64)},
	}
	err := snap.Validate()
	if err == nil || !strings.Contains(err.Error(), ErrInvalidPageContextSize) {
		t.Fatalf("expected %s, got: %v", ErrInvalidPageContextSize, err)
	}
}
