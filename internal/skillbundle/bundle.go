// Package skillbundle snapshots published marketplace bundles without executing
// their contents. Bodies are streamed, not accumulated in an unpacked file map.
package skillbundle

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

var ErrInvalid = errors.New("invalid published skill bundle")

type Limits struct {
	Files        int
	ZipEntries   int
	FileBytes    int64
	TotalBytes   int64
	ArchiveBytes int64
}

func DefaultLimits() Limits {
	return Limits{Files: 20_000, ZipEntries: 100_000, FileBytes: 32 << 20, TotalBytes: 512 << 20, ArchiveBytes: 128 << 20}
}

func (l Limits) validate() error {
	if l.Files <= 0 || l.ZipEntries < l.Files || l.FileBytes <= 0 || l.TotalBytes < l.FileBytes || l.ArchiveBytes <= 0 {
		return fmt.Errorf("%w: invalid resource limits", ErrInvalid)
	}
	return nil
}

type File struct {
	Path       string `json:"path"`
	Bytes      int64  `json:"bytes"`
	SHA256     string `json:"sha256"`
	Executable bool   `json:"executable"`
}

type Manifest struct {
	Format     int    `json:"format"`
	Files      []File `json:"files"`
	TotalBytes int64  `json:"total_bytes"`
	SHA256     string `json:"sha256"`
}

// SafePath rejects aliases rather than cleaning them: two names must never
// silently refer to the same file on a different runtime filesystem.
func SafePath(name string) bool {
	if name == "" || len(name) > 1024 || !utf8.ValidString(name) || path.Clean(name) != name || path.IsAbs(name) || strings.ContainsAny(name, "\\:") {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return false
		}
	}
	for _, part := range strings.Split(name, "/") {
		if part == "." || part == ".." || part == "" || len(part) > 255 || strings.TrimRight(part, " .") != part {
			return false
		}
		stem := strings.ToUpper(strings.SplitN(part, ".", 2)[0])
		if stem == "CON" || stem == "PRN" || stem == "AUX" || stem == "NUL" || (len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && stem[3] >= '1' && stem[3] <= '9') {
			return false
		}
	}
	return true
}

type entry struct {
	name string
	size int64
	mode fs.FileMode
	open func() (io.ReadCloser, error)
}

// Directory writes a canonical ZIP snapshot of a published directory. The
// caller owns the output transaction and must discard it when this returns an
// error. os.Root confines racing filesystem lookups to the published tree.
func Directory(ctx context.Context, directory string, dst io.Writer, limits Limits) (*Manifest, error) {
	if err := limits.validate(); err != nil {
		return nil, err
	}
	info, err := os.Lstat(directory)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: source is not a regular directory", ErrInvalid)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return DirectoryRoot(ctx, root, dst, limits)
}

// DirectoryRoot consumes an already-confined directory handle. Marketplace
// callers use this to avoid reopening a validated path after a parent rename.
// The caller retains ownership of root.
func DirectoryRoot(ctx context.Context, root *os.Root, dst io.Writer, limits Limits) (*Manifest, error) {
	if err := limits.validate(); err != nil {
		return nil, err
	}
	if root == nil {
		return nil, fmt.Errorf("%w: missing source directory", ErrInvalid)
	}
	var entries []entry
	seen := make(map[string]bool)
	entryCount := 0
	err := fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		if name == "." {
			return nil
		}
		entryCount++
		if entryCount > limits.ZipEntries {
			return fmt.Errorf("%w: too many source entries", ErrInvalid)
		}
		if !SafePath(name) || d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: unsafe source entry", ErrInvalid)
		}
		if seen[strings.ToLower(name)] {
			return fmt.Errorf("%w: conflicting source entries", ErrInvalid)
		}
		seen[strings.ToLower(name)] = true
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() > limits.FileBytes {
			return fmt.Errorf("%w: unsupported source entry", ErrInvalid)
		}
		if len(entries) >= limits.Files {
			return fmt.Errorf("%w: too many files", ErrInvalid)
		}
		entries = append(entries, entry{name: name, size: info.Size(), mode: info.Mode(), open: func() (io.ReadCloser, error) {
			f, err := root.Open(name)
			if err != nil {
				return nil, err
			}
			current, err := f.Stat()
			if err != nil || !current.Mode().IsRegular() || !os.SameFile(info, current) {
				f.Close()
				return nil, fmt.Errorf("%w: source changed while snapshotting", ErrInvalid)
			}
			return f, nil
		}})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return snapshot(ctx, entries, dst, limits)
}

