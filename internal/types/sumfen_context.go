package types

import (
	"context"
	"net/http"
	"strings"
)

// BuiltinAgentpMCPServiceID identifies the env-configured platform agentp-mcp
// server injected at runtime without persisting a DB row or credentials.
const BuiltinAgentpMCPServiceID = "builtin-agentp-mcp"

// SumfenCallerHeaderNames lists the 6 host request headers forwarded in memory
// to the allowlisted agentp-mcp service (Plan A: stateless per-request relay).
var SumfenCallerHeaderNames = []string{
	"token",
	"cid",
	"entity-id",
	"entity-info-id",
	"terminal-id",
	"terminal-type",
}

// SumfenCallerHeaders holds the current user's 6 Sumfen gateway headers for a
// single request lifetime. Never serialize, log, or persist this struct.
type SumfenCallerHeaders struct {
	Token        string
	CID          string
	EntityID     string
	EntityInfoID string
	TerminalID   string
	TerminalType string
}

// Empty reports whether no caller headers are present.
func (h SumfenCallerHeaders) Empty() bool {
	return h.Token == "" && h.CID == "" && h.EntityID == "" &&
		h.EntityInfoID == "" && h.TerminalID == "" && h.TerminalType == ""
}

// HeaderMap returns the non-empty headers keyed by canonical lowercase name.
func (h SumfenCallerHeaders) HeaderMap() map[string]string {
	out := make(map[string]string, 6)
	if h.Token != "" {
		out["token"] = h.Token
	}
	if h.CID != "" {
		out["cid"] = h.CID
	}
	if h.EntityID != "" {
		out["entity-id"] = h.EntityID
	}
	if h.EntityInfoID != "" {
		out["entity-info-id"] = h.EntityInfoID
	}
	if h.TerminalID != "" {
		out["terminal-id"] = h.TerminalID
	}
	if h.TerminalType != "" {
		out["terminal-type"] = h.TerminalType
	}
	return out
}

// ExtractSumfenCallerHeaders reads the 6 Sumfen headers from an inbound HTTP request.
func ExtractSumfenCallerHeaders(hdr http.Header) SumfenCallerHeaders {
	if hdr == nil {
		return SumfenCallerHeaders{}
	}
	return SumfenCallerHeaders{
		Token:        strings.TrimSpace(hdr.Get("token")),
		CID:          strings.TrimSpace(hdr.Get("cid")),
		EntityID:     strings.TrimSpace(hdr.Get("entity-id")),
		EntityInfoID: strings.TrimSpace(hdr.Get("entity-info-id")),
		TerminalID:   strings.TrimSpace(hdr.Get("terminal-id")),
		TerminalType: strings.TrimSpace(hdr.Get("terminal-type")),
	}
}

// Context keys declared as ContextKey so logger.CloneContext honors the
// explicit clone-decision table in context_clone.go.
const (
	// SumfenCallerHeadersContextKey carries the current turn's 6 Sumfen gateway
	// headers in memory only. Survives logger.CloneContext at SSE detach so
	// ResolveAgentpTeamMonitorAccess and agentp-mcp tool calls stay authenticated.
	SumfenCallerHeadersContextKey ContextKey = "SumfenCallerHeaders"
	// AgentpTeamMonitorAdminContextKey records the per-turn Plan B menu check.
	// Deliberately false in contextCloneAcrossDetach: ResolveAgentpTeamMonitorAccess
	// re-checks fresh per turn after detach, so grants never leak into background work.
	AgentpTeamMonitorAdminContextKey ContextKey = "AgentpTeamMonitorAdmin"
)

// WithSumfenCallerHeaders attaches caller headers to ctx (memory only).
func WithSumfenCallerHeaders(ctx context.Context, h SumfenCallerHeaders) context.Context {
	if h.Empty() {
		return ctx
	}
	return context.WithValue(ctx, SumfenCallerHeadersContextKey, h)
}

// SumfenCallerHeadersFromContext retrieves the request-scoped caller headers.
func SumfenCallerHeadersFromContext(ctx context.Context) (SumfenCallerHeaders, bool) {
	if ctx == nil {
		return SumfenCallerHeaders{}, false
	}
	h, ok := ctx.Value(SumfenCallerHeadersContextKey).(SumfenCallerHeaders)
	return h, ok && !h.Empty()
}

// WithAgentpTeamMonitorAdmin records whether the current caller passed the
// server-side sono/team-monitor menu check (Plan B layered exposure).
func WithAgentpTeamMonitorAdmin(ctx context.Context, allowed bool) context.Context {
	return context.WithValue(ctx, AgentpTeamMonitorAdminContextKey, allowed)
}

// IsAgentpTeamMonitorAdmin returns true only when explicitly verified true.
func IsAgentpTeamMonitorAdmin(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	allowed, _ := ctx.Value(AgentpTeamMonitorAdminContextKey).(bool)
	return allowed
}

var agentpMemberReadOnlyTools = map[string]bool{
	"resolve_team_entities":     true,
	"get_team_badges":           true,
	"list_team_models":          true,
	"get_model_progress_detail": true,
}

var agentpWriteToolsAlwaysConfirm = map[string]bool{
	"create_stage_summary": true,
	"send_plan_reminder":   true,
	"review_data_quality":  true,
}

// AgentpToolAllowed enforces Plan B visibility/execution gating for the
// built-in agentp-mcp service. Non-builtin services are unaffected.
func AgentpToolAllowed(ctx context.Context, serviceID, toolName string) bool {
	if serviceID != BuiltinAgentpMCPServiceID {
		return true
	}
	if IsAgentpTeamMonitorAdmin(ctx) {
		return true
	}
	return agentpMemberReadOnlyTools[strings.TrimSpace(toolName)]
}

// AgentpForceApproval ensures the 3 write tools of the built-in agentp-mcp
// always pause for human confirmation without requiring DB approval rows.
func AgentpForceApproval(serviceID, toolName string) bool {
	return serviceID == BuiltinAgentpMCPServiceID &&
		agentpWriteToolsAlwaysConfirm[strings.TrimSpace(toolName)]
}
