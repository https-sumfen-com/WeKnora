package skillbundle

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"testing"
)

func TestPrivateSnapshotFeedsWholeImmutableSourceWithoutPrebuiltEnvironments(t *testing.T) {
	input := archive(t, zipItem{name: "SKILL.md", body: "name: demo"}, zipItem{name: "scripts/main.py", body: "print('run')"}, zipItem{name: "references/input.csv", body: "cost\n125"})
	var canonical bytes.Buffer
	m, err := ZIP(context.Background(), bytes.NewReader(input), int64(len(input)), &canonical, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	source, err := OpenSnapshot(bytes.NewReader(canonical.Bytes()), int64(canonical.Len()), *m)
	if err != nil {
		t.Fatal(err)
	}
	if !source.HasExtension(".py") || !source.HasFile("references/input.csv") {
		t.Fatal("source resources lost")
	}
	var output bytes.Buffer
	if err := source.WriteTar(context.Background(), &output); err != nil {
		t.Fatal(err)
	}
	r := tar.NewReader(&output)
	count := 0
	for {
		_, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		count++
	}
	if count != 3 {
		t.Fatal("full source was not streamed", count)
	}
	broken := *m
	broken.SHA256 = "incorrect"
	if _, err := OpenSnapshot(bytes.NewReader(canonical.Bytes()), int64(canonical.Len()), broken); err == nil {
		t.Fatal("manifest tampering accepted")
	}
	input = archive(t, zipItem{name: "SKILL.md", body: "demo"}, zipItem{name: ".venv/bin/python", body: "prebuilt"})
	canonical.Reset()
	m, err = ZIP(context.Background(), bytes.NewReader(input), int64(len(input)), &canonical, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenSnapshot(bytes.NewReader(canonical.Bytes()), int64(canonical.Len()), *m); err == nil {
		t.Fatal("prebuilt runtime accepted")
	}
}
