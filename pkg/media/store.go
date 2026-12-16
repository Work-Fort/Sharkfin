// SPDX-License-Identifier: Apache-2.0

// Package media provides blob storage backends, content sniffing, filename
// sanitizing and URL signing for chat media attachments.
package media

import (
	"context"
	"errors"
	"io"
	"time"
)

// ErrNotFound is returned when an object does not exist in the store.
var ErrNotFound = errors.New("media: object not found")

// ErrInvalidKey is returned for keys that are empty, absolute, contain "..",
// backslashes, or would otherwise escape the store root.
var ErrInvalidKey = errors.New("media: invalid key")

// ErrUnservable is returned by CheckServable for a store with no read path.
var ErrUnservable = errors.New("media: store implements neither SeekOpener nor RangeGetter")

// Store is the blob storage port. Keys are opaque relative paths like
// "media/2026/12/att_<hex>".
//
// A Store must also offer a read path, SeekOpener or RangeGetter, and may
// implement Presigner to hand clients direct URLs. Callers pick between them
// by capability, never by concrete adapter type.
type Store interface {
	Backend() string // short name for logs and config, e.g. "fs" or "s3"
	Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error
	Delete(ctx context.Context, key string) error // missing object is NOT an error
}

// SeekOpener is a store whose objects can be opened as seekable streams. The
// caller serves them itself, handling Range and conditional requests. A
// missing object returns an error wrapping ErrNotFound.
type SeekOpener interface {
	Open(ctx context.Context, key string) (io.ReadSeekCloser, error)
}

// RangeGetter is a store that answers ranged and conditional reads itself.
// rangeHdr and ifNoneMatch are the raw request header values ("" if absent).
// A missing object returns an error wrapping ErrNotFound.
type RangeGetter interface {
	Get(ctx context.Context, key, rangeHdr, ifNoneMatch string) (*Object, error)
}

// Presigner is a store that can issue an absolute URL clients fetch directly,
// valid for ttl, that forces the given Content-Type and Content-Disposition.
type Presigner interface {
	Presign(ctx context.Context, key string, ttl time.Duration, contentType, contentDisposition string) (string, error)
}

// Object is the result of a RangeGetter read. Status is the HTTP status to
// relay (200, 206, 304 or 416); Body is nil for 304 and 416.
type Object struct {
	Body          io.ReadCloser
	Status        int
	ContentLength int64
	ContentRange  string
	ETag          string
}

// CheckServable reports ErrUnservable unless s offers a read path.
func CheckServable(s Store) error {
	switch s.(type) {
	case SeekOpener, RangeGetter:
		return nil
	}
	return ErrUnservable
}
