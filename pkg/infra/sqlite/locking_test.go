// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Another process (here a second store) writing between a transaction's first
// read and its first write must not fail the transaction.
func TestTransactionSurvivesConcurrentWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sharkfin.db")
	daemon, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer daemon.Close()
	if _, err := daemon.UpsertIdentity("auth-alice", "alice", "Alice", "user", "user"); err != nil {
		t.Fatal(err)
	}
	cli, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()

	tx, err := daemon.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRow("SELECT COUNT(*) FROM identities").Scan(&n); err != nil {
		t.Fatal(err)
	}

	cliDone := make(chan error, 1)
	// The first identity is an admin, so this changes the row.
	go func() { cliDone <- cli.SetUserRole("alice", "user") }()
	select {
	case err := <-cliDone: // committed inside our transaction
		cliDone <- err
	case <-time.After(200 * time.Millisecond): // waiting for our write lock
	}

	if _, err := tx.Exec("UPDATE identities SET display_name = 'A' WHERE username = 'alice'"); err != nil {
		t.Fatalf("write after a concurrent commit: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-cliDone; err != nil {
		t.Fatalf("concurrent writer: %v", err)
	}
}

func TestOpenWaitsForLockedDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sharkfin.db")
	other, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	conn, err := other.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(context.Background(), "BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}

	opened := make(chan error, 1)
	go func() {
		s, err := Open(path)
		if err == nil {
			err = s.Close()
		}
		opened <- err
	}()
	select {
	case err := <-opened:
		t.Fatalf("Open returned while the database was locked: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if _, err := conn.ExecContext(context.Background(), "COMMIT"); err != nil {
		t.Fatal(err)
	}
	if err := <-opened; err != nil {
		t.Fatalf("Open after the lock was released: %v", err)
	}
}

func TestConnectionPragmas(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "sharkfin.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for pragma, want := range map[string]string{
		"busy_timeout": "5000", "foreign_keys": "1", "journal_mode": "wal",
		"synchronous": "1", "wal_autocheckpoint": "1000",
		"journal_size_limit": "67108864",
	} {
		var got string
		if err := s.db.QueryRow("PRAGMA " + pragma).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s = %s, want %s", pragma, got, want)
		}
	}
}

// A reader in another process (such as Litestream) that keeps its snapshot
// open stops checkpoints from resetting the WAL, so it grows. Once the reader
// is gone, the file must shrink again instead of keeping its peak size.
func TestWALShrinksAfterStalledCheckpoint(t *testing.T) {
	const limit = 64 << 20
	path := filepath.Join(t.TempDir(), "sharkfin.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.db.Exec("CREATE TABLE wal_filler (id INTEGER PRIMARY KEY, data BLOB)"); err != nil {
		t.Fatal(err)
	}
	walSize := func() int64 {
		t.Helper()
		info, err := os.Stat(path + "-wal")
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}

	other, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	reader, err := other.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Rollback()
	var n int
	// The snapshot starts at the first read, not at BEGIN.
	if err := reader.QueryRow("SELECT COUNT(*) FROM wal_filler").Scan(&n); err != nil {
		t.Fatal(err)
	}

	// Rewriting one row keeps the database small while the WAL grows.
	for range 9 {
		if _, err := s.db.Exec("INSERT OR REPLACE INTO wal_filler VALUES (1, zeroblob(?))", 8<<20); err != nil {
			t.Fatal(err)
		}
	}
	if size := walSize(); size <= limit {
		t.Fatalf("WAL is %d bytes with a reader open, want more than %d", size, limit)
	}
	if err := reader.Rollback(); err != nil {
		t.Fatal(err)
	}

	// The first commit checkpoints the whole WAL. The next one starts it over
	// and cuts the file; a few more make the test independent of that detail.
	for range 5 {
		if _, err := s.db.Exec("INSERT INTO wal_filler (data) VALUES (randomblob(100))"); err != nil {
			t.Fatal(err)
		}
	}
	if size := walSize(); size > limit {
		t.Errorf("WAL is still %d bytes after a checkpoint, want at most %d", size, limit)
	}
}
