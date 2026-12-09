package skillbridge

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
)

const localBase = "http://127.0.0.1:8080"

var projectName = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9._-]*[a-zA-Z0-9])?$`)
var npmName = regexp.MustCompile(`^(?:@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]*$`)
var separators = regexp.MustCompile(`[-_.]+`)
var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("fec0::/10"), netip.MustParsePrefix("::/96"), netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("2001::/32"), netip.MustParsePrefix("3fff::/20"),
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001:db8::/32"),
}

func publicAddress(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() {
		return false
	}
	for _, prefix := range blockedPrefixes {
		if prefix.Contains(a) {
			return false
		}
	}
	return true
}
func permittedHost(host string) bool {
	return host == "pypi.org" || host == "files.pythonhosted.org" || host == "registry.npmjs.org"
}

type PackageFetcher struct {
	client    *http.Client
	mu        sync.Mutex
	remaining int64
	requests  int
}

func NewPackageFetcher() *PackageFetcher {
	transport := &http.Transport{Proxy: nil, DisableCompression: true, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 15 * time.Second, MaxIdleConns: 4, MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil || port != "443" || !permittedHost(host) {
			return nil, errors.New("unapproved package destination")
		}
		lookupCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		addresses, err := net.DefaultResolver.LookupNetIP(lookupCtx, "ip", host)
		if err != nil || len(addresses) == 0 {
			return nil, errors.New("package DNS unavailable")
		}
		for _, a := range addresses {
			if !publicAddress(a) {
				return nil, errors.New("private package destination rejected")
			}
		}
		dialer := &net.Dialer{Timeout: 10 * time.Second}
		for _, a := range addresses {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(a.String(), port))
			if err == nil {
				return conn, nil
			}
		}
		return nil, errors.New("package destination unavailable")
	}
	// Large binary wheels/toolchains can exceed a minute on the private site's
	// outbound link, especially with bounded extraction back-pressure. Headers
	// and dialing keep short timeouts; bodies remain bounded by this timeout,
	// the job deadline and byte budgets (never an unbounded retry).
	return &PackageFetcher{client: &http.Client{Transport: transport, Timeout: 3 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("package redirects are not allowed") }}, remaining: 512 << 20}
}

func packageURL(route string) (*url.URL, bool, error) {
	u, err := url.ParseRequestURI(route)
	if err != nil || u.IsAbs() || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(u.Path, "\\\r\n\x00") || strings.Contains(u.Path, "//") {
		return nil, false, errors.New("invalid package route")
	}
	metadata := false
	var host, remote string
	switch {
	case strings.HasPrefix(u.Path, "/pypi/simple/"):
		name := strings.TrimSuffix(strings.TrimPrefix(u.Path, "/pypi/simple/"), "/")
		if len(name) > 214 || !projectName.MatchString(name) {
			return nil, false, errors.New("invalid Python project")
		}
		host, remote, metadata = "pypi.org", "/simple/"+separators.ReplaceAllString(strings.ToLower(name), "-")+"/", true
	case strings.HasPrefix(u.Path, "/pypi/files/packages/"):
		host, remote = "files.pythonhosted.org", strings.TrimPrefix(u.Path, "/pypi/files")
		if path.Clean(remote) != remote || strings.Contains(remote, "/../") {
			return nil, false, errors.New("invalid Python file path")
		}
	case strings.HasPrefix(u.Path, "/npm/"):
		rel := strings.TrimPrefix(u.Path, "/npm/")
		name := rel
		if before, _, found := strings.Cut(rel, "/-/"); found {
			name = before
		} else {
			metadata = true
		}
		if len(name) > 214 || !npmName.MatchString(name) || path.Clean(rel) != rel {
			return nil, false, errors.New("invalid Node package path")
		}
		host, remote = "registry.npmjs.org", "/"+rel
	default:
		return nil, false, errors.New("unapproved package route")
	}
	out := &url.URL{Scheme: "https", Host: host, Path: remote}
	if metadata && host == "registry.npmjs.org" {
		out.RawPath = "/" + strings.ReplaceAll(strings.TrimPrefix(remote, "/"), "/", "%2f")
	}
	return out, metadata, nil
}

func (f *PackageFetcher) Fetch(ctx context.Context, req Request) (*http.Response, error) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		return nil, errors.New("unsupported package method")
	}
	target, metadata, err := packageURL(req.Path)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	if f.requests >= 1024 || f.remaining <= 0 {
		f.mu.Unlock()
		return nil, errors.New("package download quota exceeded")
	}
	f.requests++
	f.mu.Unlock()
	r, err := http.NewRequestWithContext(ctx, req.Method, target.String(), nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("User-Agent", "WeKnora-Skill-Dependency-Downloader")
	r.Header.Set("Accept-Encoding", "identity")
	if metadata {
		if target.Host == "pypi.org" {
			r.Header.Set("Accept", "application/vnd.pypi.simple.v1+json")
		} else {
			r.Header.Set("Accept", "application/vnd.npm.install-v1+json")
		}
	}
	resp, err := f.client.Do(r)
	if err != nil {
		if resp != nil && resp.Body != nil {
			resp.Body.Close()
		}
		return nil, errors.New("controlled package source unavailable")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		return &http.Response{StatusCode: resp.StatusCode, Header: http.Header{"Content-Type": []string{"text/plain"}}, Body: io.NopCloser(bytes.NewReader(nil))}, nil
	}
	if encoding := resp.Header.Get("Content-Encoding"); encoding != "" && encoding != "identity" {
		resp.Body.Close()
		return nil, errors.New("compressed HTTP envelope rejected")
	}
	limit := int64(64 << 20)
	if metadata {
		limit = 8 << 20
	}
	if resp.ContentLength > limit {
		resp.Body.Close()
		return nil, errors.New("package response exceeds limit")
	}
	resp.Body = &budgetReader{source: resp.Body, owner: f, left: limit}
	if metadata && req.Method == http.MethodGet {
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		data, err = rewriteMetadata(target.Host, data)
		if err != nil {
			return nil, err
		}
		resp.Body = io.NopCloser(bytes.NewReader(data))
		resp.ContentLength = int64(len(data))
		resp.Header.Set("Content-Type", metadataContentType(target.Host))
	}
	return resp, nil
}

func metadataContentType(host string) string {
	if host == "pypi.org" {
		// pip deliberately rejects generic application/json for the Simple API.
		return "application/vnd.pypi.simple.v1+json"
	}
	return "application/json"
}

type budgetReader struct {
	source io.ReadCloser
	owner  *PackageFetcher
	left   int64
}

func (b *budgetReader) Read(p []byte) (int, error) {
	b.owner.mu.Lock()
	budget := min(b.left, b.owner.remaining)
	b.owner.mu.Unlock()
	if budget < 0 {
		return 0, errors.New("package download quota exceeded")
	}
	if int64(len(p)) > budget+1 {
		p = p[:budget+1]
	}
	n, err := b.source.Read(p)
	b.owner.mu.Lock()
	defer b.owner.mu.Unlock()
	if int64(n) > b.left || int64(n) > b.owner.remaining {
		return 0, errors.New("package download quota exceeded")
	}
	b.left -= int64(n)
	b.owner.remaining -= int64(n)
	return n, err
}
func (b *budgetReader) Close() error { return b.source.Close() }

func localPackageURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.RawQuery != "" {
		return "", errors.New("unapproved package file URL")
	}
	var route string
	switch u.Host {
	case "files.pythonhosted.org":
		route = "/pypi/files" + u.EscapedPath()
	case "registry.npmjs.org":
		route = "/npm" + u.EscapedPath()
	default:
		return "", errors.New("unapproved package file host")
	}
	if _, _, err := packageURL(route); err != nil {
		return "", err
	}
	if u.Fragment != "" {
		route += "#" + u.Fragment
	}
	return localBase + route, nil
}
func rewriteMetadata(host string, data []byte) ([]byte, error) {
	var document map[string]json.RawMessage
	if err := json.Unmarshal(data, &document); err != nil {
		return nil, errors.New("invalid package metadata")
	}
	if host == "pypi.org" {
		var files []map[string]json.RawMessage
		if err := json.Unmarshal(document["files"], &files); err != nil {
			return nil, errors.New("invalid Python package metadata")
		}
		for _, file := range files {
			var original string
			if err := json.Unmarshal(file["url"], &original); err != nil {
				return nil, err
			}
			local, err := localPackageURL(original)
			if err != nil {
				return nil, err
			}
			file["url"], _ = json.Marshal(local)
		}
		document["files"], _ = json.Marshal(files)
	} else {
		var versions map[string]map[string]json.RawMessage
		if err := json.Unmarshal(document["versions"], &versions); err != nil {
			return nil, errors.New("invalid Node package metadata")
		}
		for _, version := range versions {
			var dist map[string]json.RawMessage
			if err := json.Unmarshal(version["dist"], &dist); err != nil {
				return nil, err
			}
			var original string
			if err := json.Unmarshal(dist["tarball"], &original); err != nil {
				return nil, err
			}
			local, err := localPackageURL(original)
			if err != nil {
				return nil, err
			}
			dist["tarball"], _ = json.Marshal(local)
			version["dist"], _ = json.Marshal(dist)
		}
		document["versions"], _ = json.Marshal(versions)
	}
	out, err := json.Marshal(document)
	if err != nil {
		return nil, fmt.Errorf("package metadata could not be encoded")
	}
	return out, nil
}
