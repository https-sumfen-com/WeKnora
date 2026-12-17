package skillbundle

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
)

var publishedID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)

// Published resolves a catalog ID under the platform-managed market directory.
// There is deliberately no URL, uploaded body or caller-supplied file path.
// The returned kind is the immutable version's provenance, not an instruction
// to run the old workspace image installer.
func Published(ctx context.Context, marketDirectory, id string, dst io.Writer, limits Limits) (*Manifest, string, error) {
	if !publishedID.MatchString(id) {
		return nil, "", fmt.Errorf("%w: invalid market ID", ErrInvalid)
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	market, err := os.OpenRoot(marketDirectory)
	if err != nil {
		return nil, "", err
	}
	defer market.Close()
	root, err := market.OpenRoot("skills")
	if err != nil {
		return nil, "", err
	}
	defer root.Close()
	directory, dirErr := root.Lstat(id)
	archive, zipErr := root.Lstat(id + ".zip")
	if dirErr != nil && !errors.Is(dirErr, fs.ErrNotExist) {
		return nil, "", dirErr
	}
	if zipErr != nil && !errors.Is(zipErr, fs.ErrNotExist) {
		return nil, "", zipErr
	}
	if dirErr == nil && zipErr == nil {
		return nil, "", fmt.Errorf("%w: ambiguous published source", ErrInvalid)
	}
	if dirErr == nil {
		if !directory.IsDir() || directory.Mode()&os.ModeSymlink != 0 {
			return nil, "", fmt.Errorf("%w: unsafe published directory", ErrInvalid)
		}
		skill, err := root.OpenRoot(id)
		if err != nil {
			return nil, "", err
		}
		defer skill.Close()
		m, err := DirectoryRoot(ctx, skill, dst, limits)
		return m, "dir", err
	}
	if zipErr == nil {
		if !archive.Mode().IsRegular() {
			return nil, "", fmt.Errorf("%w: unsafe published ZIP", ErrInvalid)
		}
		f, err := root.Open(id + ".zip")
		if err != nil {
			return nil, "", err
		}
		defer f.Close()
		current, err := f.Stat()
		if err != nil {
			return nil, "", err
		}
		if !current.Mode().IsRegular() || !os.SameFile(archive, current) {
			return nil, "", fmt.Errorf("%w: published ZIP changed while opening", ErrInvalid)
		}
		m, err := ZIP(ctx, f, current.Size(), dst, limits)
		return m, "zip", err
	}
	return nil, "", fs.ErrNotExist
}
