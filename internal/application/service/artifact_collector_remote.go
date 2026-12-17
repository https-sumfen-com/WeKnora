package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/sandbox"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

const (
	maxRemoteArtifactsPerTurn = 20
	remoteArtifactFetchTimeout = 30 * time.Second
	remoteArtifactMaxRedirects = 5
	remoteArtifactSourcePrefix = "mcp:"
)

var (
	defaultRemoteArtifactClientOnce sync.Once
	defaultRemoteArtifactClient     *http.Client
)

func sharedRemoteArtifactHTTPClient() *http.Client {
	defaultRemoteArtifactClientOnce.Do(func() {
		defaultRemoteArtifactClient = secutils.NewSSRFSafeHTTPClient(secutils.SSRFSafeHTTPClientConfig{
			Timeout:                 remoteArtifactFetchTimeout,
			MaxRedirects:            remoteArtifactMaxRedirects,
			SameOriginRedirectsOnly: true,
		})
	})
	return defaultRemoteArtifactClient
}

// SetRemoteHTTPClient overrides the HTTP client used to download remote MCP
// artifacts. Intended for unit tests.
func (c *ArtifactCollector) SetRemoteHTTPClient(client *http.Client) {
	if c == nil {
		return
	}
	c.remoteHTTPClient = client
}

// CollectRemoteWithNotify downloads same-origin remote MCP deliverables into
// WeKnora's persistent file storage and attaches them as message artifacts.
//
// Best-effort throughout: validation, network, or upload errors on individual
// files are logged and skipped so remote hiccups never fail the chat turn.
func (c *ArtifactCollector) CollectRemoteWithNotify(
	ctx context.Context,
	sessionID string,
	messageID string,
	tenantID uint64,
	candidates []types.RemoteArtifactCandidate,
	notify func(count int),
) types.MessageArtifacts {
	if c == nil || c.fileService == nil || sessionID == "" || len(candidates) == 0 {
		return nil
	}

	known := c.loadKnownSet(ctx, sessionID)
	client := c.remoteHTTPClient
	if client == nil {
		client = sharedRemoteArtifactHTTPClient()
	}

	var uploads []pendingArtifactUpload
	seenPaths := make(map[string]struct{}, len(candidates))
	for _, cand := range candidates {
		if len(uploads) >= maxRemoteArtifactsPerTurn {
			break
		}
		sourcePath, ok := validateRemoteArtifactCandidate(cand)
		if !ok {
			continue
		}
		if _, dup := seenPaths[sourcePath]; dup {
			continue
		}
		seenPaths[sourcePath] = struct{}{}

		data, err := c.fetchRemoteArtifactBytes(ctx, client, cand)
		if err != nil {
			logger.Warnf(ctx, "[ArtifactCollector] fetch remote MCP artifact failed: session=%s file=%s err=%v",
				sessionID, cand.FileName, err)
			continue
		}
		if len(data) == 0 {
			continue
		}
		hash := artifactContentHash(data)
		if c.knownSameContent(ctx, known, sourcePath, hash) {
			continue
		}
		entry := sandbox.RemoteDirEntry{
			Name:    cand.FileName,
			Path:    sourcePath,
			Type:    sandbox.RemoteEntryFile,
			Size:    int64(len(data)),
			ModTime: time.Now().UTC(),
		}
		uploads = append(uploads, pendingArtifactUpload{entry: entry, data: data, hash: hash})
		known.remember(types.MessageArtifact{
			SourcePath:  sourcePath,
			ModTime:     entry.ModTime,
			ContentHash: hash,
			FileSize:    entry.Size,
		})
	}

	if len(uploads) == 0 {
		return nil
	}
	if notify != nil {
		notify(len(uploads))
	}

	artifacts := make(types.MessageArtifacts, 0, len(uploads))
	for _, item := range uploads {
		art, ok := c.persistBytes(ctx, sessionID, messageID, tenantID, item.entry, item.data, item.hash)
		if !ok {
			continue
		}
		artifacts = append(artifacts, art)
		known.remember(art)
	}
	logger.Infof(ctx, "[ArtifactCollector] archived %d/%d remote MCP artifact(s) session=%s",
		len(artifacts), len(uploads), sessionID)
	return artifacts
}

func (c *ArtifactCollector) fetchRemoteArtifactBytes(
	ctx context.Context,
	client *http.Client,
	cand types.RemoteArtifactCandidate,
) ([]byte, error) {
	if err := secutils.ValidateURLForSSRF(cand.URL); err != nil {
		return nil, fmt.Errorf("URL rejected by SSRF policy: %w", err)
	}
	reqCtx, cancel := context.WithTimeout(ctx, remoteArtifactFetchTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, cand.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "WeKnora-ArtifactCollector/1.0")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected HTTP status %d", resp.StatusCode)
	}
	if resp.ContentLength > c.config.MaxFileBytes {
		return nil, fmt.Errorf("remote artifact exceeds size limit (%d > %d)", resp.ContentLength, c.config.MaxFileBytes)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, c.config.MaxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > c.config.MaxFileBytes {
		return nil, fmt.Errorf("remote artifact exceeds size limit (%d > %d)", len(data), c.config.MaxFileBytes)
	}
	return data, nil
}

func validateRemoteArtifactCandidate(cand types.RemoteArtifactCandidate) (string, bool) {
	rawURL := strings.TrimSpace(cand.URL)
	allowedOrigin := strings.TrimSpace(cand.AllowedOrigin)
	fileName := strings.TrimSpace(cand.FileName)
	if rawURL == "" || allowedOrigin == "" || fileName == "" {
		return "", false
	}
	if fileName == "." || fileName == ".." || strings.ContainsAny(fileName, `/\`) {
		return "", false
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return "", false
	}
	origin, ok := canonicalRemoteOrigin(parsed)
	if !ok || origin != allowedOrigin {
		return "", false
	}
	if path.Base(parsed.Path) == "" {
		return "", false
	}
	return remoteArtifactSourcePrefix + origin + parsed.EscapedPath(), true
}

func canonicalRemoteOrigin(parsed *url.URL) (string, bool) {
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
