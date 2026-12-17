//go:build unix

package skillbundle

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrivateStoreRejectsSharedPermissionsAndAccountSymlink(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	limits := StoreLimits{ObjectBytes: 32, AccountBytes: 64, TotalBytes: 128}
	if s, err := NewLocalStore(root, limits, testAccount); err == nil {
		s.Close()
		t.Fatal("world/group-readable private root accepted")
	}
	s := newStore(t, root, limits)
	a := context.WithValue(context.Background(), accountKey{}, "a")
	b := context.WithValue(context.Background(), accountKey{}, "b")
	ref, err := s.Put(b, "v1", "source", strings.NewReader("B private"))
	if err != nil {
		t.Fatal(err)
	}
	ownerA, ownerB := sha256.Sum256([]byte("a")), sha256.Sum256([]byte("b"))
	if err := os.Symlink(hex.EncodeToString(ownerB[:]), filepath.Join(root, hex.EncodeToString(ownerA[:]))); err != nil {
		t.Fatal(err)
	}
	if reader, err := s.Open(a, *ref); err == nil {
		reader.Close()
		t.Fatal("account symlink bypassed isolation")
	}
}

func TestPublishedMarketRejectsSymlinkOutsideSourceRoot(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "skills"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "SKILL.md"), []byte("not published"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "skills", "escape")); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if _, _, err := Published(context.Background(), root, "escape", &out, DefaultLimits()); err == nil || out.Len() != 0 {
		t.Fatal("external source symlink followed")
	}
}
