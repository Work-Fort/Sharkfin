// SPDX-License-Identifier: Apache-2.0

package s3media

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"

	"github.com/Work-Fort/sharkfin/pkg/infra/s3util"
	"github.com/Work-Fort/sharkfin/pkg/media"
)

const testBucket = "media-test"

func newFakeS3(t *testing.T) (*S3Store, *httptest.Server) {
	t.Helper()
	backend := s3mem.New()
	if err := backend.CreateBucket(testBucket); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(gofakes3.New(backend).Server())
	t.Cleanup(srv.Close)
	st, err := NewS3Store(S3Config{
		Config: s3util.Config{
			Bucket:    testBucket,
			Region:    "us-east-1",
			Endpoint:  srv.URL,
			AccessKey: "AKIATEST",
			SecretKey: "secret",
		},
		Prefix: "/sharkfin/",
	})
	if err != nil {
		t.Fatal(err)
	}
	return st, srv
}

func readAll(t *testing.T, rc io.ReadCloser) []byte {
	t.Helper()
	defer func() { _ = rc.Close() }()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestS3StoreGofakes3(t *testing.T) {
	ctx := context.Background()
	st, srv := newFakeS3(t)
	if st.Backend() != "s3" {
		t.Fatalf("Backend() = %q", st.Backend())
	}
	key := "media/2026/12/" + media.NewAttachmentID()
	data := []byte("0123456789abcdefghij")
	if err := st.Put(ctx, key, bytes.NewReader(data), int64(len(data)), "image/png"); err != nil {
		t.Fatal(err)
	}

	// Prefix is applied: the raw client sees the object under sharkfin/.
	head, err := st.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(testBucket), Key: aws.String("sharkfin/" + key)})
	if err != nil {
		t.Fatalf("object not stored under prefix: %v", err)
	}
	if aws.ToString(head.ContentType) != "image/png" {
		t.Fatalf("stored content type %q", aws.ToString(head.ContentType))
	}

	t.Run("full", func(t *testing.T) {
		obj, err := st.Get(ctx, key, "", "")
		if err != nil {
			t.Fatal(err)
		}
		if obj.Status != http.StatusOK || obj.ContentLength != int64(len(data)) || obj.ETag == "" {
			t.Fatalf("obj = %+v", obj)
		}
		if got := readAll(t, obj.Body); !bytes.Equal(got, data) {
			t.Fatalf("body = %q", got)
		}
	})

	t.Run("range", func(t *testing.T) {
		obj, err := st.Get(ctx, key, "bytes=2-5", "")
		if err != nil {
			t.Fatal(err)
		}
		if obj.Status != http.StatusPartialContent || obj.ContentLength != 4 || obj.ContentRange != "bytes 2-5/20" {
			t.Fatalf("obj = %+v", obj)
		}
		if got := readAll(t, obj.Body); string(got) != "2345" {
			t.Fatalf("body = %q", got)
		}
	})

	t.Run("not found", func(t *testing.T) {
		if _, err := st.Get(ctx, "media/missing", "", ""); !errors.Is(err, media.ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})

	t.Run("presign", func(t *testing.T) {
		cd := media.ContentDisposition("attachment", "résumé.png")
		u, err := st.Presign(ctx, key, 5*time.Minute, "image/png", cd)
		if err != nil {
			t.Fatal(err)
		}
		pu, err := url.Parse(u)
		if err != nil {
			t.Fatal(err)
		}
		if !pu.IsAbs() || !strings.HasPrefix(u, srv.URL) {
			t.Fatalf("not absolute / wrong host: %q", u)
		}
		q := pu.Query()
		if q.Get("X-Amz-Expires") != "300" {
			t.Fatalf("X-Amz-Expires = %q", q.Get("X-Amz-Expires"))
		}
		if q.Get("response-content-type") != "image/png" || q.Get("response-content-disposition") != cd {
			t.Fatalf("response overrides missing: %v", q)
		}
		if q.Get("X-Amz-Signature") == "" {
			t.Fatal("no signature")
		}
		resp, err := http.Get(u) //nolint:gosec,noctx // test URL
		if err != nil {
			t.Fatal(err)
		}
		body := readAll(t, resp.Body)
		if resp.StatusCode != http.StatusOK || !bytes.Equal(body, data) {
			t.Fatalf("presigned GET = %d %q", resp.StatusCode, body)
		}
	})

	t.Run("delete", func(t *testing.T) {
		if err := st.Delete(ctx, key); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Get(ctx, key, "", ""); !errors.Is(err, media.ErrNotFound) {
			t.Fatalf("after delete err = %v", err)
		}
		if err := st.Delete(ctx, key); err != nil {
			t.Fatalf("delete missing = %v", err)
		}
	})
}

