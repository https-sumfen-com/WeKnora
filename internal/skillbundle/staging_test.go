package skillbundle

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestPrivateStagingReservesQuotaAcrossProcessesWithoutHoldingLock(t *testing.T) {
	root := t.TempDir()
	limits := StoreLimits{ObjectBytes: 8, AccountBytes: 16, TotalBytes: 32}
	s := newStore(t, root, limits)
	other := newStore(t, root, limits)
	a := context.WithValue(context.Background(), accountKey{}, "a")
	f, err := s.Stage(a, "v1", "token-a", 8)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	second, err := other.Stage(a, "v1", "token-b", 8)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { second.Close() })
	if _, err := other.Put(a, "v2", "source", strings.NewReader("x")); !errors.Is(err, ErrQuota) {
		t.Fatal("pending task reservations were not counted", err)
	}
	if _, err := f.Write([]byte("body")); err != nil {
		t.Fatal(err)
	}
	r, err := f.Seal()
	if err != nil {
		t.Fatal(err)
	}
	if _, writable := r.(io.Writer); writable {
		t.Fatal("sealed reader exposes quota-bypassing writes")
	}
	body, err := io.ReadAll(r)
	if err != nil || string(body) != "body" {
		t.Fatal(string(body), err)
	}
	if _, err := other.Put(a, "v2", "source", strings.NewReader("1234")); err != nil {
		t.Fatal("unused reservation was not released", err)
	}
	if _, err := f.Write([]byte("late")); err == nil {
		t.Fatal("sealed staging file is writable")
	}
}

func TestPrivateStagingCleanupIsAccountVersionAndGenerationScoped(t *testing.T) {
	s := newStore(t, t.TempDir(), StoreLimits{ObjectBytes: 16, AccountBytes: 32, TotalBytes: 64})
	a := context.WithValue(context.Background(), accountKey{}, "a")
	b := context.WithValue(context.Background(), accountKey{}, "b")
	old, err := s.Stage(a, "v1", "old", 8)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	current, err := s.Stage(a, "v1", "current", 8)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	if _, err := current.Write([]byte("current")); err != nil {
		t.Fatal(err)
	}
	if err := s.CleanupStaging(b, "v1", "current"); err != nil {
		t.Fatal(err)
	}
	if err := s.CleanupStaging(a, "v1", "old"); err != nil {
		t.Fatal(err)
	}
	r, err := current.Seal()
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(r)
	if err != nil || string(body) != "current" {
		t.Fatal(string(body), err)
	}
	if err := s.CleanupStaging(a, "../escape", "current"); err == nil {
		t.Fatal("unsafe cleanup target accepted")
	}
}

func TestPrivateStagingCancellationAndWriteBudget(t *testing.T) {
	s := newStore(t, t.TempDir(), StoreLimits{ObjectBytes: 16, AccountBytes: 32, TotalBytes: 64})
	a := context.WithValue(context.Background(), accountKey{}, "a")
	ctx, cancel := context.WithCancel(a)
	f, err := s.Stage(ctx, "v1", "current", 4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte("too large")); !errors.Is(err, ErrQuota) {
		t.Fatal(err)
	}
	cancel()
	if _, err := f.Write([]byte("x")); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := f.Seal(); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal("cancelled reservation not cleaned", err)
	}
	if err := f.Close(); err != nil {
		t.Fatal("close not idempotent", err)
	}
}
