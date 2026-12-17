package skillbridge

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/skillbundle"
)

func runtimeStaging(t *testing.T) RuntimeStaging {
	t.Helper()
	directory := t.TempDir()
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := skillbundle.NewLocalStore(directory, skillbundle.StoreLimits{ObjectBytes: 128 << 20, AccountBytes: 256 << 20, TotalBytes: 512 << 20}, func(context.Context) string { return "fixture" })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return func(ctx context.Context, limit int64) (*skillbundle.StagedFile, error) {
		return s.Stage(ctx, "runtime", "fixture-token", limit)
	}
}

type fixturePackageFetcher struct{ routes map[string][]byte }

func (f fixturePackageFetcher) Fetch(_ context.Context, r Request) (*http.Response, error) {
	data, ok := f.routes[r.Path]
	code := 200
	if !ok {
		code = 404
	}
	return &http.Response{StatusCode: code, Body: io.NopCloser(bytes.NewReader(data))}, nil
}

func runtimeTar(t *testing.T, headers []*tar.Header, contents []string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	w := tar.NewWriter(gz)
	for i, h := range headers {
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len(contents[i]))
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := io.WriteString(w, contents[i]); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func runtimePackage(name, version string, body []byte) RuntimePackage {
	sum := sha512.Sum512(body)
	return RuntimePackage{Name: name, Version: version, Integrity: "sha512-" + base64.StdEncoding.EncodeToString(sum[:]), Route: "/npm/" + name + "/-/" + name + "-" + version + ".tgz"}
}

func TestPrivateNodeRuntimeStreamsVerifiedToolchainOnly(t *testing.T) {
	node := runtimeTar(t, []*tar.Header{{Name: "package/bin/node", Mode: 0o755, Typeflag: tar.TypeReg}, {Name: "package/README.md", Typeflag: tar.TypeReg}}, []string{"ELF fixture", "not a runtime file"})
	npm := runtimeTar(t, []*tar.Header{{Name: "package/bin/npm-cli.js", Typeflag: tar.TypeReg}, {Name: "package/lib/cli.js", Typeflag: tar.TypeReg}}, []string{"npm fixture", "cli fixture"})
	lock := NodeRuntimeLock{Platform: "linux/amd64", Node: runtimePackage("node-linux-x64", "22.10.0", node), NPM: runtimePackage("npm", "10.9.0", npm)}
	fetcher := fixturePackageFetcher{map[string][]byte{lock.Node.Route: node, lock.NPM.Route: npm}}
	var result bytes.Buffer
	if err := WriteNodeRuntime(context.Background(), fetcher, lock, &result, runtimeStaging(t)); err != nil {
		t.Fatal(err)
	}
	reader := tar.NewReader(&result)
	found := map[string]bool{}
	for {
		h, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		found[h.Name] = true
		if h.Mode != 0o555 || h.Typeflag != tar.TypeReg || strings.Contains(h.Name, "README") {
			t.Fatal("unexpected runtime entry", h.Name)
		}
	}
	for _, name := range []string{"bin/node", "bin/npm", "lib/node_modules/npm/bin/npm-cli.js", "lib/node_modules/npm/lib/cli.js"} {
		if !found[name] {
			t.Fatal("missing runtime entry", name)
		}
	}
	lock.Node.Integrity = lock.NPM.Integrity
	if err := WriteNodeRuntime(context.Background(), fetcher, lock, io.Discard, runtimeStaging(t)); err == nil {
		t.Fatal("corrupted runtime accepted")
	}
}

func TestPrivateNodeRuntimeRejectsLinksTraversalAndUntrustedLocks(t *testing.T) {
	for _, header := range []*tar.Header{
		{Name: "package/../outside", Typeflag: tar.TypeReg},
		{Name: "package/bin/node", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"},
		{Name: "package/bin/node", Typeflag: tar.TypeLink, Linkname: "package/other"},
		{Name: "package/bin/node", Typeflag: tar.TypeFifo},
	} {
		body := runtimeTar(t, []*tar.Header{header}, []string{"bad"})
		pkg := runtimePackage("node-linux-x64", "22.10.0", body)
		var out bytes.Buffer
		left := int64(1 << 20)
		if err := writeRuntimePackage(context.Background(), fixturePackageFetcher{map[string][]byte{pkg.Route: body}}, pkg, tar.NewWriter(&out), &left, runtimeStaging(t)); err == nil {
			t.Fatal("unsafe runtime archive accepted", header.Name, header.Typeflag)
		}
	}
	if _, err := ResolveNodeRuntime(context.Background(), fixturePackageFetcher{}, "darwin/amd64"); err == nil {
		t.Fatal("unsupported platform accepted")
	}
	if _, err := runtimeIntegrity("sha1-abc"); err == nil {
		t.Fatal("weak or incomplete integrity accepted")
	}
}

func TestPrivateNodeRuntimeResolutionPinsStableExactRelease(t *testing.T) {
	pkg := runtimePackage("node-linux-x64", "22.10.0", []byte("fixture"))
	versions := map[string]any{}
	for _, version := range []string{"22.9.0", "22.10.0", "22.11.0-rc.1", "24.0.0"} {
		versions[version] = map[string]any{"dist": map[string]string{"tarball": localBase + "/npm/node-linux-x64/-/node-linux-x64-" + version + ".tgz", "integrity": pkg.Integrity}}
	}
	metadata, _ := json.Marshal(map[string]any{"versions": versions})
	result, err := resolveRuntimePackage(context.Background(), fixturePackageFetcher{map[string][]byte{"/npm/node-linux-x64": metadata}}, "node-linux-x64", 22)
	if err != nil || result.Version != "22.10.0" || result.Integrity != pkg.Integrity {
		t.Fatal(result, err)
	}
	for _, invalid := range []string{"22.1.0-beta", "22.01.0", "22.+1.0", "22.1", "22.1.0+build", "22.1.-1"} {
		if _, ok := stableVersion(invalid, 22); ok {
			t.Fatal("non-stable version accepted", invalid)
		}
	}
}
