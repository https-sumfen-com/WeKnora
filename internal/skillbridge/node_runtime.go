package skillbridge

// Optional private Node toolchain for the deployed Python-only base image.
// It is assembled as an account-owned artifact, not installed on the host or
// committed to a shared image. Only registry packages enter this bootstrap;
// neither their lifecycle scripts nor their binaries execute in the controller.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/skillbundle"
)

type RuntimePackage struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	Integrity string `json:"integrity"`
	Route     string `json:"route"`
}

type NodeRuntimeLock struct {
	Platform string         `json:"platform"`
	Node     RuntimePackage `json:"node"`
	NPM      RuntimePackage `json:"npm"`
}

type RuntimeStaging func(context.Context, int64) (*skillbundle.StagedFile, error)

// ResolveNodeRuntime chooses stable releases from fixed major lines once;
// subsequent builds use the persisted exact versions/integrities. Node 22 is
// the major used by docker/Dockerfile.sandbox, npm 10 supports this runtime.
func ResolveNodeRuntime(ctx context.Context, fetcher Fetcher, platform string) (NodeRuntimeLock, error) {
	if platform != "linux/amd64" {
		return NodeRuntimeLock{}, errors.New("private Node runtime is not supported on this platform")
	}
	node, err := resolveRuntimePackage(ctx, fetcher, "node-linux-x64", 22)
	if err != nil {
		return NodeRuntimeLock{}, err
	}
	npm, err := resolveRuntimePackage(ctx, fetcher, "npm", 10)
	if err != nil {
		return NodeRuntimeLock{}, err
	}
	return NodeRuntimeLock{Platform: platform, Node: node, NPM: npm}, nil
}

func stableVersion(value string, major int) ([3]int, bool) {
	var version [3]int
	parts := strings.Split(value, ".")
	if len(parts) != 3 {
		return version, false
	}
	for i, part := range parts {
		if part == "" || (len(part) > 1 && part[0] == '0') {
			return version, false
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return version, false
			}
		}
		n, err := strconv.Atoi(part)
		if err != nil || n > 1_000_000 {
			return version, false
		}
		version[i] = n
	}
	return version, version[0] == major
}

func resolveRuntimePackage(ctx context.Context, fetcher Fetcher, name string, major int) (RuntimePackage, error) {
	response, err := fetcher.Fetch(ctx, Request{Method: http.MethodGet, Path: "/npm/" + name})
	if err != nil {
		return RuntimePackage{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return RuntimePackage{}, errors.New("private Node runtime metadata is unavailable")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, (8<<20)+1))
	if err != nil || len(data) > 8<<20 {
		return RuntimePackage{}, errors.New("private Node runtime metadata exceeds limit")
	}
	var document struct {
		Versions map[string]struct {
			Dist struct {
				Tarball   string `json:"tarball"`
				Integrity string `json:"integrity"`
			} `json:"dist"`
		} `json:"versions"`
	}
	if json.Unmarshal(data, &document) != nil {
		return RuntimePackage{}, errors.New("invalid private Node runtime metadata")
	}
	var best [3]int
	var result RuntimePackage
	for value, metadata := range document.Versions {
		version, valid := stableVersion(value, major)
		if !valid || (result.Version != "" && (version[1] < best[1] || (version[1] == best[1] && version[2] <= best[2]))) {
			continue
		}
		u, err := url.Parse(metadata.Dist.Tarball)
		expectedPath := "/npm/" + name + "/-/" + name + "-" + value + ".tgz"
		if err != nil || u.Scheme != "http" || u.Host != "127.0.0.1:8080" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != expectedPath {
			return RuntimePackage{}, errors.New("invalid private Node runtime source")
		}
		if _, err := runtimeIntegrity(metadata.Dist.Integrity); err != nil {
			return RuntimePackage{}, err
		}
		best, result = version, RuntimePackage{Name: name, Version: value, Integrity: metadata.Dist.Integrity, Route: expectedPath}
	}
	if result.Version == "" {
		return result, errors.New("supported private Node runtime release was not found")
	}
	return result, nil
}

func runtimeIntegrity(value string) ([]byte, error) {
	if !strings.HasPrefix(value, "sha512-") {
		return nil, errors.New("private Node runtime requires SHA-512 integrity")
	}
	sum, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, "sha512-"))
	if err != nil || len(sum) != sha512.Size {
		return nil, errors.New("invalid private Node runtime integrity")
	}
	return sum, nil
}

