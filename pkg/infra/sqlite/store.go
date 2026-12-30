// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"strings"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/google/uuid"
	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite"
)

// Compile-time check that Store implements domain.Store.
var _ domain.Store = (*Store)(nil)

//go:embed migrations/*.sql
var embedMigrations embed.FS

// Store implements domain.Store backed by SQLite.
type Store struct {
	db *sql.DB
}

// connParams configures every connection. They belong in the DSN, not in
// statements run after opening: the driver applies busy_timeout before the
// other pragmas, so switching to WAL waits for another process instead of
// failing at once, and a connection reopened by the pool is configured too.
//
// _txlock=immediate takes the write lock when a transaction begins. With the
// default (deferred), a transaction that reads first fails with "database is
// locked" when another process, such as the admin CLI, commits before its
// first write. SQLite does not apply busy_timeout to that case.
//
// synchronous=NORMAL is safe with WAL: only WAL writes skip fsync, the main DB
// is still fsynced on checkpoint. ~12% write throughput gain.
//
// wal_autocheckpoint caps WAL growth; 1000 pages ~ 4 MB triggers a checkpoint.
//
// journal_size_limit cuts the WAL file back to 64 MB when it starts over after
// a checkpoint. A reader that holds its snapshot open, such as Litestream,
// blocks that and lets the WAL grow without bound; by default SQLite then
// reuses the file at its peak size and never gives the disk space back.
const connParams = "_txlock=immediate" +
	"&_pragma=busy_timeout(5000)" +
	"&_pragma=foreign_keys(1)" +
	"&_pragma=journal_mode(WAL)" +
	"&_pragma=synchronous(NORMAL)" +
	"&_pragma=wal_autocheckpoint(1000)" +
	"&_pragma=journal_size_limit(67108864)"

func withConnParams(path string) string {
	if strings.Contains(path, "?") {
		return path + "&" + connParams
	}
	return path + "?" + connParams
}

// Open opens an SQLite database and runs migrations.
func Open(path string) (*Store, error) {
	sqldb, err := sql.Open("sqlite", withConnParams(path))
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}

	// SQLite supports only one writer at a time. Limiting the pool to a
	// single connection avoids "database is locked" contention.
	sqldb.SetMaxOpenConns(1)

	if err := runMigrations(sqldb); err != nil {
		sqldb.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}

	// Seed a default "general" channel on first run.
	var channelCount int
	_ = sqldb.QueryRow("SELECT COUNT(*) FROM channels").Scan(&channelCount)
	if channelCount == 0 {
		_, _ = sqldb.Exec("INSERT INTO channels (uuid, name, public, type, default_level) VALUES (?, 'general', 1, 'channel', 'all')", uuid.New().String())
	}

	return &Store{db: sqldb}, nil
}

// Ping runs a trivial query so a wedged connection pool (not just a closed
// handle) is reported.
func (s *Store) Ping(ctx context.Context) error {
	var one int
	return s.db.QueryRowContext(ctx, "SELECT 1").Scan(&one)
}

// Close closes the database connection.
func (s *Store) Close() error {
	return s.db.Close()
}

func runMigrations(db *sql.DB) error {
	fsys, err := fs.Sub(embedMigrations, "migrations")
	if err != nil {
		return fmt.Errorf("migrations fs: %w", err)
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, fsys, goose.WithGoMigrations(backfillReferences))
	if err != nil {
		return fmt.Errorf("goose provider: %w", err)
	}
	if _, err := provider.Up(context.Background()); err != nil {
		return fmt.Errorf("goose up: %w", err)
	}
	return nil
}
