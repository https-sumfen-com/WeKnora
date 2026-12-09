package skillbundle

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
)

func TestPrivateBuildFinalizationIsDurableAndGenerationScoped(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, StoreLimits{ObjectBytes: 64, AccountBytes: 256, TotalBytes: 512})
	a := context.WithValue(context.Background(), accountKey{}, "a")
	b := context.WithValue(context.Background(), accountKey{}, "b")
	old, err := s.Put(a, "v1", "prepared", strings.NewReader("unpublished"), "old")
	if err != nil {
		t.Fatal(err)
	}
	current, err := s.Put(a, "v1", "prepared", strings.NewReader("published"), "current")
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.Put(b, "v1", "prepared", strings.NewReader("other account"), "old")
	if err != nil {
		t.Fatal(err)
	}
	staged, err := s.Stage(a, "v1", "old", 32)
	if err != nil {
		t.Fatal(err)
	}
	defer staged.Close()
	if err := s.FinalizeBuild(a, "v1", "old", false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open(a, *old); !os.IsNotExist(err) {
		t.Fatal("unpublished object retained", err)
	}
	if err := s.FinalizeBuild(a, "v1", "current", true); err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		ctx    context.Context
		object *Object
	}{{a, current}, {b, other}} {
		f, err := s.Open(item.ctx, *item.object)
		if err != nil {
			t.Fatal("published/other-account object removed", err)
		}
		f.Close()
	}
	// A new process sees the fence too; a late old writer cannot resurrect data.
	reopened := newStore(t, root, s.limits)
	if _, err := reopened.Put(a, "v1", "prepared", strings.NewReader("late"), "old"); err == nil {
		t.Fatal("closed generation accepted a late artifact")
	}
	if _, err := reopened.Stage(a, "v1", "old", 8); err == nil {
		t.Fatal("closed generation accepted a late staging reservation")
	}
	retry, err := reopened.Put(a, "v1", "prepared", strings.NewReader("retry"), "retry")
	if err != nil {
		t.Fatal("a distinct retry generation was blocked", err)
	}
	f, err := reopened.Open(a, *retry)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	body, err := io.ReadAll(f)
	if err != nil || string(body) != "retry" {
		t.Fatal(string(body), err)
	}
	if err := reopened.FinalizeBuild(a, "v1", "old", false); err != nil {
		t.Fatal("finalization is not idempotent", err)
	}
}
