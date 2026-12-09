package skillbundle

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"time"
)

const sourceLeaseName = ".source.lock"

type sourceReceipt struct {
	Format  int    `json:"format"`
	Owner   string `json:"owner"`
	Version string `json:"version"`
}

// SourceLease spans snapshot creation AND the durable Queue commit. It is an
// OS lock, not a clock-based promise: a paused writer must never look orphaned.
type SourceLease struct {
	store   *LocalStore
	root    *os.Root
	file    *os.File
	owner   string
	version string
}

func (l *SourceLease) Close() error {
	if l == nil || l.file == nil {
		return nil
	}
	unlockStore(l.file)
	err := l.file.Close()
	l.file = nil
	return errors.Join(err, l.root.Close())
}

// Discard is ONLY for a source never offered to Queue, or a successfully
// acknowledged idempotent Queue that used a different version. Ambiguous
// commit errors must retain the receipt/blob for the DB-fenced collector.
func (l *SourceLease) Discard(ctx context.Context) error {
	if l == nil || l.file == nil {
		return errors.New("source lease is closed")
	}
	lock, err := l.store.root.OpenFile(".quota.lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := lockStore(ctx, lock); err != nil {
		return err
	}
	defer unlockStore(lock)
	entries, err := sourceDirectoryEntries(l.root, l.version)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || (entry.Name() != sourceLeaseName && entry.Name() != "source.blob") {
			return errors.New("unexpected file in unqueued source")
		}
	}
	if err := l.root.Remove(path.Join(l.version, "source.blob")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Close before unlink for the Windows development adapter. The quota lock
	// excludes new BeginSource operations while this empty directory is removed.
	unlockStore(l.file)
	err = l.file.Close()
	l.file = nil
	defer l.root.Close()
	if err != nil {
		return err
	}
	if err := l.root.Remove(path.Join(l.version, sourceLeaseName)); err != nil {
		return err
	}
	if err := l.root.Remove(l.version); err != nil {
		return err
	}
	return syncStoreDirectories(l.store.root, l.owner, "")
}

func (s *LocalStore) BeginSource(ctx context.Context, version string) (*SourceLease, error) {
	owner, err := s.scope(ctx)
	if err != nil {
		return nil, err
	}
	receipt := sourceReceipt{Format: 1, Owner: s.account(ctx), Version: version}
	body, err := json.Marshal(receipt)
	if err != nil || !objectID.MatchString(version) || len(receipt.Owner) > 36 || len(body) > 512 {
		return nil, errors.New("invalid private source reservation")
	}
	lock, err := s.root.OpenFile(".quota.lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	if err := lockStore(ctx, lock); err != nil {
		return nil, err
	}
	if err := s.root.MkdirAll(path.Join(owner, version), 0o700); err != nil {
		unlockStore(lock)
		return nil, err
	}
	root, err := s.openAccountVersion(owner, version)
	if err != nil {
		unlockStore(lock)
		return nil, err
	}
	name := path.Join(version, sourceLeaseName)
	if info, err := root.Lstat(name); err == nil && (!info.Mode().IsRegular() || info.Size() > 512) {
		unlockStore(lock)
		root.Close()
		return nil, errors.New("invalid source reservation file")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		unlockStore(lock)
		root.Close()
		return nil, err
	}
	f, err := root.OpenFile(name, os.O_CREATE|os.O_RDWR, 0o600)
	unlockStore(lock)
	if err != nil {
		root.Close()
		return nil, err
	}
	lease := &SourceLease{store: s, root: root, file: f, owner: owner, version: version}
	if err := lockStore(ctx, f); err != nil {
		f.Close()
		root.Close()
		return nil, err
	}
	ok := false
	initializing := false
	defer func() {
		if !ok {
			if initializing {
				cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				_ = lease.Discard(cleanup)
				cancel()
			}
			_ = lease.Close()
		}
	}()
	// A waiter could have opened the old lock before a discarded directory
	// disappeared. Never authorize that orphaned handle to recreate the source.
	if _, err := root.Lstat(version); err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() == 0 {
		entries, err := sourceDirectoryEntries(root, version)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if entry.Name() != sourceLeaseName {
				return nil, ErrImmutable // Never adopt a pre-existing snapshot.
			}
		}
		initializing = true
		if err := lockStore(ctx, lock); err != nil {
			return nil, err
		}
		a, total, usageErr := s.usage(ctx, owner)
		if usageErr == nil && (int64(len(body)) > s.limits.AccountBytes-a || int64(len(body)) > s.limits.TotalBytes-total) {
			usageErr = ErrQuota
		}
		if usageErr == nil {
			usageErr = s.checkFreeSpace(len(body))
		}
		if usageErr == nil {
			_, usageErr = f.WriteAt(body, 0)
		}
		if usageErr == nil {
			usageErr = f.Sync()
		}
		unlockStore(lock)
		if usageErr != nil {
			return nil, usageErr
		}
	} else {
		// UUIDs are server-generated and single-use. No resumed writer may
		// reacquire a collector's old inode and recreate a fenced version.
		return nil, ErrImmutable
	}
	ok = true
	return lease, nil
}

func sourceDirectoryEntries(root *os.Root, version string) ([]os.DirEntry, error) {
	dir, err := root.Open(version)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return dir.ReadDir(-1)
}

func readSourceReceipt(f *os.File, ownerHash, version string) (*sourceReceipt, error) {
	body, err := io.ReadAll(io.NewSectionReader(f, 0, 513))
	if err != nil || len(body) > 512 {
		return nil, fmt.Errorf("source reservation is unreadable or oversized")
	}
	var r sourceReceipt
	if json.Unmarshal(body, &r) != nil || r.Format != 1 || r.Owner == "" || len(r.Owner) > 36 || r.Version != version || !objectID.MatchString(version) {
		return nil, fmt.Errorf("invalid source reservation identity")
	}
	digest := sha256.Sum256([]byte(r.Owner))
	if hex.EncodeToString(digest[:]) != ownerHash {
		return nil, ErrForbidden
	}
	return &r, nil
}
