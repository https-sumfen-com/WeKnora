package tools

import (
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/mcp"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestExtractMCPRemoteArtifacts_SameOriginAndOrdering(t *testing.T) {
	serviceURL := "https://api.sumfen.com/mlgrowth/mcp/"
	svc := &types.MCPService{Name: "agri-research-toolbox", URL: &serviceURL}

	payload, err := json.Marshal(map[string]any{
		"status": "succeeded",
		"downloads": map[string]any{
			"result_csv":  "https://api.sumfen.com/mlgrowth/api/reports/tool-1/scores.csv?exp=100&sig=aaa",
			"chart_png":   "/mlgrowth/api/reports/tool-1/biplot.png?exp=100&sig=bbb",
			"report_html": "https://api.sumfen.com:443/mlgrowth/api/reports/tool-1/report.html?exp=100&sig=ccc",
			"result_xlsx": "https://api.sumfen.com/mlgrowth/api/reports/tool-1/results.xlsx?exp=100&sig=ddd",
			"chart_svg":   "https://api.sumfen.com/mlgrowth/api/reports/tool-1/biplot.svg?exp=100&sig=eee",
			// Cross-origin URL must be rejected
			"evil_other": "https://evil.example.com/mlgrowth/api/reports/tool-1/steal.png?exp=1&sig=2",
			// Disallowed extension must be skipped
			"binary_exe": "https://api.sumfen.com/mlgrowth/api/reports/tool-1/run.exe?exp=1&sig=2",
		},
	})
	require.NoError(t, err)

	res := &mcp.CallToolResult{
		Content: []mcp.ContentItem{
			{Type: "text", Text: string(payload)},
		},
	}

	got := extractMCPRemoteArtifacts(svc, res)
	require.Len(t, got, 5)
	require.Equal(t, []string{
		"report.html",
		"biplot.png",
		"biplot.svg",
		"results.xlsx",
		"scores.csv",
	}, []string{got[0].FileName, got[1].FileName, got[2].FileName, got[3].FileName, got[4].FileName})

	for _, c := range got {
		require.Equal(t, "https://api.sumfen.com", c.AllowedOrigin)
		require.Contains(t, c.URL, "https://api.sumfen.com")
	}
	require.Equal(t, "https://api.sumfen.com/mlgrowth/api/reports/tool-1/biplot.png?exp=100&sig=bbb", got[1].URL)
}

func TestExtractMCPRemoteArtifacts_ResourceLinksAndStructuredContentDedupe(t *testing.T) {
	serviceURL := "https://api.sumfen.com/mlgrowth/mcp/"
	svc := &types.MCPService{Name: "agri-research-toolbox", URL: &serviceURL}

	res := &mcp.CallToolResult{
		Content: []mcp.ContentItem{
			{
				Type: "resource_link",
				URI:  "https://api.sumfen.com/mlgrowth/api/reports/tool-2/summary.pdf?exp=1&sig=x",
			},
			{
				Type: "resource_link",
				URI:  "https://other.example.com/forbidden.pdf",
			},
		},
		StructuredContent: map[string]any{
			"downloads": map[string]any{
				// Same path with different query should dedupe against the resource_link
				"dup_pdf":   "https://api.sumfen.com/mlgrowth/api/reports/tool-2/summary.pdf?exp=2&sig=y",
				"chart_png": "https://api.sumfen.com/mlgrowth/api/reports/tool-2/plot.png?exp=2&sig=z",
			},
		},
	}

	got := extractMCPRemoteArtifacts(svc, res)
	require.Len(t, got, 2)
	require.Equal(t, "summary.pdf", got[0].FileName)
	require.Equal(t, "plot.png", got[1].FileName)
}

func TestExtractMCPRemoteArtifacts_SkipsErrorsAndNonHTTPServices(t *testing.T) {
	serviceURL := "https://api.sumfen.com/mlgrowth/mcp/"
	svc := &types.MCPService{Name: "agri-research-toolbox", URL: &serviceURL}

	errRes := &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.ContentItem{
			{Type: "text", Text: `{"downloads":{"chart_png":"https://api.sumfen.com/a.png"}}`},
		},
	}
	require.Empty(t, extractMCPRemoteArtifacts(svc, errRes))
	require.Empty(t, extractMCPRemoteArtifacts(&types.MCPService{Name: "stdio"}, &mcp.CallToolResult{
		Content: []mcp.ContentItem{{Type: "text", Text: `{"downloads":{"chart_png":"https://api.sumfen.com/a.png"}}`}},
	}))
}
