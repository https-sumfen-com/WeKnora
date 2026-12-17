package skillbundle

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
)

func preparedFixture(t *testing.T, headers ...*tar.Header) []byte {
	t.Helper()
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	for _, h := range headers {
		if h.Typeflag == tar.TypeReg {
			h.Size = 4
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := io.WriteString(w, "data"); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestPrivatePreparedArtifactKeepsVerifiedInternalLinksAndStripsPrivilege(t *testing.T) {
	in := preparedFixture(t,
		&tar.Header{Name: "demo/node_modules/.bin/run", Typeflag: tar.TypeSymlink, Linkname: "../pkg/bin.js"},
		&tar.Header{Name: "demo/SKILL.md", Typeflag: tar.TypeReg, Mode: 0o666, Uid: 9999, Gid: 9999},
		&tar.Header{Name: "demo/node_modules/pkg/bin.js", Typeflag: tar.TypeReg, Mode: 0o6755, Uid: 9999},
		&tar.Header{Name: "demo/.venv/lib64", Typeflag: tar.TypeSymlink, Linkname: "lib"},
		&tar.Header{Name: "demo/.venv/lib", Typeflag: tar.TypeDir, Mode: 0o777},
	)
	var out bytes.Buffer
	m, err := NormalizePrepared(context.Background(), bytes.NewReader(in), &out, "demo")
	if err != nil || m.TotalBytes != 8 {
		t.Fatal(m, err)
	}
	normalized := append([]byte(nil), out.Bytes()...)
	r := tar.NewReader(&out)
	linksStarted := false
	for {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Uid != 0 || h.Gid != 0 || h.Mode&0o7000 != 0 || len(h.PAXRecords) != 0 {
			t.Fatal("container ownership or privilege metadata escaped normalization", h)
		}
		if h.Typeflag == tar.TypeSymlink {
			linksStarted = true
		} else if linksStarted {
			t.Fatal("a file was emitted after symlinks")
		}
	}
	again, err := NormalizePrepared(context.Background(), bytes.NewReader(normalized), io.Discard, "")
	if err != nil || again.SHA256 != m.SHA256 {
		t.Fatal("normalized artifact did not revalidate identically", again, err)
	}
}

func TestPrivatePreparedArtifactRejectsHostLinksCyclesAndAliasWrites(t *testing.T) {
	for _, extra := range [][]*tar.Header{
		{{Name: "demo/link", Typeflag: tar.TypeSymlink, Linkname: "/usr/bin/python"}},
		{{Name: "demo/link", Typeflag: tar.TypeSymlink, Linkname: "../outside"}},
		{{Name: "demo/link", Typeflag: tar.TypeSymlink, Linkname: "missing"}},
		{{Name: "demo/a", Typeflag: tar.TypeSymlink, Linkname: "b"}, {Name: "demo/b", Typeflag: tar.TypeSymlink, Linkname: "a"}},
		{{Name: "demo/a", Typeflag: tar.TypeSymlink, Linkname: "SKILL.md"}, {Name: "demo/a/file", Typeflag: tar.TypeReg}},
		{{Name: "demo/hard", Typeflag: tar.TypeLink, Linkname: "SKILL.md"}},
		{{Name: "demo/device", Typeflag: tar.TypeChar}},
		{{Name: "demo/../outside", Typeflag: tar.TypeReg}},
		{{Name: "other/file", Typeflag: tar.TypeReg}},
		{{Name: "demo/skill.md", Typeflag: tar.TypeReg}},
		{{Name: "demo/SKILL.md", Typeflag: tar.TypeReg}},
		// Cleaning a/../../.. before following a -> . would hide the escape.
		{{Name: "demo/inner/a", Typeflag: tar.TypeSymlink, Linkname: "."}, {Name: "demo/inner/b", Typeflag: tar.TypeSymlink, Linkname: "a/../../SKILL.md"}},
	} {
		headers := append([]*tar.Header{{Name: "demo/SKILL.md", Typeflag: tar.TypeReg}}, extra...)
		in := preparedFixture(t, headers...)
		if _, err := NormalizePrepared(context.Background(), bytes.NewReader(in), io.Discard, "demo"); err == nil {
			t.Fatal("unsafe prepared archive accepted", extra)
		}
	}
}

func TestPrivatePreparedArtifactCancellationAndSizeFailBeforeExecution(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NormalizePrepared(ctx, strings.NewReader(""), io.Discard, ""); err == nil {
		t.Fatal("cancelled preparation accepted")
	}
	var large bytes.Buffer
	w := tar.NewWriter(&large)
	if err := w.WriteHeader(&tar.Header{Name: "SKILL.md", Typeflag: tar.TypeReg, Size: (256 << 20) + 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := NormalizePrepared(context.Background(), &large, io.Discard, ""); err == nil {
		t.Fatal("oversized header accepted")
	}
}

func TestPythonSourcePhaseExportsOnlyDependencySourcesOrWheels(t *testing.T) {
	for _, file := range []string{"python/requirements.txt", "python/source-plan.json", "python-sources/" + strings.Repeat("a", 64) + ".tar.gz", "build-wheels/setuptools-1-py3-none-any.whl"} {
		in := preparedFixture(t, &tar.Header{Name: "workspace/" + file, Typeflag: tar.TypeReg})
		if _, err := NormalizePythonSourceDownloads(context.Background(), bytes.NewReader(in), io.Discard); err != nil {
			t.Fatal(file, err)
		}
	}
	for _, file := range []string{"SKILL.md", "references/private.csv", "scripts/setup.py", "python-sources/unknown.tar.gz", "node_modules/evil.js", "python/../../escape"} {
		in := preparedFixture(t, &tar.Header{Name: "workspace/" + file, Typeflag: tar.TypeReg})
		if _, err := NormalizePythonSourceDownloads(context.Background(), bytes.NewReader(in), io.Discard); err == nil {
			t.Fatal("source phase exported skill data", file)
		}
	}
	for _, file := range []string{"wheels/demo-1-py3-none-any.whl", "python/source-plan.json", "wheels/setup.py", "wheels/nested/demo.whl"} {
		in := preparedFixture(t, &tar.Header{Name: "workspace/" + file, Typeflag: tar.TypeReg})
		_, err := NormalizeBuiltPythonWheels(context.Background(), bytes.NewReader(in), io.Discard)
		if (err == nil) != (file == "wheels/demo-1-py3-none-any.whl") {
			t.Fatal("built wheel boundary", file, err)
		}
	}
}

func TestPrivateDownloadArchiveContainsOnlyDeclarationsAndPublicCaches(t *testing.T) {
	valid := preparedFixture(t, &tar.Header{Name: "workspace/wheels/six.whl", Typeflag: tar.TypeReg}, &tar.Header{Name: "workspace/node/package-lock.json", Typeflag: tar.TypeReg}, &tar.Header{Name: "workspace/npm-cache/_cacache/content-v2/hash", Typeflag: tar.TypeReg})
	_, err := NormalizeDownloads(context.Background(), bytes.NewReader(valid), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []*tar.Header{
		{Name: "workspace/references/input.csv", Typeflag: tar.TypeReg},
		{Name: "workspace/SKILL.md", Typeflag: tar.TypeReg},
		{Name: "workspace/node/node_modules/pkg/index.js", Typeflag: tar.TypeReg},
		{Name: "workspace/npm-cache/link", Typeflag: tar.TypeSymlink, Linkname: "../node/package.json"},
		{Name: "workspace/wheels/pkg.tar.gz", Typeflag: tar.TypeReg},
	} {
		data := preparedFixture(t, bad)
		if _, err := NormalizeDownloads(context.Background(), bytes.NewReader(data), io.Discard); err == nil {
			t.Fatal("non-declaration source data crossed the cache boundary", bad.Name)
		}
	}
}
