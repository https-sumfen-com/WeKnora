package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

func TestAgentpBuiltinServiceAndSkillInstructions(t *testing.T) {
	t.Setenv("AGENTP_MCP_URL", "")
	if svc := buildBuiltinAgentpMCPService(1); svc != nil {
		t.Fatalf("expected nil service when AGENTP_MCP_URL unset")
	}

	t.Setenv("AGENTP_MCP_URL", "https://api.sumfen.com/agentp-mcp/")
	svc := buildBuiltinAgentpMCPService(7)
	if svc == nil || svc.ID != types.BuiltinAgentpMCPServiceID || svc.TenantID != 7 {
		t.Fatalf("unexpected builtin service: %+v", svc)
	}

	memberCtx := types.WithAgentpTeamMonitorAdmin(context.Background(), false)
	if got := agentpBuiltinSkillInstructions(memberCtx); got != "" {
		t.Fatalf("expected empty skill instructions for non-admin, got %q", got)
	}

	adminCtx := types.WithAgentpTeamMonitorAdmin(context.Background(), true)
	got := agentpBuiltinSkillInstructions(adminCtx)
	if !strings.Contains(got, "research-team-summary") || !strings.Contains(got, "research-team-progress") {
		t.Fatalf("expected both builtin skills for admin, got %q", got)
	}
}

func TestDeriveAgentpCapabilitiesURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"https://api.sumfen.com/agentp-mcp/mcp", "https://api.sumfen.com/agentp-mcp/capabilities"},
		{"http://127.0.0.1:8901/mcp/", "http://127.0.0.1:8901/capabilities"},
		{"http://127.0.0.1:8901/", "http://127.0.0.1:8901/capabilities"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := deriveAgentpCapabilitiesURL(tc.in); got != tc.want {
			t.Fatalf("deriveAgentpCapabilitiesURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestFetchAgentpTeamMonitorPermission_FailClosedAndAllow(t *testing.T) {
	secutils.ResetSSRFWhitelistForTest()
	secutils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(secutils.ResetSSRFWhitelistForTest)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/capabilities":
			if r.Header.Get("token") == "admin-token" && r.Header.Get("terminal-type") == "SaaS" {
				_, _ = w.Write([]byte(`{"ok":true,"data":{"can_manage_team":true,"has_team_monitor_menu":true,"role_tier":"admin"}}`))
				return
			}
			if r.Header.Get("token") == "err-token" {
				_, _ = w.Write([]byte(`{"ok":false,"data":{"can_manage_team":true}}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"data":{"can_manage_team":false,"has_team_monitor_menu":false,"role_tier":"member"}}`))
		case "/team/monitor/permissions":
			if r.Header.Get("token") == "admin-token" && r.Header.Get("terminal-type") == "SaaS" {
				_, _ = w.Write([]byte(`{"code":1,"data":{"can_manage_team":true,"has_team_monitor_menu":true,"granted_by":"menu"}}`))
				return
			}
			if r.Header.Get("token") == "fail-code-token" {
				_, _ = w.Write([]byte(`{"code":0,"data":{"can_manage_team":true}}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":1,"data":{"can_manage_team":false,"has_team_monitor_menu":false,"granted_by":"none"}}`))
		}
	}))
	defer srv.Close()

	if fetchAgentpTeamMonitorPermission(context.Background(), srv.URL+"/capabilities", types.SumfenCallerHeaders{Token: "user-token"}) {
		t.Fatalf("expected /capabilities member to be denied")
	}
	if fetchAgentpTeamMonitorPermission(context.Background(), srv.URL+"/capabilities", types.SumfenCallerHeaders{Token: "err-token"}) {
		t.Fatalf("expected /capabilities ok=false to fail closed")
	}
	if !fetchAgentpTeamMonitorPermission(context.Background(), srv.URL+"/capabilities", types.SumfenCallerHeaders{Token: "admin-token", TerminalType: "SaaS"}) {
		t.Fatalf("expected /capabilities admin with terminal-type to be allowed")
	}
	if fetchAgentpTeamMonitorPermission(context.Background(), srv.URL+"/team/monitor/permissions", types.SumfenCallerHeaders{Token: "fail-code-token"}) {
		t.Fatalf("expected /team/monitor/permissions code=0 to fail closed")
	}
	if fetchAgentpTeamMonitorPermission(context.Background(), srv.URL+"/team/monitor/permissions", types.SumfenCallerHeaders{Token: "user-token"}) {
		t.Fatalf("expected /team/monitor/permissions member to be denied")
	}
	if !fetchAgentpTeamMonitorPermission(context.Background(), srv.URL+"/team/monitor/permissions", types.SumfenCallerHeaders{Token: "admin-token", TerminalType: "SaaS"}) {
		t.Fatalf("expected /team/monitor/permissions admin with terminal-type to be allowed")
	}
}
