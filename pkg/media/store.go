// SPDX-License-Identifier: Apache-2.0

// Package media provides blob storage backends, content sniffing, filename
// sanitizing and URL signing for chat media attachments.
package media

import (
	"context"
	"errors"
	"io"
)

// ErrNotFound is returned when an object does not exist in the store.
var ErrNotFound = errors.New("media: object not found")

// ErrInvalidKey is returned for keys that are empty, absolute, contain "..",
// backslashes, or would otherwise escape the store root.
var ErrInvalidKey = errors.New("media: invalid key")

// Store is a blob backend. Keys are opaque relative paths like
// "media/2026/12/att_<hex>".
type Store interface {
	Backend() string // "fs" or "s3"
	Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error
	Delete(ctx context.Context, key string) error // missing object is NOT an error
}
