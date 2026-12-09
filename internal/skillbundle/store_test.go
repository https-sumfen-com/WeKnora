package skillbundle

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type accountKey struct{}

func testAccount(ctx context.Context) string {
	owner, _ := ctx.Value(accountKey{}).(string)
	return owner
}

func newStore(t *testing.T, root string, limits StoreLimits) *LocalStore {
	t.Helper()
	// testing.TempDir's numbered child may be 0755 beneath a private parent.
	// Production requires the configured store itself to be 0700.
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := NewLocalStore(root, limits, testAccount)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestPrivateStoreReservesDiskHeadroomAndDiscardsInterruptedWrites(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, StoreLimits{ObjectBytes: 32, AccountBytes: 64, TotalBytes: 128, MinFreeBytes: 100})
	ctx := context.WithValue(context.Background(), accountKey{}, "a")
	calls := 0
	s.freeBytes = func(*os.Root) (uint64, error) {
		calls++
		if calls == 1 {
			return 101, nil
		}
		return 100, nil // Another service consumes space after initial admission.
	}
	if _, err := s.Put(ctx, "interrupted", "source", strings.NewReader("content")); !errors.Is(err, ErrQuota) {
		t.Fatal("disk safety floor not enforced during write", err)
	}
	if err := filepath.WalkDir(root, func(name string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasSuffix(name, ".blob") || strings.HasPrefix(d.Name(), ".pending-") {
			t.Fatal("failed write left a visible or pending artifact", d.Name())
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	s.freeBytes = func(*os.Root) (uint64, error) { return 200, nil }
	if _, err := s.Put(ctx, "recovered", "source", strings.NewReader("content")); err != nil {
		t.Fatal("store did not recover after space became available", err)
	}
}

func TestPrivateStoreBuildAttemptsCannotPoisonEachOthersImmutableResult(t *testing.T) {
	s := newStore(t, t.TempDir(), StoreLimits{ObjectBytes: 32, AccountBytes: 64, TotalBytes: 128})
	ctx := context.WithValue(context.Background(), accountKey{}, "a")
	old, err := s.Put(ctx, "version", "prepared", strings.NewReader("cancelled result"), "old-token")
	if err != nil {
		t.Fatal(err)
	}
	current, err := s.Put(ctx, "version", "prepared", strings.NewReader("new verified result"), "current-token")
	if err != nil {
		t.Fatal("old orphan must not make a retry's object permanently immutable", err)
	}
	if err := s.Delete(ctx, *old); err != nil {
		t.Fatal(err)
	}
	reader, err := s.Open(ctx, *current)
	if err != nil {
		t.Fatal("cleanup of old generation touched current generation", err)
	}
	defer reader.Close()
	body, err := io.ReadAll(reader)
	if err != nil || string(body) != "new verified result" {
		t.Fatal(string(body), err)
	}
	if _, err := s.Put(ctx, "version", "source", strings.NewReader("source"), "not-allowed"); err == nil {
		t.Fatal("source must remain immutable across attempts")
	}
}

func TestPrivateStoreAccountIsolationImmutableAndVerifiedRead(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, StoreLimits{ObjectBytes: 32, AccountBytes: 64, TotalBytes: 128})
	a := context.WithValue(context.Background(), accountKey{}, "a")
	b := context.WithValue(context.Background(), accountKey{}, "b")
	if _, err := s.Put(context.Background(), "v1", "source", strings.NewReader("private")); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	ref, err := s.Put(a, "v1", "source", strings.NewReader("private"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open(b, *ref); err == nil {
		t.Fatal("other account read the artifact")
	}
	if err := s.Delete(b, *ref); err != nil {
		t.Fatal(err)
	}
	reader, err := s.Open(a, *ref)
	if err != nil {
		t.Fatal(err)
	}
	content, err := io.ReadAll(reader)
	reader.Close()
	if err != nil || string(content) != "private" {
		t.Fatal("original artifact lost", err)
	}
	if _, err := s.Put(a, "v1", "source", strings.NewReader("replaced")); !errors.Is(err, ErrImmutable) {
		t.Fatal("version replaced", err)
	}
	if _, err := s.Put(a, "v1", "source", strings.NewReader("private")); err != nil {
		t.Fatal("retry not idempotent", err)
	}
	ownerHash := sha256.Sum256([]byte("a"))
	p := filepath.Join(root, hex.EncodeToString(ownerHash[:]), "v1", "source.blob")
	if err := os.WriteFile(p, []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if reader, err := s.Open(a, *ref); err == nil || reader != nil {
		t.Fatal("corrupt bytes exposed before verification")
	}
}

func TestPrivateStoreQuotasAreSharedBetweenStoreInstances(t *testing.T) {
	root := t.TempDir()
	limits := StoreLimits{ObjectBytes: 16, AccountBytes: 16, TotalBytes: 16}
	first, second := newStore(t, root, limits), newStore(t, root, limits)
	a := context.WithValue(context.Background(), accountKey{}, "a")
	var wg sync.WaitGroup
	errorsOut := make(chan error, 2)
	for i, store := range []*LocalStore{first, second} {
		wg.Add(1)
		go func(i int, store *LocalStore) {
			defer wg.Done()
			_, err := store.Put(a, []string{"v1", "v2"}[i], "source", bytes.NewReader(make([]byte, 16)))
			errorsOut <- err
		}(i, store)
	}
	wg.Wait()
	close(errorsOut)
	success, rejected := 0, 0
	for err := range errorsOut {
		if err == nil {
			success++
		} else if errors.Is(err, ErrQuota) {
			rejected++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || rejected != 1 {
		t.Fatalf("quota race: success=%d rejected=%d", success, rejected)
	}
	for _, version := range []string{"v1", "v2"} {
		if _, err := first.Put(a, version, "source", bytes.NewReader(make([]byte, 16))); err == nil {
			return
		}
	}
	t.Fatal("existing immutable object could not be retried at full quota")
}

func TestPrivateStoreRejectsInvalidPathsAndCleansPartialWrites(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, StoreLimits{ObjectBytes: 16, AccountBytes: 32, TotalBytes: 64})
	a := context.WithValue(context.Background(), accountKey{}, "a")
	for _, version := range []string{"../v", "/v", `v\x`, "v:stream", ""} {
		if _, err := s.Put(a, version, "source", strings.NewReader("x")); err == nil {
			t.Fatal("unsafe version accepted", version)
		}
	}
	if _, err := s.Put(a, "v1", "../../source", strings.NewReader("x")); err == nil {
		t.Fatal("unsafe object kind accepted")
	}
	if _, err := s.Put(a, "v1", "source", strings.NewReader(strings.Repeat("x", 17))); !errors.Is(err, ErrQuota) {
		t.Fatal(err)
	}
	if err := filepath.WalkDir(root, func(name string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.Contains(d.Name(), ".pending-") || d.Name() == "source.blob" {
			t.Fatal("partial object survived", name)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(a)
	cancel()
	if _, err := s.Put(ctx, "v1", "source", strings.NewReader("x")); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestPrivateStoreQuotaLockRespectsDeadline(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root, StoreLimits{ObjectBytes: 16, AccountBytes: 32, TotalBytes: 64})
	lock, err := s.root.OpenFile(".quota.lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := lockStore(context.Background(), lock); err != nil {
		t.Fatal(err)
	}
	defer unlockStore(lock)
	a := context.WithValue(context.Background(), accountKey{}, "a")
	ctx, cancel := context.WithTimeout(a, 50*time.Millisecond)
	defer cancel()
	if _, err := s.Put(ctx, "v1", "source", strings.NewReader("x")); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestPersonalPolicyDefaultsOffAndFailsClosed(t *testing.T) {
	read := func(string) string { return "" }
	p, err := LoadPolicy(read)
	if err != nil || p.InstallEnabled || p.BuildEnabled || p.RuntimeEnabled {
		t.Fatal("default changed", p, err)
	}
	values := map[string]string{
		"WEKNORA_PERSONAL_SKILL_INSTALL_ENABLED": "true", "WEKNORA_PERSONAL_SKILL_BUILD_ENABLED": "true", "WEKNORA_PERSONAL_SKILL_RUNTIME_ENABLED": "true",
		"WEKNORA_PERSONAL_SKILL_STORE_DIR": t.TempDir(), "WEKNORA_PERSONAL_SKILL_BASE_IMAGE": "registry.example/sandbox@sha256:" + strings.Repeat("a", 64),
	}
	lookup := func(name string) string { return values[name] }
	if _, err := LoadPolicy(lookup); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"WEKNORA_PERSONAL_SKILL_STORE_DIR", "WEKNORA_PERSONAL_SKILL_BASE_IMAGE", "WEKNORA_PERSONAL_SKILL_BUILD_ENABLED", "WEKNORA_PERSONAL_SKILL_RUNTIME_ENABLED"} {
		old := values[name]
		values[name] = ""
		if _, err := LoadPolicy(lookup); err == nil {
			t.Fatal("missing prerequisite accepted", name)
		}
		values[name] = old
	}
	values["WEKNORA_PERSONAL_SKILL_INSTALL_ENABLED"] = "enabled-by-mistake"
	if _, err := LoadPolicy(lookup); err == nil {
		t.Fatal("invalid boolean accepted")
	}
}

func TestPersonalInstallCanaryAllowlistDoesNotGrantOrDisableRuntime(t *testing.T) {
	a := "12345678-1234-1234-1234-123456789abc"
	b := "abcdef12-1234-1234-1234-123456789abc"
	p := Policy{InstallEnabled: true, BuildEnabled: true, RuntimeEnabled: true}
	if !p.AllowsInstall(a) || p.AllowsInstall("") {
		t.Fatal("unrestricted Web account policy")
	}
	p.InstallAccounts = []string{a}
	if !p.AllowsInstall(a) || p.AllowsInstall(b) || !p.RuntimeEnabled {
		t.Fatal("canary policy must gate installation only")
	}
	values := map[string]string{"WEKNORA_PERSONAL_SKILL_INSTALL_ACCOUNTS": a + ", " + b}
	loaded, err := LoadPolicy(func(key string) string { return values[key] })
	if err != nil || len(loaded.InstallAccounts) != 2 {
		t.Fatal(loaded.InstallAccounts, err)
	}
	values["WEKNORA_PERSONAL_SKILL_INSTALL_ACCOUNTS"] = "*,../owner"
	if _, err := LoadPolicy(func(key string) string { return values[key] }); err == nil {
		t.Fatal("invalid allowlist accepted")
	}
}
