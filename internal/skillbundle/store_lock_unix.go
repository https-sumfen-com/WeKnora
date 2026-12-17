//go:build unix

package skillbundle

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"time"

	"golang.org/x/sys/unix"
)

var randomReader io.Reader = rand.Reader

func lockStore(ctx context.Context, f *os.File) error {
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EAGAIN) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}
func unlockStore(f *os.File) { _ = unix.Flock(int(f.Fd()), unix.LOCK_UN) }

func privateStorePermissions(info os.FileInfo) error {
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("personal artifact directory must not be accessible to group/other users")
	}
	return nil
}

func storeFreeBytes(root *os.Root) (uint64, error) {
	f, err := root.Open(".")
	if err != nil {
		return 0, err
	}
	defer f.Close()
	var info unix.Statfs_t
	if err := unix.Fstatfs(int(f.Fd()), &info); err != nil {
		return 0, err
	}
	if info.Bsize <= 0 || info.Bavail > ^uint64(0)/uint64(info.Bsize) {
		return 0, fmt.Errorf("invalid filesystem capacity")
	}
	return info.Bavail * uint64(info.Bsize), nil
}

func syncStoreDirectories(root *os.Root, owner, versionID string) error {
	for _, directory := range []string{path.Join(owner, versionID), owner, "."} {
		f, err := root.Open(directory)
		if err != nil {
			return err
		}
		err = f.Sync()
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}
