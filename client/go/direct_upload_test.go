// SPDX-License-Identifier: Apache-2.0
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// directServer is a Sharkfin server with an object store of its own.
type directServer struct {
	t            *testing.T
	api, storage *httptest.Server
	init         map[string]any
	commits      int
	streamed     []byte
	stored       []byte

	initStatus, putStatus int
	failCommits           int
}

func newDirectServer(t *testing.T) *directServer {
	s := &directServer{t: t, initStatus: http.StatusCreated, putStatus: http.StatusOK}
	s.storage = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.Header.Get("Authorization") != "" || r.Header.Get("If-None-Match") != "*" ||
			r.Header.Get("Content-Type") != "application/octet-stream" {
			t.Errorf("upload = %s %v", r.Method, r.Header)
		}
		s.stored, _ = io.ReadAll(r.Body)
		if r.ContentLength != int64(len(s.stored)) {
			t.Errorf("Content-Length = %d, want %d", r.ContentLength, len(s.stored))
		}
		w.WriteHeader(s.putStatus)
	}))
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/media/config", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"enabled":true,"max_upload_bytes":64,"direct_upload":true}`)
	})
	mux.HandleFunc("POST /api/v1/channels/general/attachments/direct-uploads", func(w http.ResponseWriter, r *http.Request) {
		s.init = nil
		if err := json.NewDecoder(r.Body).Decode(&s.init); err != nil {
			t.Error(err)
		}
		w.WriteHeader(s.initStatus)
		json.NewEncoder(w).Encode(map[string]any{
			"upload_id": "up1", "upload_url": s.storage.URL + "/bucket/pending/up1?X-Amz-Signature=secret", "method": "PUT",
			"headers": map[string]string{"Content-Type": "application/octet-stream", "Content-Length": "5", "If-None-Match": "*"},
		})
	})
	mux.HandleFunc("POST /api/v1/channels/general/attachments/direct-uploads/up1/commit", func(w http.ResponseWriter, _ *http.Request) {
		s.commits++
		if s.commits <= s.failCommits {
			http.Error(w, "try again", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusCreated)
		io.WriteString(w, `{"attachment":{"id":"att_1","url":"/media/att_1"}}`)
	})
	mux.HandleFunc("POST /api/v1/channels/general/attachments", func(w http.ResponseWriter, r *http.Request) {
		s.streamed, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusCreated)
		io.WriteString(w, `{"attachment":{"id":"att_streamed"}}`)
	})
	s.api = httptest.NewServer(mux)
	t.Cleanup(func() { s.api.Close(); s.storage.Close() })
	old := commitRetryDelay
	commitRetryDelay = time.Millisecond
	t.Cleanup(func() { commitRetryDelay = old })
	return s
}

func (s *directServer) upload(r io.Reader, opts *UploadOpts) (*Attachment, error) {
	return NewRESTClient(s.api.URL, WithAPIKey("tok")).UploadAttachment(context.Background(), "general", "a.bin", r, opts)
}

func TestUploadAttachmentDirect(t *testing.T) {
	width := 7
	seekable := strings.NewReader("xxhello")
	seekable.Seek(2, io.SeekStart)
	type onlySeeker struct{ io.ReadSeeker }
	for name, tc := range map[string]struct {
		body io.Reader
		opts *UploadOpts
	}{
		"in memory":    {bytes.NewReader([]byte("hello")), nil},
		"given size":   {nonSeeker{strings.NewReader("hello")}, &UploadOpts{Size: 5, ContentType: "image/png", Width: &width}},
		"seekable":     {onlySeeker{seekable}, nil},
		"unknown size": {nonSeeker{strings.NewReader("hello")}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			s := newDirectServer(t)
			s.failCommits = 2
			a, err := s.upload(tc.body, tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			if a.ID != "att_1" || a.URL != s.api.URL+"/media/att_1" {
				t.Errorf("attachment = %+v", a)
			}
			if string(s.stored) != "hello" || s.streamed != nil || s.commits != 3 {
				t.Errorf("stored %q, streamed %q, %d commits", s.stored, s.streamed, s.commits)
			}
			if s.init["size_bytes"] != 5.0 || s.init["filename"] != "a.bin" {
				t.Errorf("init = %v", s.init)
			}
			if tc.opts != nil && (s.init["width"] != 7.0 || s.init["declared_content_type"] != "image/png") {
				t.Errorf("init = %v", s.init)
			}
		})
	}
}

func TestUploadAttachmentDirectFailures(t *testing.T) {
	t.Run("storage refuses", func(t *testing.T) {
		s := newDirectServer(t)
		s.putStatus = http.StatusForbidden
		_, err := s.upload(strings.NewReader("hello"), nil)
		var serr *ServerError
		if !errors.As(err, &serr) || serr.Status != http.StatusForbidden || s.commits != 0 || s.streamed != nil {
			t.Fatalf("err = %v, %d commits, streamed %q", err, s.commits, s.streamed)
		}
	})
	t.Run("already stored", func(t *testing.T) {
		s := newDirectServer(t)
		s.putStatus = http.StatusPreconditionFailed
		if _, err := s.upload(strings.NewReader("hello"), nil); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("storage unreachable: the address stays secret", func(t *testing.T) {
		s := newDirectServer(t)
		s.storage.Close()
		_, err := s.upload(strings.NewReader("hello"), nil)
		if err == nil || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "pending") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("commits give up", func(t *testing.T) {
		s := newDirectServer(t)
		s.failCommits = 99
		if _, err := s.upload(strings.NewReader("hello"), nil); err == nil || s.commits != commitAttempts {
			t.Fatalf("err = %v after %d commits", err, s.commits)
		}
	})
	t.Run("over quota", func(t *testing.T) {
		s := newDirectServer(t)
		s.initStatus = http.StatusInsufficientStorage
		if _, err := s.upload(strings.NewReader("hello"), nil); err == nil || s.stored != nil || s.streamed != nil {
			t.Fatalf("err = %v, stored %q, streamed %q", err, s.stored, s.streamed)
		}
	})
	t.Run("no longer offered", func(t *testing.T) {
		s := newDirectServer(t)
		s.initStatus = http.StatusNotImplemented
		a, err := s.upload(nonSeeker{strings.NewReader("hello")}, nil)
		if err != nil || a.ID != "att_streamed" || string(s.streamed) != "hello" {
			t.Fatalf("%v, %v, streamed %q", a, err, s.streamed)
		}
	})
}
