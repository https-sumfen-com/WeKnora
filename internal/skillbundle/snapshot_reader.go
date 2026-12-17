package skillbundle

import (
	"archive/tar"
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
)

// SnapshotReader reads only a canonical private snapshot and its complete
// recorded manifest. Source store integrity must be checked before construction.
// It also implements fs.FS for bounded declaration/preview readers.
type SnapshotReader struct {
	archive *zip.Reader
	files   map[string]File
	order   []string
}

func OpenSnapshot(src io.ReaderAt, size int64, manifest Manifest) (*SnapshotReader, error) {
	limits := DefaultLimits()
	if manifest.Format != 1 || len(manifest.Files) == 0 || len(manifest.Files) > limits.Files || size < 0 || size > limits.ArchiveBytes {
		return nil, fmt.Errorf("invalid private source manifest")
	}
	canonical, err := json.Marshal(manifest.Files)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(canonical)
	if manifest.SHA256 != hex.EncodeToString(sum[:]) {
		return nil, fmt.Errorf("private source manifest digest mismatch")
	}
	archive, err := zip.NewReader(src, size)
	if err != nil || len(archive.File) != len(manifest.Files) {
		return nil, fmt.Errorf("private source archive/manifest mismatch")
	}
	r := &SnapshotReader{archive: archive, files: make(map[string]File, len(manifest.Files))}
	total := int64(0)
	for i, f := range manifest.Files {
		if !SafePath(f.Path) || f.Bytes < 0 || f.Bytes > limits.FileBytes || f.Bytes > limits.TotalBytes-total || !digestID.MatchString(f.SHA256) {
			return nil, fmt.Errorf("invalid private source manifest entry")
		}
		z := archive.File[i]
		if z.Name != f.Path || !z.Mode().IsRegular() || int64(z.UncompressedSize64) != f.Bytes || (z.Mode()&0o111 != 0) != f.Executable {
			return nil, fmt.Errorf("private source file metadata mismatch")
		}
		if i > 0 && manifest.Files[i-1].Path >= f.Path {
			return nil, fmt.Errorf("private source paths must be unique and canonical")
		}
		// Environments are built under controlled sources at the fixed path;
		// do not overwrite or accidentally execute prebuilt package environments.
		if f.Path == ".venv" || strings.HasPrefix(f.Path, ".venv/") || f.Path == "node_modules" || strings.HasPrefix(f.Path, "node_modules/") || f.Path == ".weknora/runtime" || strings.HasPrefix(f.Path, ".weknora/runtime/") {
			return nil, fmt.Errorf("published source contains a reserved prebuilt runtime directory")
		}
		r.files[f.Path] = f
		r.order = append(r.order, f.Path)
		total += f.Bytes
	}
	if total != manifest.TotalBytes {
		return nil, fmt.Errorf("private source total differs from its manifest")
	}
	if _, ok := r.files["SKILL.md"]; !ok {
		return nil, fmt.Errorf("private source has no SKILL.md")
	}
	return r, nil
}

func (r *SnapshotReader) Open(name string) (fs.File, error) {
	if !SafePath(name) {
		return nil, fs.ErrInvalid
	}
	if _, ok := r.files[name]; !ok {
		return nil, fs.ErrNotExist
	}
	return r.archive.Open(name)
}

func (r *SnapshotReader) HasFile(name string) bool { _, ok := r.files[name]; return ok }
func (r *SnapshotReader) HasExtension(extensions ...string) bool {
	for name := range r.files {
		for _, ext := range extensions {
			if strings.EqualFold(path.Ext(name), ext) {
				return true
			}
		}
	}
	return false
}

func (r *SnapshotReader) Names() []string { return append([]string(nil), r.order...) }

// WriteTar streams only verified snapshot files, not a mutable marketplace
// directory. A destination transaction/container is discarded on any error;
// source scripts must never run until the complete stream has succeeded.
func (r *SnapshotReader) WriteTar(ctx context.Context, out io.Writer) error {
	w := tar.NewWriter(out)
	names := append([]string(nil), r.order...)
	sort.Strings(names)
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		f := r.files[name]
		mode := int64(0o644)
		if f.Executable {
			mode = 0o755
		}
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: f.Bytes, Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		in, err := r.Open(name)
		if err != nil {
			return err
		}
		hash := sha256.New()
		n, copyErr := io.Copy(io.MultiWriter(w, hash), io.LimitReader(contextReader{ctx, in}, f.Bytes+1))
		closeErr := in.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if n != f.Bytes || hex.EncodeToString(hash.Sum(nil)) != f.SHA256 {
			return fmt.Errorf("private source file digest mismatch")
		}
	}
	return w.Close()
}
