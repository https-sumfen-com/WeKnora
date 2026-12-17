package skillbundle

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"sync"
)

var (
	ErrForbidden = errors.New("personal artifact requires an authenticated account")
	ErrQuota     = errors.New("personal artifact quota exceeded")
	ErrImmutable = errors.New("personal artifact version is immutable")
	objectID     = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)
	digestID     = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

type StoreLimits struct {
	ObjectBytes  int64
	AccountBytes int64
	TotalBytes   int64
	MinFreeBytes uint64
}

// Object references are private metadata. There is no host path or public URL.
type Object struct {
	VersionID  string `json:"version_id"`
	Kind       string `json:"kind"`
	BuildToken string `json:"build_token,omitempty"`
	SHA256     string `json:"sha256"`
	Bytes      int64  `json:"bytes"`
}

func (o Object) Validate() error {
	if _, err := objectName(o.VersionID, o.Kind, o.BuildToken); err != nil {
		return err
	}
	if o.Bytes < 0 || o.Bytes > 512<<20 || !digestID.MatchString(o.SHA256) {
		return fmt.Errorf("invalid personal artifact metadata")
	}
	return nil
}

// LocalStore derives the account on EVERY operation, including worker reads.
// Production injects the authenticated Web-principal resolver; workers must
// recover that principal from their persisted, server-created task, not input.
// All writers sharing this filesystem take the same OS quota lock. A network
// filesystem must pass the cross-process lock test before deployment.
type LocalStore struct {
	root      *os.Root
	limits    StoreLimits
	account   func(context.Context) string
	freeBytes func(*os.Root) (uint64, error)
	gcMu      sync.Mutex
	gcCursor  string
}

func NewLocalStore(directory string, limits StoreLimits, account func(context.Context) string) (*LocalStore, error) {
	if !privateDirectory(directory) || account == nil || limits.ObjectBytes <= 0 || limits.AccountBytes < limits.ObjectBytes || limits.TotalBytes < limits.AccountBytes {
		return nil, fmt.Errorf("invalid personal artifact store configuration")
	}
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(directory)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("artifact store root must be a real directory")
	}
	if err := privateStorePermissions(info); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	if limits.MinFreeBytes == 0 {
		limits.MinFreeBytes = 1 << 30
	}
	return &LocalStore{root: root, limits: limits, account: account, freeBytes: storeFreeBytes}, nil
}

func (s *LocalStore) Close() error { return s.root.Close() }

func (s *LocalStore) scope(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	owner := s.account(ctx)
	if owner == "" {
		return "", ErrForbidden
	}
	digest := sha256.Sum256([]byte(owner))
	return hex.EncodeToString(digest[:]), nil
}

func objectName(versionID, kind string, buildTokens ...string) (string, error) {
	if !objectID.MatchString(versionID) || (kind != "source" && kind != "prepared") {
		return "", fmt.Errorf("invalid personal artifact identity")
	}
	if len(buildTokens) > 1 {
		return "", fmt.Errorf("invalid personal artifact generation")
	}
	if len(buildTokens) == 1 && buildTokens[0] != "" {
		if kind != "prepared" || !objectID.MatchString(buildTokens[0]) {
			return "", fmt.Errorf("invalid personal artifact generation")
		}
		return path.Join(versionID, kind+"-"+buildTokens[0]+".blob"), nil
	}
	return path.Join(versionID, kind+".blob"), nil
}

