package skillbundle

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
)

type PreparedEntry struct {
	Path       string `json:"path"`
	Kind       string `json:"kind"`
	Bytes      int64  `json:"bytes,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
	Executable bool   `json:"executable,omitempty"`
	Target     string `json:"target,omitempty"`
}

type PreparedManifest struct {
	Files      []PreparedEntry `json:"files"`
	TotalBytes int64           `json:"total_bytes"`
	SHA256     string          `json:"sha256"`
}

// NormalizePrepared consumes a frozen container's skill-directory tar. It
// streams file bodies, drops ownership/extended attributes, and emits internal
// symlinks only AFTER all regular files and complete graph validation. Hard
// links, devices, sockets and files below a symlink are never exported.
// On any error the caller must discard the entire destination transaction.
// wrapper is the expected single directory added by Docker's archive API;
// use "" when revalidating an already-normalized private artifact.
func NormalizePrepared(ctx context.Context, input io.Reader, output io.Writer, wrapper string) (*PreparedManifest, error) {
	return normalizeTree(ctx, input, output, wrapper, true, nil)
}

// NormalizeDownloads exports only sanitized declarations, wheelhouse and npm
// cache from the separate download phase. No script, reference, toolchain or
// node_modules tree is allowed to cross this boundary by accident.
func NormalizeDownloads(ctx context.Context, input io.Reader, output io.Writer) (*PreparedManifest, error) {
	return normalizeTree(ctx, input, output, "workspace", false, downloadCachePath)
}

// NormalizePythonSourceDownloads is used only between trusted static planning
// and a separate dependency-only offline builder. It never accepts skills.
func NormalizePythonSourceDownloads(ctx context.Context, input io.Reader, output io.Writer) (*PreparedManifest, error) {
	return normalizeTree(ctx, input, output, "workspace", false, func(name string) bool {
		if name == "python" || name == "python-sources" || name == "build-wheels" || name == "python/requirements.txt" || name == "python/constraints.txt" || name == "python/source-plan.json" {
			return true
		}
		if strings.HasPrefix(name, "build-wheels/") {
			return !strings.Contains(strings.TrimPrefix(name, "build-wheels/"), "/") && strings.HasSuffix(name, ".whl")
		}
		if strings.HasPrefix(name, "python-sources/") {
			return len(strings.TrimPrefix(name, "python-sources/")) == 71 && digestID.MatchString(strings.TrimSuffix(strings.TrimPrefix(name, "python-sources/"), ".tar.gz")) && strings.HasSuffix(name, ".tar.gz")
		}
		return false
	})
}

func NormalizeBuiltPythonWheels(ctx context.Context, input io.Reader, output io.Writer) (*PreparedManifest, error) {
	return normalizeTree(ctx, input, output, "workspace", false, func(name string) bool {
		return name == "wheels" || (strings.HasPrefix(name, "wheels/") && !strings.Contains(strings.TrimPrefix(name, "wheels/"), "/") && strings.HasSuffix(name, ".whl"))
	})
}

func downloadCachePath(name string) bool {
	if name == "wheels" || name == "npm-cache" || name == "node" || name == "python" {
		return true
	}
	if strings.HasPrefix(name, "npm-cache/") {
		return true
	}
	if name == "node/package.json" || name == "node/package-lock.json" || name == "python/requirements.txt" || name == "python/constraints.txt" {
		return true
	}
	return strings.HasPrefix(name, "wheels/") && !strings.Contains(strings.TrimPrefix(name, "wheels/"), "/") && strings.HasSuffix(name, ".whl")
}

func normalizeTree(ctx context.Context, input io.Reader, output io.Writer, wrapper string, prepared bool, allowed func(string) bool) (*PreparedManifest, error) {
	if wrapper != "" && (!SafePath(wrapper) || strings.Contains(wrapper, "/")) {
		return nil, fmt.Errorf("invalid prepared archive wrapper")
	}
	// Covers body + headers + any ignored padding/trailer, not just file sizes.
	bounded := &preparedLimitReader{reader: contextReader{ctx, input}, left: 640 << 20}
	r := tar.NewReader(bounded)
	w := tar.NewWriter(output)
	manifest := &PreparedManifest{}
	entries := make(map[string]PreparedEntry)
	spellings := make(map[string]string)
	var links []PreparedEntry
	skillFound := false
	for count := 0; ; count++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil || count >= 100_000 {
			return nil, fmt.Errorf("invalid or oversized prepared archive")
		}
		name := strings.TrimSuffix(h.Name, "/")
		if wrapper != "" {
			if name == wrapper && h.Typeflag == tar.TypeDir {
				continue
			}
			if !strings.HasPrefix(name, wrapper+"/") {
				return nil, fmt.Errorf("prepared archive leaves its expected root")
			}
			name = strings.TrimPrefix(name, wrapper+"/")
		}
		if !SafePath(name) || h.Size < 0 || h.Size > 256<<20 {
			return nil, fmt.Errorf("invalid prepared archive path or size")
		}
		if !prepared && (allowed == nil || !allowed(name)) {
			return nil, fmt.Errorf("download export contains files outside sanitized dependency cache")
		}
		if _, exists := entries[name]; exists {
			return nil, fmt.Errorf("duplicate prepared archive entry")
		}
		for part := name; part != "."; part = path.Dir(part) {
			key := strings.ToLower(part)
			if previous, exists := spellings[key]; exists && previous != part {
				return nil, fmt.Errorf("case-conflicting prepared archive paths")
			}
			spellings[key] = part
		}
		item := PreparedEntry{Path: name}
		clean := &tar.Header{Name: name, Mode: 0o644, Typeflag: h.Typeflag}
		switch h.Typeflag {
		case tar.TypeDir:
			if h.Size != 0 || h.Linkname != "" {
				return nil, fmt.Errorf("invalid prepared directory")
			}
			item.Kind, clean.Mode = "directory", 0o755
		case tar.TypeReg:
			if h.Linkname != "" || h.Size > (512<<20)-manifest.TotalBytes {
				return nil, fmt.Errorf("prepared artifact expanded limit exceeded")
			}
			item.Kind, item.Bytes, item.Executable = "file", h.Size, h.Mode&0o111 != 0
			clean.Size = h.Size
			if item.Executable {
				clean.Mode = 0o755
			}
		case tar.TypeSymlink:
			if !prepared || h.Size != 0 || !safePreparedLink(h.Linkname) {
				return nil, fmt.Errorf("invalid prepared symlink")
			}
			item.Kind, item.Target = "symlink", h.Linkname
			links = append(links, item)
		default:
			return nil, fmt.Errorf("unsupported prepared file type")
		}
		if item.Kind != "symlink" {
			if err := w.WriteHeader(clean); err != nil {
				return nil, err
			}
			if item.Kind == "file" {
				digest := sha256.New()
				if _, err := io.CopyN(io.MultiWriter(w, digest), r, item.Bytes); err != nil {
					return nil, err
				}
				item.SHA256 = hex.EncodeToString(digest.Sum(nil))
				manifest.TotalBytes += item.Bytes
			}
		}
		if name == "SKILL.md" && item.Kind == "file" {
			skillFound = true
		}
		entries[name] = item
		manifest.Files = append(manifest.Files, item)
	}
	if prepared && !skillFound {
		return nil, fmt.Errorf("prepared artifact has no regular SKILL.md")
	}
	if _, err := io.Copy(io.Discard, bounded); err != nil {
		return nil, err
	}
	// Derive implicit directories; an archive may omit explicit directory
	// headers, but no file may ever be written through a link or regular file.
	for name := range entries {
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if entry, exists := entries[parent]; exists && entry.Kind != "directory" {
				return nil, fmt.Errorf("prepared path descends through a non-directory")
			}
		}
	}
	directories := make(map[string]bool)
	for name, entry := range entries {
		if entry.Kind == "directory" {
			directories[name] = true
		}
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			directories[parent] = true
		}
	}
	for _, link := range links {
		if err := validatePreparedLink(link, entries, directories); err != nil {
			return nil, err
		}
		if err := w.WriteHeader(&tar.Header{Name: link.Path, Typeflag: tar.TypeSymlink, Mode: 0o777, Linkname: link.Target}); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	sort.Slice(manifest.Files, func(i, j int) bool { return manifest.Files[i].Path < manifest.Files[j].Path })
	canonical, err := json.Marshal(manifest.Files)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(canonical)
	manifest.SHA256 = hex.EncodeToString(digest[:])
	return manifest, nil
}

func safePreparedLink(target string) bool {
	if target == "" || len(target) > 1024 || path.IsAbs(target) {
		return false
	}
	for _, part := range strings.Split(target, "/") {
		if part != "." && part != ".." && !SafePath(part) {
			return false
		}
	}
	return true
}

// Follow components in kernel order: cleaning .. before following a parent
// symlink can incorrectly approve a link that actually leaves the skill root.
func validatePreparedLink(link PreparedEntry, entries map[string]PreparedEntry, directories map[string]bool) error {
	var current []string
	if parent := path.Dir(link.Path); parent != "." {
		current = strings.Split(parent, "/")
	}
	pending := strings.Split(link.Target, "/")
	hops := 0
	for len(pending) > 0 {
		part := pending[0]
		pending = pending[1:]
		switch part {
		case ".":
			continue
		case "..":
			if len(current) == 0 {
				return fmt.Errorf("prepared link escapes the skill root")
			}
			current = current[:len(current)-1]
		default:
			current = append(current, part)
			if entry, exists := entries[strings.Join(current, "/")]; exists && entry.Kind == "symlink" {
				hops++
				if hops > 40 {
					return fmt.Errorf("cyclic prepared link")
				}
				current = current[:len(current)-1]
				pending = append(strings.Split(entry.Target, "/"), pending...)
			}
		}
	}
	resolved := strings.Join(current, "/")
	if entry, exists := entries[resolved]; (exists && entry.Kind != "symlink") || directories[resolved] {
		return nil
	}
	return fmt.Errorf("prepared link target is not an internal artifact entry")
}

type preparedLimitReader struct {
	reader io.Reader
	left   int64
}

func (r *preparedLimitReader) Read(p []byte) (int, error) {
	if r.left < 0 {
		return 0, fmt.Errorf("prepared archive byte limit exceeded")
	}
	if int64(len(p)) > r.left+1 {
		p = p[:r.left+1]
	}
	n, err := r.reader.Read(p)
	r.left -= int64(n)
	if r.left < 0 {
		return 0, fmt.Errorf("prepared archive byte limit exceeded")
	}
	return n, err
}
