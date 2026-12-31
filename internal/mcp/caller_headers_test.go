package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestWrapCallerHeaderTransport_InjectsOnlyForAllowlistedOrigin(t *testing.T) {
	t.Setenv("AGENTP_MCP_URL", "https://api.sumfen.com/agentp-mcp/")

	var captured http.Header
	base := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		captured = r.Header.Clone()
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	})

	ctx := types.WithSumfenCallerHeaders(context.Background(), types.SumfenCallerHeaders{
		Token:        "tok",
		CID:          "cid",
		EntityID:     "eid",
		EntityInfoID: "eiid",
		TerminalID:   "tid",
		TerminalType: "SaaS",
	})

	allowed := WrapCallerHeaderTransport(base, "https://api.sumfen.com/agentp-mcp/call")
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.sumfen.com/agentp-mcp/call", nil)
	if _, err := allowed.RoundTrip(req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if captured.Get("token") != "tok" || captured.Get("terminal-type") != "SaaS" {
		t.Fatalf("expected caller headers injected, got %+v", captured)
	}

	captured = nil
	other := WrapCallerHeaderTransport(base, "https://third-party.example.com/mcp")
	otherReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://third-party.example.com/mcp", nil)
	if _, err := other.RoundTrip(otherReq); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if captured.Get("token") != "" {
		t.Fatalf("caller headers leaked to third-party origin")
	}
}

func TestMCPManager_ForwardsCallerHeadersDuringInitialize(t *testing.T) {
	secutils.ResetSSRFWhitelistForTest()
	secutils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(secutils.ResetSSRFWhitelistForTest)

	var gotInitHeaders http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if req.Method == "initialize" {
			gotInitHeaders = r.Header.Clone()
			for _, h := range types.SumfenCallerHeaderNames {
				if r.Header.Get(h) == "" {
					http.Error(w, "missing header "+h, http.StatusUnauthorized)
					return
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"protocolVersion": "2025-03-26",
					"capabilities":    map[string]any{"tools": map[string]any{}},
					"serverInfo":      map[string]any{"name": "agentp-mcp", "version": "2.0"},
				},
			})
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	t.Setenv("AGENTP_MCP_URL", srv.URL+"/mcp")
	mgr := NewMCPManager(nil)
	t.Cleanup(mgr.Shutdown)

	url := srv.URL + "/mcp"
	svc := &types.MCPService{
		ID:            types.BuiltinAgentpMCPServiceID,
		Name:          "agentp-mcp",
		Enabled:       true,
		TransportType: types.MCPTransportHTTPStreamable,
		URL:           &url,
	}
	ctx := types.WithSumfenCallerHeaders(context.Background(), types.SumfenCallerHeaders{
		Token:        "tok-init",
		CID:          "cid-init",
		EntityID:     "eid-init",
		EntityInfoID: "eiid-init",
		TerminalID:   "tid-init",
		TerminalType: "SaaS",
	})
	client, err := mgr.GetOrCreateClient(ctx, svc)
	if err != nil {
		t.Fatalf("GetOrCreateClient failed: %v", err)
	}
	if client == nil || !client.IsConnected() {
		t.Fatalf("expected connected client")
	}
	if gotInitHeaders.Get("token") != "tok-init" || gotInitHeaders.Get("terminal-type") != "SaaS" {
		t.Fatalf("initialize missing caller headers: %+v", gotInitHeaders)
	}
}
