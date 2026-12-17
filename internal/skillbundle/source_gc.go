package skillbundle

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
	"time"
)

// SourceRetention MUST resolve ambiguous SQL commits using the same version
// primary key before returning false. No network/API caller supplies this hook.
type SourceRetention func(context.Context, string, string, time.Time) (bool, error)

var collectibleFile = regexp.MustCompile(`^(source\.blob|prepared(?:-[a-zA-Z0-9][a-zA-Z0-9_-]{0,63})?\.blob|\.pending-[a-f0-9]{32}|\.closed-[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}|\.build-[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}-[a-f0-9]{32})$`)

// CollectSources only visits private versions with a controller receipt. A
// per-process cursor bounds scan work; OS source/quota locks coordinate other
// replicas. Unknown legacy directories are not adopted or recursively pruned.
func (s *LocalStore) CollectSources(ctx context.Context, now time.Time, minAge time.Duration, limit int, retain SourceRetention) (int, int64, error) {
	if minAge < time.Hour || limit <= 0 || limit > 100 || retain == nil {
		return 0, 0, fmt.Errorf("invalid private source collection policy")
	}
	s.gcMu.Lock()
	defer s.gcMu.Unlock()
	after, last := s.gcCursor, s.gcCursor
	visited, candidates, removed := 0, 0, 0
	var bytes int64
	limited := false
	err := fs.WalkDir(s.root.FS(), ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, fs.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		parts := strings.Split(name, "/")
		if len(parts) == 1 {
			if !entry.IsDir() {
				return nil
			}
			if !digestID.MatchString(parts[0]) {
				return errors.New("unknown private account directory")
			}
			if after != "" && parts[0] < strings.Split(after, "/")[0] {
				return fs.SkipDir
			}
			return nil
		}
		if len(parts) == 2 && entry.IsDir() {
			if !objectID.MatchString(parts[1]) {
				return errors.New("invalid private version directory")
			}
			if name <= after {
				return fs.SkipDir
			}
			if visited >= 1000 || candidates >= limit {
				limited = true
				return fs.SkipAll
			}
			last = name
			visited++
			info, err := s.root.Lstat(path.Join(name, sourceLeaseName))
			if errors.Is(err, fs.ErrNotExist) {
				return fs.SkipDir // Unknown pre-receipt versions are not adopted.
			}
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return errors.New("invalid private source receipt type")
			}
			if !info.ModTime().Before(now.Add(-minAge)) {
				return fs.SkipDir
			}
			candidates++
			n, size, err := s.collectSource(ctx, parts[0], parts[1], now, minAge, retain)
			removed += n
			bytes += size
			if err != nil {
				return err
			}
			return fs.SkipDir // It may have just been removed; do not descend.
		}
		return nil
	})
	if limited || err != nil {
		s.gcCursor = last
	} else {
		s.gcCursor = ""
	}
	return removed, bytes, err
}

func (s *LocalStore) collectSource(ctx context.Context, ownerHash, version string, now time.Time, minAge time.Duration, retain SourceRetention) (int, int64, error) {
	root, err := s.openAccountVersion(ownerHash, version)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	defer root.Close()
	f, err := root.OpenFile(path.Join(version, sourceLeaseName), os.O_RDWR, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	try, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	err = lockStore(try, f)
	cancel()
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	locked := true
	defer func() {
		if locked {
			unlockStore(f)
		}
	}()
	if _, err := root.Lstat(version); errors.Is(err, fs.ErrNotExist) {
		return 0, 0, nil
	} else if err != nil {
		return 0, 0, err
	}
	info, err := f.Stat()
	if err != nil {
		return 0, 0, err
	}
	if !info.ModTime().Before(now.Add(-minAge)) {
		return 0, 0, nil
	}
	r, err := readSourceReceipt(f, ownerHash, version)
	if err != nil {
		return 0, 0, err
	}
	keep, err := retain(ctx, r.Owner, version, now)
	if err != nil {
		return 0, 0, err
	}
	if keep {
		return 0, 0, nil
	}
	lock, err := s.root.OpenFile(".quota.lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return 0, 0, err
	}
	defer lock.Close()
	if err := lockStore(ctx, lock); err != nil {
		return 0, 0, err
	}
	defer unlockStore(lock)
	entries, err := sourceDirectoryEntries(root, version)
	if err != nil {
		return 0, 0, err
	}
	var bytes int64
	for _, entry := range entries {
		if !entry.Type().IsRegular() || (entry.Name() != sourceLeaseName && !collectibleFile.MatchString(entry.Name())) {
			return 0, 0, errors.New("unknown private version entry; refusing collection")
		}
		info, err := entry.Info()
		if err != nil {
			return 0, 0, err
		}
		bytes += info.Size()
	}
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	for _, entry := range entries {
		if entry.Name() == sourceLeaseName {
			continue
		}
		if err := root.Remove(path.Join(version, entry.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return 0, 0, err
		}
	}
	// Only after all objects are gone: receipt survives partial failures so
	// recovery can retry. Never removes an account, a session, or its outputs.
	unlockStore(f)
	locked = false
	if err := f.Close(); err != nil {
		return 0, 0, err
	}
	if err := root.Remove(path.Join(version, sourceLeaseName)); err != nil {
		return 0, 0, err
	}
	if err := root.Remove(version); err != nil {
		return 0, 0, err
	}
	if err := syncStoreDirectories(s.root, ownerHash, ""); err != nil {
		return 0, 0, err
	}
	return 1, bytes, nil
}
