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

// ErrPrecondition is returned when an object is not, or no longer, in the state
// that a conditional read or copy asked for.
var ErrPrecondition = errors.New("media: object precondition failed")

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

// UploadRequest is a signed request that stores one object. It must be sent with
// exactly these headers and without credentials.
type UploadRequest struct {
	URL     string
	Method  string
	Headers map[string]string
}

// ObjectInfo describes a stored object. ETag identifies its content and is never
// taken for a digest of it.
type ObjectInfo struct {
	Size int64
	ETag string
}

// DirectUploader is a store that clients send files to themselves. A file
// arrives under a staging key, and Promote copies it to the key it stays at.
type DirectUploader interface {
	Presigner
	// PresignUpload signs a request that creates key with exactly size bytes, and
	// fails while there is an object at key.
	PresignUpload(ctx context.Context, key string, size int64, ttl time.Duration) (*UploadRequest, error)
	// Head returns an error wrapping ErrNotFound only when the store says that
	// there is no such object.
	Head(ctx context.Context, key string) (ObjectInfo, error)
	// ReadStart returns up to n bytes from the start of the object with this ETag,
	// or an error wrapping ErrPrecondition when the object is another one now.
	ReadStart(ctx context.Context, key, etag string, n int64) ([]byte, error)
	// Promote copies, inside the store, the object with this ETag to a key that
	// doesn't exist yet. It returns an error wrapping ErrPrecondition when from is
	// another object now or to exists.
	Promote(ctx context.Context, from, to, etag string) error
}

// UploadQuota limits what direct uploads may store. Keys are those of the stored
// objects, each used once. Every call may be repeated, also after it succeeded,
// and an error means that it will be.
type UploadQuota interface {
	// Reserve sets size bytes aside for key, in one step with the check that they
	// are left. It returns an error wrapping ErrQuotaExceeded when they aren't.
	Reserve(ctx context.Context, key string, size int64) error
	// Commit turns the reservation of key into use. It does nothing for a key
	// without one, such as one that was released.
	Commit(ctx context.Context, key string) error
	// Release gives back what key reserved or uses, and does nothing for a key
	// that has neither.
	Release(ctx context.Context, key string) error
}

// ErrQuotaExceeded is returned by UploadQuota.Reserve.
var ErrQuotaExceeded = errors.New("media: storage quota exceeded")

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
