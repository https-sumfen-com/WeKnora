package skillbundle

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
)

// checkBuildOpen is called with the cross-process quota lock held. A durable
// generation tombstone prevents a late fenced worker from writing after GC.
func (s *LocalStore) checkBuildOpen(owner, versionID, token string) error {
	_, err := s.root.Lstat(path.Join(owner, versionID, ".closed-"+token))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("personal artifact build generation is closed")
}

// FinalizeBuild closes only the exact controller-owned generation. Call only
// after container cleanup AND publication/fencing have been confirmed in DB.
// Published artifacts remain immutable/readable; failed unpublished objects
// are removed without touching source, another retry, or historical versions.
func (s *LocalStore) FinalizeBuild(ctx context.Context, versionID, token string, preserve bool) error {
	owner, err := s.scope(ctx)
	if err != nil {
		return err
	}
	name, err := objectName(versionID, "prepared", token)
	if err != nil || !objectID.MatchString(token) {
		return fmt.Errorf("invalid personal build finalization identity")
	}
	lock, err := s.root.OpenFile(".quota.lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := lockStore(ctx, lock); err != nil {
		return err
	}
	defer unlockStore(lock)
	if err := s.root.MkdirAll(path.Join(owner, versionID), 0o700); err != nil {
		return err
	}
	root, err := s.openAccountVersion(owner, versionID)
	if err != nil {
		return err
	}
	defer root.Close()
	marker := path.Join(versionID, ".closed-"+token)
	f, err := root.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err == nil {
		err = errors.Join(f.Sync(), f.Close())
	} else if errors.Is(err, os.ErrExist) {
		info, statErr := root.Lstat(marker)
		if statErr != nil || !info.Mode().IsRegular() || info.Size() != 0 {
			return fmt.Errorf("invalid closed build marker")
		}
		err = nil
	}
	if err != nil {
		return err
	}
	if !preserve {
		if err := root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := s.CleanupStaging(ctx, versionID, token); err != nil {
		return err
	}
	return syncStoreDirectories(s.root, owner, versionID)
}
