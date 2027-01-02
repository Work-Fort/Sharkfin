// SPDX-License-Identifier: Apache-2.0

// Package dbmedia keeps attachments in Sharkfin's own SQLite or PostgreSQL
// database, for a small server without object storage. It implements the ports of
// pkg/media.
package dbmedia

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Work-Fort/sharkfin/pkg/media"
)

// chunkSize is how much of a file one row holds, and so how much of it a read or
// write has in memory.
const chunkSize = 1 << 20

// Dialect is the SQL of a database.
type Dialect int

const (
	SQLite Dialect = iota
	Postgres
)

// Store stores blobs in the tables media_blobs and media_blob_chunks.
type Store struct {
	db      *sql.DB
	dialect Dialect
}

var (
	_ media.Store       = (*Store)(nil)
	_ media.RangeGetter = (*Store)(nil)
)

// New returns a store on a database with Sharkfin's migrations. It doesn't close db.
func New(db *sql.DB, d Dialect) *Store { return &Store{db: db, dialect: d} }

// Backend returns "db".
func (s *Store) Backend() string { return "db" }

// bind writes the "?" of a query as the database wants them.
func (s *Store) bind(query string) string {
	if s.dialect == SQLite {
		return query
	}
	var b strings.Builder
	n := 0
	for _, c := range query {
		if c != '?' {
			b.WriteRune(c)
			continue
		}
		n++
		b.WriteString("$" + strconv.Itoa(n))
	}
	return b.String()
}

func checkKey(key string) error {
	if key == "" || strings.HasPrefix(key, "/") || strings.Contains(key, "..") || strings.ContainsAny(key, "\\\x00") {
		return fmt.Errorf("%w: %q", media.ErrInvalidKey, key)
	}
	return nil
}

// Put stores r at key in one transaction, in place of what was there. If size >= 0
// the number of bytes read must equal it.
func (s *Store) Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	if err := s.put(ctx, key, r, size, contentType); err != nil {
		return fmt.Errorf("media: db put %q: %w", key, err)
	}
	return nil
}

func (s *Store) put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM media_blobs WHERE object_key = ?`), key); err != nil {
		return err
	}
	id := uuid.NewString()
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO media_blobs (object_key, blob_id, content_type, size_bytes, created_at)
		VALUES (?, ?, ?, 0, ?)`), key, id, contentType, time.Now().UTC()); err != nil {
		return err
	}
	var written int64
	buf := make([]byte, chunkSize)
	for position := 0; ; position++ {
		n, err := io.ReadFull(r, buf)
		if n > 0 {
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO media_blob_chunks (blob_id, position, data) VALUES (?, ?, ?)`),
				id, position, buf[:n]); err != nil {
				return err
			}
			written += int64(n)
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			break
		}
		if err != nil {
			return err
		}
	}
	if size >= 0 && written != size {
		return fmt.Errorf("read %d bytes, expected %d", written, size)
	}
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE media_blobs SET size_bytes = ? WHERE blob_id = ?`), written, id); err != nil {
		return err
	}
	return tx.Commit()
}

// Delete removes key. A missing object is not an error.
func (s *Store) Delete(ctx context.Context, key string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, s.bind(`DELETE FROM media_blobs WHERE object_key = ?`), key); err != nil {
		return fmt.Errorf("media: db delete %q: %w", key, err)
	}
	return nil
}

// Get implements media.RangeGetter. The body reads one chunk at a time and holds
// no connection in between. It fails if the file is deleted meanwhile.
func (s *Store) Get(ctx context.Context, key, rangeHdr, ifNoneMatch string) (*media.Object, error) {
	if err := checkKey(key); err != nil {
		return nil, err
	}
	var id string
	var size int64
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT blob_id, size_bytes FROM media_blobs WHERE object_key = ?`), key).Scan(&id, &size)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: %q", media.ErrNotFound, key)
	}
	if err != nil {
		return nil, fmt.Errorf("media: db get %q: %w", key, err)
	}
	etag := `"` + id + `"`
	if ifNoneMatch == "*" || (ifNoneMatch != "" && strings.Contains(ifNoneMatch, etag)) {
		return &media.Object{Status: http.StatusNotModified, ETag: etag}, nil
	}
	start, end, partial, ok := parseRange(rangeHdr, size)
	if !ok {
		return &media.Object{Status: http.StatusRequestedRangeNotSatisfiable, ContentRange: fmt.Sprintf("bytes */%d", size)}, nil
	}
	out := &media.Object{
		Body: &reader{ctx: ctx, store: s, id: id, offset: start, end: end}, Status: http.StatusOK, ContentLength: end - start, ETag: etag,
	}
	if partial {
		out.Status, out.ContentRange = http.StatusPartialContent, fmt.Sprintf("bytes %d-%d/%d", start, end-1, size)
	}
	return out, nil
}

// parseRange returns the bytes [start, end) that a Range header asks for: all of
// them for a header that is malformed or has several ranges, which a server may
// ignore. ok is false when the file has none of them.
func parseRange(header string, size int64) (start, end int64, partial, ok bool) {
	spec, isBytes := strings.CutPrefix(strings.TrimSpace(header), "bytes=")
	first, last, isRange := strings.Cut(strings.TrimSpace(spec), "-")
	if !isBytes || !isRange || strings.Contains(spec, ",") {
		return 0, size, false, true
	}
	number := func(s string) (int64, bool) {
		n, err := strconv.ParseUint(s, 10, 63)
		return int64(n), err == nil
	}
	if first == "" { // the last n bytes
		n, valid := number(last)
		if !valid {
			return 0, size, false, true
		}
		if n == 0 || size == 0 {
			return 0, 0, false, false
		}
		return size - min(n, size), size, true, true
	}
	start, valid := number(first)
	end = size
	if last != "" && valid {
		var n int64
		if n, valid = number(last); valid && n < start {
			valid = false
		}
		end = min(n, size-1) + 1
	}
	if !valid {
		return 0, size, false, true
	}
	if start >= size {
		return 0, 0, false, false
	}
	return start, end, true, true
}

// reader reads the bytes [offset, end) of a blob.
type reader struct {
	ctx         context.Context
	store       *Store
	id          string
	offset, end int64
	chunk       bytes.Reader
}

func (r *reader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.chunk.Len() == 0 {
		if r.offset >= r.end {
			return 0, io.EOF
		}
		var data []byte
		if err := r.store.db.QueryRowContext(r.ctx, r.store.bind(`SELECT data FROM media_blob_chunks WHERE blob_id = ? AND position = ?`),
			r.id, r.offset/chunkSize).Scan(&data); err != nil {
			return 0, fmt.Errorf("media: db read: %w", err)
		}
		from := r.offset % chunkSize
		to := min(int64(len(data)), from+r.end-r.offset)
		if from >= to {
			return 0, io.ErrUnexpectedEOF
		}
		r.chunk.Reset(data[from:to])
		r.offset += to - from
	}
	return r.chunk.Read(p)
}

func (r *reader) Close() error { return nil }