// Prepared objects use the current build token as a physical namespace. A late
// cancelled worker cannot overwrite or poison a retry's immutable object. The
// logical version stays unchanged and publication still requires a live lease.
func (s *LocalStore) Put(ctx context.Context, versionID, kind string, src io.Reader, buildTokens ...string) (*Object, error) {
	owner, err := s.scope(ctx)
	if err != nil {
		return nil, err
	}
	name, err := objectName(versionID, kind, buildTokens...)
	if err != nil {
		return nil, err
	}
	buildToken := ""
	if len(buildTokens) == 1 {
		buildToken = buildTokens[0]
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
	if kind == "prepared" && buildToken != "" {
		if err := s.checkBuildOpen(owner, versionID, buildToken); err != nil {
			return nil, err
		}
	}
	accountBytes, totalBytes, err := s.usage(ctx, owner)
	if err != nil {
		return nil, err
	}
	if accountRoot, err := s.openAccountVersion(owner, versionID); err == nil {
		defer accountRoot.Close()
		if info, err := accountRoot.Lstat(name); err == nil {
			if !info.Mode().IsRegular() {
				return nil, ErrImmutable
			}
			digest := sha256.New()
			n, err := io.Copy(digest, io.LimitReader(contextReader{ctx, src}, s.limits.ObjectBytes+1))
			if err != nil {
				return nil, err
			}
			if n > s.limits.ObjectBytes {
				return nil, ErrQuota
			}
			result := &Object{VersionID: versionID, Kind: kind, BuildToken: buildToken, SHA256: hex.EncodeToString(digest.Sum(nil)), Bytes: n}
			old, err := accountRoot.Open(name)
			if err != nil {
				return nil, err
			}
			defer old.Close()
			if err := verifyObject(ctx, old, *result, s.limits.ObjectBytes); err != nil {
				return nil, ErrImmutable
			}
			if err := syncStoreDirectories(s.root, owner, versionID); err != nil {
				return nil, err
			}
			return result, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	budget := min(s.limits.ObjectBytes, s.limits.AccountBytes-accountBytes, s.limits.TotalBytes-totalBytes)
	if budget <= 0 {
		return nil, ErrQuota
	}
	if err := s.checkFreeSpace(0); err != nil {
		return nil, err
	}
	if err := s.root.MkdirAll(path.Join(owner, versionID), 0o700); err != nil {
		return nil, err
	}
	accountRoot, err := s.openAccountVersion(owner, versionID)
	if err != nil {
		return nil, err
	}
	defer accountRoot.Close()
	// A random server-side temporary name cannot be supplied by the caller.
	random := make([]byte, 16)
	if _, err := io.ReadFull(randomReader, random); err != nil {
		return nil, err
	}
	temporary := path.Join(versionID, ".pending-"+hex.EncodeToString(random))
	out, err := accountRoot.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	defer func() { out.Close(); accountRoot.Remove(temporary) }()
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(&quotaWriter{&storeSpaceWriter{store: s, destination: out}, budget}, digest), contextReader{ctx, src})
	if err != nil {
		return nil, err
	}
	result := &Object{VersionID: versionID, Kind: kind, BuildToken: buildToken, SHA256: hex.EncodeToString(digest.Sum(nil)), Bytes: n}
	if err := out.Sync(); err != nil {
		return nil, err
	}
	if err := out.Close(); err != nil {
		return nil, err
	}
	if _, err := accountRoot.Lstat(name); err == nil {
		old, err := accountRoot.Open(name)
		if err != nil {
			return nil, err
		}
		defer old.Close()
		if err := verifyObject(ctx, old, *result, s.limits.ObjectBytes); err != nil {
			return nil, ErrImmutable
		}
		return result, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err := accountRoot.Rename(temporary, name); err != nil {
		return nil, err
	}
	if err := syncStoreDirectories(s.root, owner, versionID); err != nil {
		return nil, err
	}
	return result, nil
}

// A process-wide quota cannot protect unrelated services from other consumers
// filling this filesystem. Recheck the actual free-space floor on every write;
// an interrupted transaction leaves no visible artifact.
func (s *LocalStore) checkFreeSpace(next int) error {
	available, err := s.freeBytes(s.root)
	if err != nil {
		return fmt.Errorf("cannot check private artifact disk headroom")
	}
	if available <= s.limits.MinFreeBytes || uint64(next) > available-s.limits.MinFreeBytes {
		return ErrQuota
	}
	return nil
}

type storeSpaceWriter struct {
	store       *LocalStore
	destination io.Writer
}

func (w *storeSpaceWriter) Write(p []byte) (int, error) {
	if err := w.store.checkFreeSpace(len(p)); err != nil {
		return 0, err
	}
	return w.destination.Write(p)
}

func (s *LocalStore) Open(ctx context.Context, ref Object) (io.ReadCloser, error) {
	owner, err := s.scope(ctx)
	if err != nil {
		return nil, err
	}
	name, err := objectName(ref.VersionID, ref.Kind, ref.BuildToken)
	if err != nil {
		return nil, err
	}
	accountRoot, err := s.openAccountVersion(owner, ref.VersionID)
	if err != nil {
		return nil, err
	}
	defer accountRoot.Close()
	info, err := accountRoot.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("invalid artifact file type")
	}
	f, err := accountRoot.Open(name)
	if err != nil {
		return nil, err
	}
	if err := verifyObject(ctx, f, ref, s.limits.ObjectBytes); err != nil {
		f.Close()
		return nil, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func (s *LocalStore) Delete(ctx context.Context, ref Object) error {
	owner, err := s.scope(ctx)
	if err != nil {
		return err
	}
	name, err := objectName(ref.VersionID, ref.Kind, ref.BuildToken)
	if err != nil {
		return err
	}
	accountRoot, err := s.openAccountVersion(owner, ref.VersionID)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer accountRoot.Close()
	err = accountRoot.Remove(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func (s *LocalStore) openAccountVersion(owner, versionID string) (*os.Root, error) {
	for _, directory := range []string{owner, path.Join(owner, versionID)} {
		info, err := s.root.Lstat(directory)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("invalid artifact account/version directory")
		}
	}
	return s.root.OpenRoot(owner)
}

func (s *LocalStore) usage(ctx context.Context, owner string) (int64, int64, error) {
	var accountBytes, totalBytes int64
	err := fs.WalkDir(s.root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.IsDir() || name == ".quota.lock" {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("invalid artifact store entry")
		}
		if info.Size() > s.limits.TotalBytes-totalBytes {
			return ErrQuota
		}
		totalBytes += info.Size()
		if len(name) > len(owner) && name[:len(owner)+1] == owner+"/" {
			accountBytes += info.Size()
		}
		return nil
	})
	return accountBytes, totalBytes, err
}

func verifyObject(ctx context.Context, f *os.File, ref Object, limit int64) error {
	if ref.Bytes < 0 || ref.Bytes > limit || !digestID.MatchString(ref.SHA256) {
		return fmt.Errorf("invalid artifact metadata")
	}
	digest := sha256.New()
	n, err := io.Copy(digest, io.LimitReader(contextReader{ctx, f}, ref.Bytes+1))
	if err != nil {
		return err
	}
	if n != ref.Bytes || hex.EncodeToString(digest.Sum(nil)) != ref.SHA256 {
		return fmt.Errorf("personal artifact checksum mismatch")
	}
	return nil
}

type quotaWriter struct {
	dst       io.Writer
	remaining int64
}

func (w *quotaWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.remaining {
		return 0, ErrQuota
	}
	n, err := w.dst.Write(p)
	w.remaining -= int64(n)
	return n, err
}
