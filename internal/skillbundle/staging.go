package skillbundle

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
)

// StagedFile reserves its entire upper bound in the same account/platform
// quota as immutable artifacts. It is a private data file, never a runnable
// host environment. It is not safe for concurrent writes/Seal/Close.
type StagedFile struct {
	store   *LocalStore
	root    *os.Root
	file    *os.File
	name    string
	ctx     context.Context
	limit   int64
	written int64
	sealed  bool
	closed  bool
}

// Stage reserves capacity atomically, then releases the global quota lock
// before slow network I/O. The pre-sized private file keeps the reservation
// visible to other writers/processes without blocking unrelated installs.
func (s *LocalStore) Stage(ctx context.Context, versionID, buildToken string, limit int64) (*StagedFile, error) {
	owner, err := s.scope(ctx)
	if err != nil {
		return nil, err
	}
	if !objectID.MatchString(versionID) || !objectID.MatchString(buildToken) || limit <= 0 || limit > s.limits.ObjectBytes {
		return nil, fmt.Errorf("invalid personal task staging reservation")
	}
	lock, err := s.root.OpenFile(".quota.lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	if err := lockStore(ctx, lock); err != nil {
		return nil, err
	}
	defer unlockStore(lock)
	if err := s.checkBuildOpen(owner, versionID, buildToken); err != nil {
		return nil, err
	}
	accountBytes, totalBytes, err := s.usage(ctx, owner)
	if err != nil {
		return nil, err
	}
	if limit > s.limits.AccountBytes-accountBytes || limit > s.limits.TotalBytes-totalBytes {
		return nil, ErrQuota
	}
	if err := s.checkFreeSpace(int(limit)); err != nil {
		return nil, err
	}
	if err := s.root.MkdirAll(path.Join(owner, versionID), 0o700); err != nil {
		return nil, err
	}
	root, err := s.openAccountVersion(owner, versionID)
	if err != nil {
		return nil, err
	}
	random := make([]byte, 16)
	if _, err := io.ReadFull(randomReader, random); err != nil {
		root.Close()
		return nil, err
	}
	name := path.Join(versionID, ".build-"+buildToken+"-"+hex.EncodeToString(random))
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		root.Close()
		return nil, err
	}
	if err := f.Truncate(limit); err != nil {
		f.Close()
		root.Remove(name)
		root.Close()
		return nil, err
	}
	return &StagedFile{store: s, root: root, file: f, name: name, ctx: ctx, limit: limit}, nil
}

func (f *StagedFile) Write(p []byte) (int, error) {
	if f.closed || f.sealed {
		return 0, fmt.Errorf("personal staging file is not writable")
	}
	if err := f.ctx.Err(); err != nil {
		return 0, err
	}
	if int64(len(p)) > f.limit-f.written {
		return 0, ErrQuota
	}
	if err := f.store.checkFreeSpace(len(p)); err != nil {
		return 0, err
	}
	n, err := f.file.Write(p)
	f.written += int64(n)
	return n, err
}

// Seal shrinks unused reservation and returns only completed bytes. On failure
// callers must Close; an unsealed staging file must never be activated.
func (f *StagedFile) Seal() (io.ReadSeeker, error) {
	if f.closed {
		return nil, fmt.Errorf("personal staging file is closed")
	}
	if err := f.ctx.Err(); err != nil {
		return nil, err
	}
	if !f.sealed {
		if err := f.file.Truncate(f.written); err != nil {
			return nil, err
		}
		f.sealed = true
	}
	if _, err := f.file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return io.NewSectionReader(f.file, 0, f.written), nil
}

// Close is cancellation-independent and removes exactly this task's private
// file. A reaper can remove matching generation files after fencing a crashed
// worker, but cannot glob-delete other versions or account data.
func (f *StagedFile) Close() error {
	if f == nil || f.closed {
		return nil
	}
	f.closed = true
	closeErr := f.file.Close()
	removeErr := f.root.Remove(f.name)
	rootErr := f.root.Close()
	if errors.Is(removeErr, os.ErrNotExist) {
		removeErr = nil
	}
	return errors.Join(closeErr, removeErr, rootErr)
}

// CleanupStaging is called only after task resource cleanup/fencing. Scope is
// an authenticated account + exact version + unguessable build token; there is
// no user-provided path or recursive account/version deletion.
func (s *LocalStore) CleanupStaging(ctx context.Context, versionID, buildToken string) error {
	owner, err := s.scope(ctx)
	if err != nil {
		return err
	}
	if !objectID.MatchString(versionID) || !objectID.MatchString(buildToken) {
		return fmt.Errorf("invalid staging cleanup generation")
	}
	root, err := s.openAccountVersion(owner, versionID)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	dir, err := root.Open(versionID)
	if err != nil {
		return err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return err
	}
	prefix := ".build-" + buildToken + "-"
	for _, entry := range entries {
		if len(entry.Name()) != len(prefix)+32 || !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		if _, err := hex.DecodeString(entry.Name()[len(prefix):]); err != nil {
			continue
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("unexpected staging file type")
		}
		if err := root.Remove(path.Join(versionID, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
