package types

import (
	"context"
	"net/http"
	"testing"
)

func TestSumfenCallerHeadersAndPlanBGating(t *testing.T) {
	hdr := http.Header{}
	hdr.Set("token", "t1")
	hdr.Set("cid", "c1")
	hdr.Set("entity-id", "e1")
	hdr.Set("entity-info-id", "ei1")
	hdr.Set("terminal-id", "term1")
	hdr.Set("terminal-type", "SaaS")

	extracted := ExtractSumfenCallerHeaders(hdr)
	if len(extracted.HeaderMap()) != 6 {
		t.Fatalf("expected 6 headers, got %d", len(extracted.HeaderMap()))
	}

	ctx := WithSumfenCallerHeaders(context.Background(), extracted)
	got, ok := SumfenCallerHeadersFromContext(ctx)
	if !ok || got.TerminalType != "SaaS" {
		t.Fatalf("expected terminal-type=SaaS in context, got %+v ok=%v", got, ok)
	}

	// Non-admin: only 4 member read-only tools are allowed.
	memberCtx := WithAgentpTeamMonitorAdmin(ctx, false)
	for _, tool := range []string{"resolve_team_entities", "get_team_badges", "list_team_models", "get_model_progress_detail"} {
		if !AgentpToolAllowed(memberCtx, BuiltinAgentpMCPServiceID, tool) {
			t.Fatalf("expected member tool %s to be allowed", tool)
		}
	}
	for _, tool := range []string{"get_team_overview", "send_plan_reminder", "create_stage_summary", "review_data_quality"} {
		if AgentpToolAllowed(memberCtx, BuiltinAgentpMCPServiceID, tool) {
			t.Fatalf("expected admin tool %s to be denied for non-admin", tool)
		}
	}

	// Admin: all tools allowed.
	adminCtx := WithAgentpTeamMonitorAdmin(ctx, true)
	if !AgentpToolAllowed(adminCtx, BuiltinAgentpMCPServiceID, "send_plan_reminder") {
		t.Fatalf("expected admin tool to be allowed for admin")
	}

	// Other MCP services unaffected.
	if !AgentpToolAllowed(memberCtx, "other-mcp", "anything") {
		t.Fatalf("expected non-builtin service to be unaffected")
	}

	// Force approval on all 3 write tools only.
	for _, tool := range []string{"create_stage_summary", "send_plan_reminder", "review_data_quality"} {
		if !AgentpForceApproval(BuiltinAgentpMCPServiceID, tool) {
			t.Fatalf("expected %s to force approval", tool)
		}
	}
	if AgentpForceApproval(BuiltinAgentpMCPServiceID, "get_team_overview") {
		t.Fatalf("did not expect read tool to force approval")
	}

	// Ensure CloneContext retains caller headers across SSE detach while
	// keeping the per-turn admin grant non-clonable (fail closed).
	cloneHeaders, declared := ContextCloneDecision(SumfenCallerHeadersContextKey)
	if !declared || !cloneHeaders {
		t.Fatalf("expected SumfenCallerHeadersContextKey clone=true declared=true, got clone=%v declared=%v", cloneHeaders, declared)
	}
	cloneGrant, declared := ContextCloneDecision(AgentpTeamMonitorAdminContextKey)
	if !declared || cloneGrant {
		t.Fatalf("expected AgentpTeamMonitorAdminContextKey clone=false declared=true, got clone=%v declared=%v", cloneGrant, declared)
	}
}
