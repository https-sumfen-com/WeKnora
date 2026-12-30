package types

import (
	"encoding/json"
	"fmt"
	"strings"
)

// MaxPageContextHostSnapshotBytes caps the serialized host_snapshot size sent
// from an embedded host business page (e.g. SONO workbench / team-monitor).
const MaxPageContextHostSnapshotBytes = 16 * 1024

// ErrInvalidPageContextSize is the stable error code returned when
// page_context.host_snapshot exceeds MaxPageContextHostSnapshotBytes.
const ErrInvalidPageContextSize = "INVALID_PAGE_CONTEXT_SIZE"

// HostPageSnapshot carries a client-reported view summary from the embedding
// host page. It is never an authoritative security boundary or credential slot.
type HostPageSnapshot struct {
	SchemaVersion string         `json:"schema_version"`
	PageKey       string         `json:"page_key"`
	Section       string         `json:"section,omitempty"`
	Title         string         `json:"title"`
	ScopeLabel    string         `json:"scope_label,omitempty"`
	Role          string         `json:"role,omitempty"`
	UpdatedAt     string         `json:"updated_at,omitempty"`
	Metrics       map[string]any `json:"metrics,omitempty"`
	Highlights    []string       `json:"highlights,omitempty"`
}

// Validate checks size and strips disallowed credential-like keys before the
// snapshot is passed into runtime context.
func (s *HostPageSnapshot) Validate() error {
	if s == nil {
		return nil
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("%s: failed to serialize host_snapshot", ErrInvalidPageContextSize)
	}
	if len(raw) > MaxPageContextHostSnapshotBytes {
		return fmt.Errorf("%s: host_snapshot exceeds %d bytes", ErrInvalidPageContextSize, MaxPageContextHostSnapshotBytes)
	}
	if s.Role != "" && s.Role != "manager" && s.Role != "collector" {
		s.Role = ""
	}
	if len(s.Metrics) > 0 {
		clean := make(map[string]any, len(s.Metrics))
		for k, v := range s.Metrics {
			if isForbiddenSnapshotKey(k) {
				continue
			}
			switch v.(type) {
			case nil, bool, string, float64, int, int64, json.Number:
				clean[k] = v
			}
		}
		s.Metrics = clean
	}
	if len(s.Highlights) > 20 {
		s.Highlights = s.Highlights[:20]
	}
	return nil
}

func isForbiddenSnapshotKey(key string) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	for _, blocked := range []string{"token", "secret", "password", "accesskey", "access_key", "authorization", "cookie", "apikey", "api_key"} {
		if strings.Contains(lower, blocked) {
			return true
		}
	}
	return false
}
