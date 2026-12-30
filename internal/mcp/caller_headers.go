package mcp

import (
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

type callerHeaderRoundTripper struct {
	base          http.RoundTripper
	allowedOrigin string
}

// WrapCallerHeaderTransport wraps base so that request-scoped Sumfen caller
// headers are forwarded ONLY to the origin configured via AGENTP_MCP_URL.
// External/third-party MCP services never receive these headers.
func WrapCallerHeaderTransport(base http.RoundTripper, targetURL string) http.RoundTripper {
	allowedOrigin := canonicalOrigin(os.Getenv("AGENTP_MCP_URL"))
	if allowedOrigin == "" || canonicalOrigin(targetURL) != allowedOrigin {
		return base
	}
	if base == nil {
		base = http.DefaultTransport
	}
	return &callerHeaderRoundTripper{
		base:          base,
		allowedOrigin: allowedOrigin,
	}
}

func (rt *callerHeaderRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil || canonicalOrigin(req.URL.String()) != rt.allowedOrigin {
		return rt.base.RoundTrip(req)
	}
	headers, ok := types.SumfenCallerHeadersFromContext(req.Context())
	if !ok {
		return rt.base.RoundTrip(req)
	}
	clone := req.Clone(req.Context())
	for k, v := range headers.HeaderMap() {
		clone.Header.Set(k, v)
	}
	return rt.base.RoundTrip(clone)
}

func canonicalOrigin(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
}
