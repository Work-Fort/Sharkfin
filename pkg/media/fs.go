// SPDX-License-Identifier: Apache-2.0

package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// FSStore stores blobs on the local filesystem under a root directory.
type FSStore struct {
	root string
}

var (
	_ Store      = (*FSStore)(nil)
	_ SeekOpener = (*FSStore)(nil)
)

// NewFSStore creates root (mode 0700) if needed and returns a store rooted
// there.
func NewFSStore(root string) (*FSStore, error) {
	if root == "" {
		return nil, errors.New("media: fs root is required")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("media: resolve fs root: %w", err)
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return nil, fmt.Errorf("media: create fs root: %w", err)
	}
	return &FSStore{root: abs}, nil
}

// Backend returns "fs".
func (s *FSStore) Backend() string { return "fs" }

// Root returns the absolute root directory.
func (s *FSStore) Root() string { return s.root }

// path validates key and returns its absolute location under root.
func (s *FSStore) path(key string) (string, error) {
	if key == "" ||
		strings.HasPrefix(key, "/") ||
		filepath.IsAbs(key) ||
		strings.Contains(key, "..") ||
		strings.Contains(key, "\\") ||
		strings.ContainsRune(key, 0) ||
		path.Clean(key) != key ||
		!filepath.IsLocal(filepath.FromSlash(key)) {
		return "", fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	p := filepath.Join(s.root, filepath.FromSlash(key))
	rel, err := filepath.Rel(s.root, p)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	return p, nil
}

// Put writes r to key atomically (temp file in the target directory, fsync,
// rename). Files are created 0600 and directories 0700. If size >= 0 the
// number of bytes copied must equal size.
func (s *FSStore) Put(ctx context.Context, key string, r io.Reader, size int64, _ string) (err error) {
	p, err := s.path(key)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("media: mkdir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return fmt.Errorf("media: create temp: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if err = tmp.Chmod(0o600); err != nil {
		return fmt.Errorf("media: chmod: %w", err)
	}
	n, err := io.Copy(tmp, ctxReader{ctx: ctx, r: r})
	if err != nil {
		return fmt.Errorf("media: write %q: %w", key, err)
	}
	if size >= 0 && n != size {
		err = fmt.Errorf("media: write %q: wrote %d bytes, expected %d", key, n, size)
		return err
	}
	if err = tmp.Sync(); err != nil {
		return fmt.Errorf("media: sync: %w", err)
	}
	if err = tmp.Close(); err != nil {
		return fmt.Errorf("media: close: %w", err)
	}
	if err = os.Rename(tmp.Name(), p); err != nil {
		return fmt.Errorf("media: rename: %w", err)
	}
	return nil
}

// Open opens key for reading (e.g. for http.ServeContent). A missing object
// returns an error wrapping ErrNotFound.
func (s *FSStore) Open(_ context.Context, key string) (io.ReadSeekCloser, error) {
	p, err := s.path(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p) //nolint:gosec // path validated to stay under root
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: %q", ErrNotFound, key)
		}
		return nil, err
	}
	return f, nil
}

// Delete removes key. A missing object is not an error.
func (s *FSStore) Delete(_ context.Context, key string) error {
	p, err := s.path(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("media: delete %q: %w", key, err)
	}
	return nil
}

// ctxReader aborts a copy once ctx is cancelled.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
