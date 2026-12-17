package session

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestRewriteArtifactReferences_UpgradesArchivedRemoteImagesOnly(t *testing.T) {
	pngHandle := "resource://AbCdEfGhIjKlMnOpQrStUv"
	htmlHandle := "resource://ZyXwVuTsRqPoNmLkJiHgFe"
	artifacts := types.MessageArtifacts{
		{
			URL:        pngHandle,
			FileName:   "pca_agri_biplot.png",
			FileType:   ".png",
			SourcePath: "mcp:https://api.sumfen.com/mlgrowth/api/reports/tool-1/pca_agri_biplot.png",
		},
		{
			URL:        htmlHandle,
			FileName:   "pca_agri_biplot_report.html",
			FileType:   ".html",
			SourcePath: "mcp:https://api.sumfen.com/mlgrowth/api/reports/tool-1/pca_agri_biplot_report.html",
		},
	}

	input := "### 二、PCA 双标图\n" +
		"![PCA 双标图](https://api.sumfen.com/mlgrowth/api/reports/tool-1/pca_agri_biplot.png?exp=1798&sig=abc)\n\n" +
		"### 五、下载\n" +
		"- [查看 HTML 交互报告](https://api.sumfen.com/mlgrowth/api/reports/tool-1/pca_agri_biplot_report.html?exp=1798&sig=def)\n" +
		"- [下载 PNG 图表](https://api.sumfen.com/mlgrowth/api/reports/tool-1/pca_agri_biplot.png?exp=1798&sig=abc)\n" +
		"![外链未归档图](https://other.example.com/unrelated.png)\n" +
		"```markdown\n" +
		"![示例代码不改写](https://api.sumfen.com/mlgrowth/api/reports/tool-1/pca_agri_biplot.png?exp=1798&sig=abc)\n" +
		"```\n"

	got := rewriteArtifactReferences(input, artifacts)

	// Inline Markdown image pointing at the archived MCP PNG upgrades to durable resource:// handle.
	require.Contains(t, got, "![PCA 双标图]("+pngHandle+")")
	// Download links stay standard hyperlinks (never turned into duplicate inline images or cards inside bullets).
	require.Contains(t, got, "[查看 HTML 交互报告](https://api.sumfen.com/mlgrowth/api/reports/tool-1/pca_agri_biplot_report.html?exp=1798&sig=def)")
	require.Contains(t, got, "[下载 PNG 图表](https://api.sumfen.com/mlgrowth/api/reports/tool-1/pca_agri_biplot.png?exp=1798&sig=abc)")
	// Unrelated external images and code blocks are untouched.
	require.Contains(t, got, "![外链未归档图](https://other.example.com/unrelated.png)")
	require.Contains(t, got, "![示例代码不改写](https://api.sumfen.com/mlgrowth/api/reports/tool-1/pca_agri_biplot.png?exp=1798&sig=abc)")
}