// TestS3StoreConditionalStatus checks the 304/416 error->Object mapping
// against a minimal handler that answers like real S3, independent of the
// fake's conditional-request support.
func TestS3StoreConditionalStatus(t *testing.T) {
	const etag = `"abc123"`
	const body = "0123456789"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/missing"):
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>NoSuchKey</Code><Message>nope</Message></Error>`)
		case r.Header.Get("If-None-Match") == etag:
			w.Header().Set("ETag", etag)
			w.WriteHeader(http.StatusNotModified)
		case r.Header.Get("Range") == "bytes=100-":
			w.Header().Set("Content-Range", "bytes */10")
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>InvalidRange</Code><Message>bad</Message></Error>`)
		default:
			w.Header().Set("ETag", etag)
			w.Header().Set("Content-Length", "10")
			_, _ = io.WriteString(w, body)
		}
	}))
	defer srv.Close()

	client := s3util.NewClient(s3util.Config{Bucket: "b", Region: "us-east-1", Endpoint: srv.URL, AccessKey: "a", SecretKey: "s"})
	st, err := NewS3StoreWithClient(client, "b", "")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	tests := []struct {
		name, key, rng, inm string
		wantStatus          int
		wantRange, wantETag string
		wantBody            bool
		wantErr             error
	}{
		{name: "200", key: "k", wantStatus: 200, wantETag: etag, wantBody: true},
		{name: "304", key: "k", inm: etag, wantStatus: 304, wantETag: etag},
		{name: "304 stale etag gives 200", key: "k", inm: `"other"`, wantStatus: 200, wantETag: etag, wantBody: true},
		{name: "416", key: "k", rng: "bytes=100-", wantStatus: 416, wantRange: "bytes */10"},
		{name: "404", key: "missing", wantErr: media.ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			obj, err := st.Get(ctx, tt.key, tt.rng, tt.inm)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if obj.Status != tt.wantStatus || obj.ContentRange != tt.wantRange || obj.ETag != tt.wantETag {
				t.Fatalf("obj = %+v", obj)
			}
			if (obj.Body != nil) != tt.wantBody {
				t.Fatalf("body presence = %v, want %v", obj.Body != nil, tt.wantBody)
			}
			if obj.Body != nil {
				if got := readAll(t, obj.Body); string(got) != body {
					t.Fatalf("body = %q", got)
				}
			}
		})
	}
}

func TestS3StoreGofakes3Conditional(t *testing.T) {
	ctx := context.Background()
	st, _ := newFakeS3(t)
	key := "media/cond"
	data := []byte("conditional-data")
	if err := st.Put(ctx, key, bytes.NewReader(data), int64(len(data)), "audio/ogg"); err != nil {
		t.Fatal(err)
	}
	full, err := st.Get(ctx, key, "", "")
	if err != nil {
		t.Fatal(err)
	}
	_ = readAll(t, full.Body)

	obj, err := st.Get(ctx, key, "", full.ETag)
	if err != nil {
		t.Fatal(err)
	}
	if obj.Status != http.StatusNotModified || obj.Body != nil {
		t.Fatalf("If-None-Match: obj = %+v, want 304 without body", obj)
	}

	obj, err = st.Get(ctx, key, "bytes=1000-", "")
	if err != nil {
		t.Fatal(err)
	}
	if obj.Status != http.StatusRequestedRangeNotSatisfiable || obj.Body != nil {
		t.Fatalf("unsatisfiable range: obj = %+v, want 416 without body", obj)
	}
}

func TestS3StoreConfigValidation(t *testing.T) {
	if _, err := NewS3Store(S3Config{}); err == nil {
		t.Fatal("expected validation error")
	}
	if _, err := NewS3StoreWithClient(nil, "b", ""); err == nil {
		t.Fatal("expected nil client error")
	}
}
