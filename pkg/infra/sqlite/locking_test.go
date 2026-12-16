// SPDX-License-Identifier: Apache-2.0
package sqlite

import (
	"context"
	"database/sql"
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
