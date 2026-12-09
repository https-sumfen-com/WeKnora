package skillbundle

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type zipItem struct {
	name, body string
	mode       fs.FileMode
}

func archive(t *testing.T, items ...zipItem) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, item := range items {
		h := &zip.FileHeader{Name: item.name, Method: zip.Deflate}
		mode := item.mode
		if mode == 0 {
			mode = 0o644
		}
		h.SetMode(mode)
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(item.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestPublishedSnapshotsKeepAllFilesAndNormalizeWrapper(t *testing.T) {
	items := []zipItem{{name: "SKILL.md", body: "---\nname: demo\n---\nRead references/input.csv"}, {name: "scripts/main.py", body: "print('run')"}, {name: "references/input.csv", body: "value\n12\n"}, {name: "requirements.txt", body: "six==1.17.0\n"}}
	dir := t.TempDir()
	for _, item := range items {
		p := filepath.Join(dir, filepath.FromSlash(item.name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(item.body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var directoryOut bytes.Buffer
	directoryManifest, err := Directory(context.Background(), dir, &directoryOut, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	for _, wrapped := range []bool{false, true} {
		zipped := append([]zipItem(nil), items...)
		if wrapped {
			for i := range zipped {
				zipped[i].name = "demo/" + zipped[i].name
			}
		}
		source := archive(t, zipped...)
		var out bytes.Buffer
		m, err := ZIP(context.Background(), bytes.NewReader(source), int64(len(source)), &out, DefaultLimits())
		if err != nil {
			t.Fatal(err)
		}
		if m.SHA256 != directoryManifest.SHA256 || len(m.Files) != len(items) || !bytes.Equal(out.Bytes(), directoryOut.Bytes()) {
			t.Fatalf("directory and ZIP snapshots differ: %+v", m)
		}
	}
}

func TestPublishedZIPRejectsUnsafeEntriesBeforeReading(t *testing.T) {
	cases := map[string][]zipItem{
		"traversal": {{name: "../escape"}}, "alias": {{name: "a/../b"}},
		"absolute": {{name: "/absolute"}}, "backslash": {{name: `a\b`}},
		"drive": {{name: "C:/file"}}, "nul": {{name: "NUL.txt"}},
		"control": {{name: "bad\nname"}}, "trailing-dot": {{name: "a."}},
		"link":                 {{name: "link", body: "/etc/passwd", mode: os.ModeSymlink | 0o777}},
		"device":               {{name: "device", mode: os.ModeDevice | 0o600}},
		"duplicate":            {{name: "same"}, {name: "same"}},
		"case-conflict":        {{name: "same"}, {name: "SAME"}},
		"parent-case-conflict": {{name: "Data/a.csv"}, {name: "data/b.csv"}},
		"file-as-directory":    {{name: "data"}, {name: "data/input.csv"}},
		"nested-skill":         {{name: "nested/SKILL.md"}},
		"outside-wrapper":      {{name: "demo/SKILL.md"}, {name: "outside"}},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			items := append([]zipItem{{name: "SKILL.md", body: "body"}}, extra...)
			if name == "outside-wrapper" {
				items = extra
			}
			source := archive(t, items...)
			var out bytes.Buffer
			_, err := ZIP(context.Background(), bytes.NewReader(source), int64(len(source)), &out, DefaultLimits())
			if !errors.Is(err, ErrInvalid) || out.Len() != 0 {
				t.Fatalf("unsafe bundle not rejected before output: %v, bytes=%d", err, out.Len())
			}
		})
	}
}

func TestPublishedBundleLimitsCancellationAndContentDigest(t *testing.T) {
	source := archive(t, zipItem{name: "SKILL.md", body: "body"}, zipItem{name: "data.csv", body: strings.Repeat("x", 33)})
	limits := DefaultLimits()
	limits.FileBytes = 32
	var out bytes.Buffer
	if _, err := ZIP(context.Background(), bytes.NewReader(source), int64(len(source)), &out, limits); !errors.Is(err, ErrInvalid) {
		t.Fatal("per-file size was not enforced", err)
	}
	limits = DefaultLimits()
	limits.Files = 1
	if _, err := ZIP(context.Background(), bytes.NewReader(source), int64(len(source)), &out, limits); !errors.Is(err, ErrInvalid) {
		t.Fatal("file count was not enforced", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ZIP(ctx, bytes.NewReader(source), int64(len(source)), &out, DefaultLimits()); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation was ignored", err)
	}
	var previous string
	for _, content := range []string{"one", "two"} {
		src := archive(t, zipItem{name: "SKILL.md", body: "unchanged"}, zipItem{name: "data.csv", body: content})
		out.Reset()
		m, err := ZIP(context.Background(), bytes.NewReader(src), int64(len(src)), &out, DefaultLimits())
		if err != nil {
			t.Fatal(err)
		}
		if m.SHA256 == previous {
			t.Fatal("resource change did not change the full content digest")
		}
		previous = m.SHA256
	}
}
