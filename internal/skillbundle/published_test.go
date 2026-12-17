package skillbundle

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPublishedMarketOnlyResolvesRegisteredDirectoryOrZIP(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "skills", "directory")
	if err := os.MkdirAll(filepath.Join(dir, "references"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("body"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "references", "input.csv"), []byte("reference"), 0o600); err != nil {
		t.Fatal(err)
	}
	source := archive(t, zipItem{name: "wrapped/SKILL.md", body: "body"}, zipItem{name: "wrapped/references/input.csv", body: "reference"})
	if err := os.WriteFile(filepath.Join(root, "skills", "zipped.zip"), source, 0o600); err != nil {
		t.Fatal(err)
	}
	var previous string
	for _, item := range []struct{ id, kind string }{{"directory", "dir"}, {"zipped", "zip"}} {
		var out bytes.Buffer
		m, kind, err := Published(context.Background(), root, item.id, &out, DefaultLimits())
		if err != nil || kind != item.kind {
			t.Fatal(kind, err)
		}
		if len(m.Files) != 2 || (previous != "" && previous != m.SHA256) {
			t.Fatal("published resources were not preserved consistently")
		}
		previous = m.SHA256
	}
	for _, id := range []string{"../outside", "/absolute", "https://example.com/a.zip", `a\b`, "directory.zip/../../outside"} {
		var out bytes.Buffer
		if _, _, err := Published(context.Background(), root, id, &out, DefaultLimits()); !errors.Is(err, ErrInvalid) || out.Len() != 0 {
			t.Fatal("unpublished path accepted", id, err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "skills", "directory.zip"), source, 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, _, err := Published(context.Background(), root, "directory", &out, DefaultLimits()); !errors.Is(err, ErrInvalid) {
		t.Fatal("ambiguous source accepted", err)
	}
}

func TestPublishedRepositoryInstructionPackageRemainsCompatible(t *testing.T) {
	var out bytes.Buffer
	m, kind, err := Published(context.Background(), filepath.Join("..", "..", "marketplace"), "crop-calendar-planner", &out, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	if kind != "dir" || len(m.Files) == 0 || out.Len() == 0 {
		t.Fatal("existing market package could not be snapshotted")
	}
}