// WriteNodeRuntime streams a safe toolchain tar. The caller MUST discard all
// output on error and may only execute anything after successful verification.
// The tar root is relative; the caller selects the private task/skill directory.
func WriteNodeRuntime(ctx context.Context, fetcher Fetcher, lock NodeRuntimeLock, destination io.Writer, staging RuntimeStaging) error {
	if staging == nil || lock.Platform != "linux/amd64" || lock.Node.Name != "node-linux-x64" || lock.NPM.Name != "npm" {
		return errors.New("invalid private Node runtime lock")
	}
	w := tar.NewWriter(destination)
	left := int64(192 << 20)
	for _, pkg := range []RuntimePackage{lock.Node, lock.NPM} {
		if err := writeRuntimePackage(ctx, fetcher, pkg, w, &left, staging); err != nil {
			return err
		}
	}
	shim := []byte("#!/bin/sh\nexec \"$(dirname \"$0\")/node\" \"$(dirname \"$0\")/../lib/node_modules/npm/bin/npm-cli.js\" \"$@\"\n")
	if err := w.WriteHeader(&tar.Header{Name: "bin/npm", Mode: 0o555, Size: int64(len(shim)), Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	if _, err := w.Write(shim); err != nil {
		return err
	}
	return w.Close()
}

func writeRuntimePackage(ctx context.Context, fetcher Fetcher, pkg RuntimePackage, w *tar.Writer, left *int64, staging RuntimeStaging) error {
	major := 22
	if pkg.Name == "npm" {
		major = 10
	}
	if _, valid := stableVersion(pkg.Version, major); !valid || pkg.Route != "/npm/"+pkg.Name+"/-/"+pkg.Name+"-"+pkg.Version+".tgz" {
		return errors.New("invalid private Node runtime package")
	}
	expected, err := runtimeIntegrity(pkg.Integrity)
	if err != nil {
		return err
	}
	resp, err := fetcher.Fetch(ctx, Request{Method: "GET", Path: pkg.Route})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("private Node runtime package is unavailable")
	}
	hash := sha512.New()
	// Download and verify BEFORE expansion. Streaming HTTPS directly into a
	// CPU-limited container ties HTTP body deadlines to tar extraction and can
	// turn extraction back-pressure into a misleading network timeout. Only a
	// bounded, private data file is created here; nothing is executed on host.
	// The reservation shares the account/platform quota and disk safety floor.
	spool, err := staging(ctx, 64<<20)
	if err != nil {
		return errors.New("private Node staging directory unavailable")
	}
	defer spool.Close()
	n, err := io.Copy(io.MultiWriter(spool, hash), &runtimeLimitReader{reader: resp.Body, left: 64 << 20})
	if err != nil {
		return fmt.Errorf("private Node package download interrupted after %d bytes: %w", n, err)
	}
	if !bytes.Equal(hash.Sum(nil), expected) {
		return errors.New("private Node runtime package integrity verification failed")
	}
	completed, err := spool.Seal()
	if err != nil {
		return err
	}
	gz, err := gzip.NewReader(completed)
	if err != nil {
		return errors.New("invalid private Node runtime archive")
	}
	defer gz.Close()
	// Limit decompressed bytes too, including skipped entries and tar padding.
	bounded := &runtimeLimitReader{reader: gz, left: 224 << 20}
	r := tar.NewReader(bounded)
	seen := make(map[string]bool)
	found := false
	for count := 0; ; count++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil || count >= 20_000 {
			return errors.New("invalid or oversized private Node runtime archive")
		}
		name := strings.TrimSuffix(h.Name, "/")
		if name == "package" && h.Typeflag == tar.TypeDir {
			continue
		}
		if !skillbundle.SafePath(name) || !strings.HasPrefix(name, "package/") || (h.Typeflag != tar.TypeDir && h.Typeflag != tar.TypeReg) || h.Linkname != "" {
			return errors.New("unsafe private Node runtime archive entry")
		}
		for key := range h.PAXRecords {
			if key != "path" && key != "mtime" && key != "atime" && key != "ctime" {
				return errors.New("unsupported private Node runtime archive metadata")
			}
		}
		if seen[strings.ToLower(name)] {
			return errors.New("duplicate private Node runtime entry")
		}
		seen[strings.ToLower(name)] = true
		if h.Typeflag == tar.TypeDir {
			continue
		}
		var out string
		if pkg.Name == "node-linux-x64" {
			if name != "package/bin/node" {
				continue
			}
			out, found = "bin/node", true
		} else {
			out = "lib/node_modules/npm/" + strings.TrimPrefix(name, "package/")
			if name == "package/bin/npm-cli.js" {
				found = true
			}
		}
		if h.Size < 0 || h.Size > *left {
			return errors.New("private Node runtime expanded limit exceeded")
		}
		*left -= h.Size
		if err := w.WriteHeader(&tar.Header{Name: out, Mode: 0o555, Size: h.Size, Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		if _, err := io.CopyN(w, r, h.Size); err != nil {
			return err
		}
	}
	// Drain through the gzip trailer too, not merely tar.Reader's end marker.
	if _, err := io.Copy(io.Discard, bounded); err != nil {
		return err
	}
	if !found {
		return errors.New("private Node runtime archive has no executable entry point")
	}
	return nil
}

type runtimeLimitReader struct {
	reader io.Reader
	left   int64
}

func (r *runtimeLimitReader) Read(p []byte) (int, error) {
	if r.left < 0 {
		return 0, errors.New("private Node runtime decompression limit exceeded")
	}
	if int64(len(p)) > r.left+1 {
		p = p[:r.left+1]
	}
	n, err := r.reader.Read(p)
	r.left -= int64(n)
	if r.left < 0 {
		return 0, errors.New("private Node runtime decompression limit exceeded")
	}
	return n, err
}
