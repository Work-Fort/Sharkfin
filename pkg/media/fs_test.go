// SPDX-License-Identifier: Apache-2.0

package media

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFSStoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "media-root")
	s, err := NewFSStore(root)
	if err != nil {
		t.Fatal(err)
	}
	if s.Backend() != "fs" {
		t.Fatalf("Backend() = %q", s.Backend())
	}
	if fi, err := os.Stat(root); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("root mode: %v %v", fi, err)
	}

	key := "media/2026/12/" + NewAttachmentID()
	data := []byte("hello media")
	if err := s.Put(ctx, key, bytes.NewReader(data), int64(len(data)), "text/plain"); err != nil {
		t.Fatal(err)
	}

	p := filepath.Join(root, filepath.FromSlash(key))
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %v, want 0600", fi.Mode().Perm())
	}
	di, err := os.Stat(filepath.Dir(p))
	if err != nil || di.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode = %v %v, want 0700", di.Mode().Perm(), err)
	}
	entries, _ := os.ReadDir(filepath.Dir(p))
	if len(entries) != 1 {
		t.Fatalf("leftover temp files: %v", entries)
	}

	f, err := s.Open(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(f)
	_ = f.Close()
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("read back %q, %v", got, err)
	}

	// Overwrite is atomic and replaces content.
	if err := s.Put(ctx, key, strings.NewReader("v2"), 2, ""); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "v2" {
		t.Fatalf("overwrite content = %q", b)
	}

	if err := s.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open(context.Background(), key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Open after delete err = %v, want ErrNotFound", err)
	}
	if err := s.Delete(ctx, key); err != nil {
		t.Fatalf("Delete missing = %v, want nil", err)
	}
	if err := s.Delete(ctx, "media/never/existed"); err != nil {
		t.Fatalf("Delete never-existed = %v, want nil", err)
	}
}

func TestFSStoreSizeMismatch(t *testing.T) {
	s, err := NewFSStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	err = s.Put(context.Background(), "a/b", strings.NewReader("abc"), 10, "")
	if err == nil {
		t.Fatal("expected size mismatch error")
	}
	if _, err := s.Open(context.Background(), "a/b"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("partial file visible: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Join(s.Root(), "a"))
	if len(entries) != 0 {
		t.Fatalf("temp file not cleaned: %v", entries)
	}
}

func TestFSStoreRejectsBadKeys(t *testing.T) {
	ctx := context.Background()
	s, err := NewFSStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		"",
		"/etc/passwd",
		"../escape",
		"media/../../escape",
		"media/..",
		"..",
		".",
		`media\..\x`,
		`media\x`,
		"media//x",
		"./media/x",
		"media/x/",
		"media/\x00x",
	} {
		t.Run(key, func(t *testing.T) {
			if err := s.Put(ctx, key, strings.NewReader("x"), 1, ""); !errors.Is(err, ErrInvalidKey) {
				t.Errorf("Put(%q) err = %v, want ErrInvalidKey", key, err)
			}
			if _, err := s.Open(context.Background(), key); !errors.Is(err, ErrInvalidKey) {
				t.Errorf("Open(%q) err = %v, want ErrInvalidKey", key, err)
			}
			if err := s.Delete(ctx, key); !errors.Is(err, ErrInvalidKey) {
				t.Errorf("Delete(%q) err = %v, want ErrInvalidKey", key, err)
			}
		})
	}
}