// ZIP accepts only a flat skill or one enclosing directory. Every entry,
// including directories and ignored-looking files, is validated before reads.
func ZIP(ctx context.Context, src io.ReaderAt, size int64, dst io.Writer, limits Limits) (*Manifest, error) {
	if err := limits.validate(); err != nil {
		return nil, err
	}
	if size <= 0 || size > limits.ArchiveBytes {
		return nil, fmt.Errorf("%w: archive size limit", ErrInvalid)
	}
	zr, err := zip.NewReader(src, size)
	if err != nil {
		return nil, fmt.Errorf("%w: unreadable ZIP", ErrInvalid)
	}
	if len(zr.File) > limits.ZipEntries {
		return nil, fmt.Errorf("%w: too many archive entries", ErrInvalid)
	}
	var entries []entry
	seen := make(map[string]bool)
	for _, f := range zr.File {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := strings.TrimSuffix(f.Name, "/")
		if !SafePath(name) || f.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w: unsafe archive entry", ErrInvalid)
		}
		key := strings.ToLower(name)
		if seen[key] {
			return nil, fmt.Errorf("%w: duplicate archive entry", ErrInvalid)
		}
		seen[key] = true
		if f.FileInfo().IsDir() {
			continue
		}
		if !f.Mode().IsRegular() || f.UncompressedSize64 > uint64(limits.FileBytes) || len(entries) >= limits.Files {
			return nil, fmt.Errorf("%w: archive entry limit or type", ErrInvalid)
		}
		entries = append(entries, entry{name: name, size: int64(f.UncompressedSize64), mode: f.Mode(), open: f.Open})
	}
	var prefix string
	var skillCount int
	for _, item := range entries {
		if path.Base(item.name) == "SKILL.md" {
			skillCount++
			prefix = path.Dir(item.name)
		}
	}
	if skillCount != 1 || (prefix != "." && strings.Contains(prefix, "/")) {
		return nil, fmt.Errorf("%w: exactly one flat or single-wrapped SKILL.md required", ErrInvalid)
	}
	if prefix != "." {
		for i := range entries {
			if !strings.HasPrefix(entries[i].name, prefix+"/") {
				return nil, fmt.Errorf("%w: file outside skill root", ErrInvalid)
			}
			entries[i].name = strings.TrimPrefix(entries[i].name, prefix+"/")
		}
	}
	return snapshot(ctx, entries, dst, limits)
}

func snapshot(ctx context.Context, entries []entry, dst io.Writer, limits Limits) (*Manifest, error) {
	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })
	var skillCount int
	var declared int64
	names := make(map[string]bool, len(entries))
	spellings := make(map[string]string)
	for _, item := range entries {
		if !SafePath(item.name) || item.size < 0 || item.size > limits.FileBytes || item.size > limits.TotalBytes-declared {
			return nil, fmt.Errorf("%w: entry or total size limit", ErrInvalid)
		}
		declared += item.size
		names[strings.ToLower(item.name)] = true
		for part := item.name; part != "."; part = path.Dir(part) {
			key := strings.ToLower(part)
			if previous, exists := spellings[key]; exists && previous != part {
				return nil, fmt.Errorf("%w: case-conflicting paths", ErrInvalid)
			}
			spellings[key] = part
		}
		if path.Base(item.name) == "SKILL.md" {
			skillCount++
		}
	}
	if !names["skill.md"] || skillCount != 1 {
		return nil, fmt.Errorf("%w: unique SKILL.md required", ErrInvalid)
	}
	for _, item := range entries {
		for parent := path.Dir(item.name); parent != "."; parent = path.Dir(parent) {
			if names[strings.ToLower(parent)] {
				return nil, fmt.Errorf("%w: file-directory conflict", ErrInvalid)
			}
		}
	}
	m := &Manifest{Format: 1, Files: make([]File, 0, len(entries))}
	zw := zip.NewWriter(&boundedWriter{dst: dst, remaining: limits.ArchiveBytes})
	defer zw.Close()
	for _, item := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		executable := item.mode&0o111 != 0
		h := &zip.FileHeader{Name: item.name, Method: zip.Deflate}
		mode := fs.FileMode(0o644)
		if executable {
			mode = 0o755
		}
		h.SetMode(mode)
		out, err := zw.CreateHeader(h)
		if err != nil {
			return nil, err
		}
		in, err := item.open()
		if err != nil {
			return nil, err
		}
		digest := sha256.New()
		limit := min(limits.FileBytes, limits.TotalBytes-m.TotalBytes)
		n, copyErr := io.Copy(io.MultiWriter(out, digest), io.LimitReader(contextReader{ctx, in}, limit+1))
		closeErr := in.Close()
		if copyErr != nil {
			return nil, copyErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
		if n > limit || n != item.size {
			return nil, fmt.Errorf("%w: actual size differs or exceeds limit", ErrInvalid)
		}
		m.TotalBytes += n
		m.Files = append(m.Files, File{Path: item.name, Bytes: n, SHA256: hex.EncodeToString(digest.Sum(nil)), Executable: executable})
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	canonical, err := json.Marshal(m.Files)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(canonical)
	m.SHA256 = hex.EncodeToString(digest[:])
	return m, nil
}

type contextReader struct {
	ctx context.Context
	src io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(p)
}

type boundedWriter struct {
	dst       io.Writer
	remaining int64
}

func (w *boundedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.remaining {
		return 0, fmt.Errorf("%w: compressed archive limit", ErrInvalid)
	}
	n, err := w.dst.Write(p)
	w.remaining -= int64(n)
	return n, err
}
