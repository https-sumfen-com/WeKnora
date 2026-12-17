package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/stretchr/testify/require"
)

func TestArtifactCollector_CollectRemoteWithNotify_ArchivesAndDeduplicates(t *testing.T) {
	secutils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(secutils.ResetSSRFWhitelistForTest)

	otherServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("cross-origin-secret"))
	}))
	defer otherServer.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mlgrowth/api/reports/tool-1/biplot.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nfake-png-bytes"))
		case "/mlgrowth/api/reports/tool-1/report.html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<!doctype html><html><body>report</body></html>"))
		case "/mlgrowth/api/reports/tool-1/redirect-cross.png":
			http.Redirect(w, r, otherServer.URL+"/steal.png", http.StatusFound)
		case "/mlgrowth/api/reports/tool-1/oversize.png":
			_, _ = w.Write(make([]byte, 2048))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	parsedSrv, err := url.Parse(srv.URL)
	require.NoError(t, err)
	allowedOrigin := parsedSrv.Scheme + "://" + parsedSrv.Host

	fs := &fakeFileService{}
	store := &fakeStore{}
	collector := NewArtifactCollector(nil, fs, store, nil, ArtifactCollectorConfig{MaxFileBytes: 1024})
	collector.SetRemoteHTTPClient(secutils.NewSSRFSafeHTTPClient(secutils.SSRFSafeHTTPClientConfig{
		Timeout:                 remoteArtifactFetchTimeout,
		MaxRedirects:            remoteArtifactMaxRedirects,
		SameOriginRedirectsOnly: true,
	}))

	candidates := []types.RemoteArtifactCandidate{
		{
			URL:           srv.URL + "/mlgrowth/api/reports/tool-1/report.html?exp=100&sig=aaa",
			AllowedOrigin: allowedOrigin,
			FileName:      "report.html",
		},
		{
			URL:           srv.URL + "/mlgrowth/api/reports/tool-1/biplot.png?exp=100&sig=bbb",
			AllowedOrigin: allowedOrigin,
			FileName:      "biplot.png",
		},
		// Cross-origin URL must be skipped even if whitelisted for SSRF
		{
			URL:           otherServer.URL + "/steal.png",
			AllowedOrigin: allowedOrigin,
			FileName:      "steal.png",
		},
		// Cross-origin redirect must be blocked by SameOriginRedirectsOnly
		{
			URL:           srv.URL + "/mlgrowth/api/reports/tool-1/redirect-cross.png",
			AllowedOrigin: allowedOrigin,
			FileName:      "redirect-cross.png",
		},
		// Oversize response must be skipped
		{
			URL:           srv.URL + "/mlgrowth/api/reports/tool-1/oversize.png",
			AllowedOrigin: allowedOrigin,
			FileName:      "oversize.png",
		},
	}

	var notifiedCount int
	got := collector.CollectRemoteWithNotify(
		context.Background(),
		"session-1",
		"msg-1",
		42,
		candidates,
		func(n int) { notifiedCount = n },
	)

	require.Equal(t, 2, notifiedCount)
	require.Len(t, got, 2)
	require.Equal(t, "report.html", got[0].FileName)
	require.Equal(t, ".html", got[0].FileType)
	require.Equal(t, "mcp:"+allowedOrigin+"/mlgrowth/api/reports/tool-1/report.html", got[0].SourcePath)
	require.Equal(t, "biplot.png", got[1].FileName)
	require.Equal(t, ".png", got[1].FileType)
	require.Equal(t, "mcp:"+allowedOrigin+"/mlgrowth/api/reports/tool-1/biplot.png", got[1].SourcePath)
	require.Len(t, fs.saved, 2)

	// Re-collecting the same URLs with refreshed query signatures must de-duplicate cleanly.
	store.prev = got
	notifiedCount = 0
	second := collector.CollectRemoteWithNotify(
		context.Background(),
		"session-1",
		"msg-2",
		42,
		[]types.RemoteArtifactCandidate{
			{
				URL:           srv.URL + "/mlgrowth/api/reports/tool-1/biplot.png?exp=999&sig=new",
				AllowedOrigin: allowedOrigin,
				FileName:      "biplot.png",
			},
		},
		func(n int) { notifiedCount = n },
	)
	require.Equal(t, 0, notifiedCount)
	require.Empty(t, second)
	require.Len(t, fs.saved, 2)
}
