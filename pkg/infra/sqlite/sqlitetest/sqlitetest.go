// SPDX-License-Identifier: Apache-2.0

// Package sqlitetest opens SQLite stores for tests without replaying every
// migration each time. Under the race detector the migrations take far longer
// than most tests do.
package sqlitetest

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite"
)

// template returns the bytes of a freshly migrated database, built once per
// test binary.
var template = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "sharkfin-sqlitetest-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)

	path := filepath.Join(dir, "template.db")
	s, err := sqlite.Open(path)
	if err != nil {
		return nil, err
	}
	// Closing the last connection checkpoints the WAL into the main file, so
	// that file alone is the whole database.
	if err := s.Close(); err != nil {
		return nil, err
	}
	if fi, err := os.Stat(path + "-wal"); err == nil && fi.Size() > 0 {
		return nil, fmt.Errorf("template database still has a WAL of %d bytes", fi.Size())
	}
	return os.ReadFile(path)
})

// Open returns a store on its own new database, in the state sqlite.Open
// leaves an empty one. The caller closes it.
func Open(t testing.TB) (domain.BackupStore, error) {
	t.Helper()
	return OpenAt(filepath.Join(t.TempDir(), "s.db"))
}

// OpenAt is Open for a test that needs the database file. Nothing may exist
// at path yet.
func OpenAt(path string) (domain.BackupStore, error) {
	db, err := template()
	if err != nil {
		return nil, fmt.Errorf("build template database: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	if _, err := f.Write(db); err != nil {
		f.Close()
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	return sqlite.Open(path)
}
