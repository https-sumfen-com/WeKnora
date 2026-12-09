package skillbundle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func gcStore(t *testing.T) (*LocalStore, string, context.Context) {
	t.Helper()
	root := t.TempDir()
	return newStore(t, root, StoreLimits{ObjectBytes: 4096, AccountBytes: 16384, TotalBytes: 32768}), root,
		context.WithValue(context.Background(), accountKey{}, "owner-a")
}

func trackedSource(t *testing.T, s *LocalStore, ctx context.Context, version string) *SourceLease {
	t.Helper()
	lease, err := s.BeginSource(ctx, version)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(ctx, version, "source", strings.NewReader("private snapshot")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lease.Close() })
	return lease
}

func TestSourceCollectorHonorsLiveOSLeaseAndAge(t *testing.T) {
	s, root, ctx := gcStore(t)
	lease := trackedSource(t, s, ctx, "v1")
	// A separate store/FD must respect the installer even when its clock-based
	// age is arbitrarily old (a paused request is not an orphan).
	other := newStore(t, root, s.limits)
	called := 0
	retain := func(context.Context, string, string, time.Time) (bool, error) { called++; return false, nil }
	now := time.Now().Add(48 * time.Hour)
	n, _, err := other.CollectSources(context.Background(), now, 24*time.Hour, 25, retain)
	if err != nil || n != 0 || called != 0 {
		t.Fatalf("live installer collected: %d %d %v", n, called, err)
	}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	n, _, err = other.CollectSources(context.Background(), time.Now(), 24*time.Hour, 25, retain)
	if err != nil || n != 0 || called != 0 {
		t.Fatal("young source collected", n, called, err)
	}
	n, size, err := other.CollectSources(context.Background(), now, 24*time.Hour, 25, retain)
	if err != nil || n != 1 || size <= int64(len("private snapshot")) || called != 1 {
		t.Fatal("orphan collection failed", n, size, called, err)
	}
	owner, _ := s.scope(ctx)
	if _, err := os.Stat(filepath.Join(root, owner)); err != nil {
		t.Fatal("collector must not remove account directory", err)
	}
	if _, err := os.Stat(filepath.Join(root, owner, "v1")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("version directory remains", err)
	}
}

func TestSourceCollectorRetainsOtherAccountAndUnknownLegacy(t *testing.T) {
	s, _, a := gcStore(t)
	b := context.WithValue(context.Background(), accountKey{}, "owner-b")
	for _, ctx := range []context.Context{a, b} {
		if err := trackedSource(t, s, ctx, "v1").Close(); err != nil {
			t.Fatal(err)
		}
	}
	legacy, err := s.Put(a, "legacy", "source", strings.NewReader("untracked"))
	if err != nil {
		t.Fatal(err)
	}
	n, _, err := s.CollectSources(context.Background(), time.Now().Add(48*time.Hour), 24*time.Hour, 25,
		func(_ context.Context, owner, version string, _ time.Time) (bool, error) {
			return owner != "owner-a", nil
		})
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if reader, err := s.Open(a, *legacy); err != nil {
		t.Fatal("legacy snapshot removed", err)
	} else {
		reader.Close()
	}
	if _, err := s.BeginSource(b, "v1"); !errors.Is(err, ErrImmutable) {
		t.Fatal("UUID reused", err)
	}
	reader, err := s.root.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	reader.Close()
}

func TestSourceCollectorFailsClosedBeforeDeletingAnyUnknownFile(t *testing.T) {
	for _, variant := range []string{"unknown-entry", "corrupt-receipt", "wrong-owner", "database-error"} {
		t.Run(variant, func(t *testing.T) {
			s, root, a := gcStore(t)
			if err := trackedSource(t, s, a, "v1").Close(); err != nil {
				t.Fatal(err)
			}
			owner, _ := s.scope(a)
			versionDir := filepath.Join(root, owner, "v1")
			switch variant {
			case "unknown-entry":
				if err := os.Mkdir(filepath.Join(versionDir, "unexpected"), 0700); err != nil {
					t.Fatal(err)
				}
			case "corrupt-receipt":
				if err := os.WriteFile(filepath.Join(versionDir, sourceLeaseName), []byte("bad"), 0600); err != nil {
					t.Fatal(err)
				}
			case "wrong-owner":
				if err := os.WriteFile(filepath.Join(versionDir, sourceLeaseName), []byte(`{"format":1,"owner":"owner-b","version":"v1"}`), 0600); err != nil {
					t.Fatal(err)
				}
			}
			_, _, err := s.CollectSources(context.Background(), time.Now().Add(48*time.Hour), 24*time.Hour, 25,
				func(context.Context, string, string, time.Time) (bool, error) {
					if variant == "database-error" {
						return false, errors.New("unavailable")
					}
					return false, nil
				})
			if err == nil {
				t.Fatal("unsafe collection accepted")
			}
			if _, err := os.Stat(filepath.Join(versionDir, "source.blob")); err != nil {
				t.Fatal("source lost on failure", err)
			}
		})
	}
}

func TestSourceCollectorBoundedCursorAndDiscard(t *testing.T) {
	s, root, a := gcStore(t)
	for _, v := range []string{"v1", "v2", "v3"} {
		if err := trackedSource(t, s, a, v).Close(); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 3; i++ {
		n, _, err := s.CollectSources(context.Background(), time.Now().Add(48*time.Hour), 24*time.Hour, 1,
			func(context.Context, string, string, time.Time) (bool, error) { return false, nil })
		if err != nil || n != 1 {
			t.Fatal(i, n, err)
		}
	}
	lease := trackedSource(t, s, a, "unqueued")
	if err := lease.Discard(a); err != nil {
		t.Fatal(err)
	}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	owner, _ := s.scope(a)
	if _, err := os.Stat(filepath.Join(root, owner, "unqueued")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	// Failure before Queue must not leave a corrupt or empty reservation.
	s.freeBytes = func(*os.Root) (uint64, error) { return 0, nil }
	if _, err := s.BeginSource(a, "no-space"); !errors.Is(err, ErrQuota) {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, owner, "no-space")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("partial receipt leaked", err)
	}
}
