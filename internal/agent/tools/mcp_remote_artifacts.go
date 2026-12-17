package tools

import (
	"encoding/json"
	"net/url"
	"path"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/mcp"
	"github.com/Tencent/WeKnora/internal/types"
)

const maxMCPRemoteArtifactsPerCall = 12

// mcpRemoteArtifactExtensions restricts server-side remote artifact archiving to
// concrete deliverable file types supported by WeKnora's artifact library.
var mcpRemoteArtifactExtensions = map[string]bool{
	".html": true,
	".htm":  true,
	".png":  true,
	".svg":  true,
	".jpg":  true,
	".jpeg": true,
	".webp": true,
	".gif":  true,
	".pdf":  true,
	".xlsx": true,
	".xls":  true,
	".csv":  true,
	".tsv":  true,
	".docx": true,
	".pptx": true,
	".md":   true,
	".json": true,
	".txt":  true,
}

// preferredMCPDownloadKeys orders well-known deliverable keys first so the
// message's artifact bar surfaces the report and chart ahead of raw tables.
var preferredMCPDownloadKeys = []string{
	"report_html",
	"chart_png",
	"chart_svg",
	"result_xlsx",
	"result_csv",
}

// extractMCPRemoteArtifacts extracts same-origin deliverable file URLs from a
// successful HTTP/SSE MCP tool result (via MCP `resource_link` items or JSON
// `downloads` maps). Only URLs matching the producing MCP service's exact
// origin are accepted so a tool response can never trigger cross-origin fetches.
func extractMCPRemoteArtifacts(
	service *types.MCPService,
	result *mcp.CallToolResult,
) []types.RemoteArtifactCandidate {
	if service == nil || service.URL == nil || result == nil || result.IsError {
		return nil
	}
	allowedOrigin, ok := canonicalHTTPOrigin(*service.URL)
	if !ok {
		return nil
	}

	var out []types.RemoteArtifactCandidate
	seen := make(map[string]struct{})
	addCandidate := func(rawURL string) {
		if len(out) >= maxMCPRemoteArtifactsPerCall {
			return
		}
		cand, valid := buildMCPRemoteArtifactCandidate(rawURL, allowedOrigin)
		if !valid {
			return
		}
		dedupeKey := remoteCandidateDedupeKey(cand.URL)
		if _, exists := seen[dedupeKey]; exists {
			return
		}
		seen[dedupeKey] = struct{}{}
		out = append(out, cand)
	}

	for _, item := range result.Content {
		if item.Type == "resource_link" && strings.TrimSpace(item.URI) != "" {
			addCandidate(item.URI)
		}
	}

	extractDownloadsFromValue(result.StructuredContent, addCandidate)

	for _, item := range result.Content {
		if item.Type != "text" {
			continue
		}
		trimmed := strings.TrimSpace(item.Text)
		if !strings.HasPrefix(trimmed, "{") {
			continue
		}
		var parsed map[string]any
		if json.Unmarshal([]byte(trimmed), &parsed) == nil {
			extractDownloadsFromValue(parsed, addCandidate)
		}
	}

	return out
}

func extractDownloadsFromValue(value any, add func(rawURL string)) {
	root, ok := value.(map[string]any)
	if !ok || root == nil {
		return
	}
	downloads, ok := root["downloads"].(map[string]any)
	if !ok || len(downloads) == 0 {
		return
	}
	emitted := make(map[string]struct{}, len(downloads))
	for _, key := range preferredMCPDownloadKeys {
		if raw, exists := downloads[key]; exists {
			if s, ok := raw.(string); ok {
				add(s)
			}
			emitted[key] = struct{}{}
		}
	}
	rest := make([]string, 0, len(downloads))
	for key := range downloads {
		if _, done := emitted[key]; !done {
			rest = append(rest, key)
		}
	}
	sort.Strings(rest)
	for _, key := range rest {
		if s, ok := downloads[key].(string); ok {
			add(s)
		}
	}
}

func buildMCPRemoteArtifactCandidate(
	rawURL string,
	allowedOrigin string,
) (types.RemoteArtifactCandidate, bool) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return types.RemoteArtifactCandidate{}, false
	}
	if strings.HasPrefix(trimmed, "/") && !strings.HasPrefix(trimmed, "//") {
		trimmed = allowedOrigin + trimmed
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return types.RemoteArtifactCandidate{}, false
	}
	origin, ok := canonicalParsedOrigin(parsed)
	if !ok || origin != allowedOrigin {
		return types.RemoteArtifactCandidate{}, false
	}
	fileName, ok := extractDeliverableFileName(parsed.Path)
	if !ok {
		return types.RemoteArtifactCandidate{}, false
	}
	return types.RemoteArtifactCandidate{
		URL:           parsed.String(),
		AllowedOrigin: allowedOrigin,
		FileName:      fileName,
	}, true
}

func canonicalHTTPOrigin(rawURL string) (string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", false
	}
	return canonicalParsedOrigin(parsed)
}

func canonicalParsedOrigin(parsed *url.URL) (string, bool) {
	if parsed == nil {
		return "", false
	}
	scheme := strings.ToLower(strings.TrimSpace(parsed.Scheme))
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if host == "" {
		return "", false
	}
	port := parsed.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		return scheme + "://" + host + ":" + port, true
	}
	return scheme + "://" + host, true
}

func extractDeliverableFileName(rawPath string) (string, bool) {
	base := path.Base(strings.TrimSpace(rawPath))
	if decoded, err := url.PathUnescape(base); err == nil {
		base = decoded
	}
	base = strings.TrimSpace(base)
	if base == "" || base == "." || base == ".." || base == "/" || strings.ContainsAny(base, `/\`) {
		return "", false
	}
	ext := strings.ToLower(path.Ext(base))
	if !mcpRemoteArtifactExtensions[ext] {
		return "", false
	}
	return base, true
}

func remoteCandidateDedupeKey(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	origin, ok := canonicalParsedOrigin(parsed)
	if !ok {
		return rawURL
	}
	return origin + parsed.EscapedPath()
}
