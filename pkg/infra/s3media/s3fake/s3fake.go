// SPDX-License-Identifier: Apache-2.0

// Package s3fake is an S3 server in memory for tests of direct uploads. It is as
// strict as R2 and S3 where those tests need it: it checks the signature and
// expiry of presigned URLs, and the conditions of writes, reads and copies.
package s3fake

import (
	"bytes"
	"context"
	"crypto/md5" //nolint:gosec // what S3 uses for ETags
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"

	"github.com/Work-Fort/sharkfin/pkg/infra/s3media"
	"github.com/Work-Fort/sharkfin/pkg/infra/s3util"
)

const (
	bucket    = "media-test"
	region    = "auto"
	accessKey = "AKIATEST"
	secretKey = "secret"
	prefix    = "fort-a"
)

// Call is one request the server got.
type Call struct {
	Method string // "COPY" for a copy
	Key    string // without the prefix of the store
	// Presigned requests come from clients, the others from Sharkfin.
	Presigned bool
	Header    http.Header
	In, Out   int64 // bytes of the body and of the answer
}

type object struct {
	data []byte
	etag string
	hdr  http.Header
}

// Server is the fake. Its methods may be called from several goroutines.
type Server struct {
	URL   string
	Store *s3media.S3Store

	mu      sync.Mutex
	objects map[string]object
	calls   []Call
	before  func(Call) int
	now     func() time.Time
}

// New starts a server, and a store that uses it.
func New(t testing.TB) *Server {
	t.Helper()
	s := &Server{objects: map[string]object{}, now: time.Now}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	store, err := s3media.NewS3Store(s3media.S3Config{
		Config: s3util.Config{Bucket: bucket, Region: region, Endpoint: srv.URL, AccessKey: accessKey, SecretKey: secretKey},
		Prefix: prefix,
	})
	if err != nil {
		t.Fatal(err)
	}
	s.Store = store
	return s
}

// Before has f see each request before it is handled. A status other than 0 is
// the answer. f may call the other methods.
func (s *Server) Before(f func(Call) int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.before = f
}

// SetNow changes the clock that URLs expire by.
func (s *Server) SetNow(f func() time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = f
}

// Object returns the content of key.
func (s *Server) Object(key string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.objects[key]
	return o.data, ok
}

// SetObject writes key without any condition, as nobody can through the API.
func (s *Server) SetObject(key string, data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[key] = newObject(data, http.Header{})
}

// Keys returns the keys of all objects, sorted.
func (s *Server) Keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []string{}
	for k := range s.objects {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// Calls returns the requests since the last call, and forgets them.
func (s *Server) Calls() []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.calls
	s.calls = nil
	return out
}

func newObject(data []byte, hdr http.Header) object {
	sum := md5.Sum(data) //nolint:gosec // see the import
	return object{data: data, etag: `"` + hex.EncodeToString(sum[:]) + `"`, hdr: hdr}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	full, ok := strings.CutPrefix(r.URL.Path, "/"+bucket+"/")
	key, inPrefix := strings.CutPrefix(full, prefix+"/")
	if !ok || !inPrefix {
		refuse(w, http.StatusForbidden, "AccessDenied")
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return
	}
	call := Call{Method: r.Method, Key: key, Presigned: r.URL.Query().Has("X-Amz-Signature"), Header: r.Header.Clone(), In: int64(len(body))}
	if r.Header.Get("X-Amz-Copy-Source") != "" {
		call.Method = "COPY"
	}
	s.mu.Lock()
	before, now := s.before, s.now
	s.mu.Unlock()
	status := 0
	if before != nil {
		status = before(call)
	}
	counted := &counter{ResponseWriter: w}
	switch {
	case status != 0:
		refuse(counted, status, "Injected")
	case call.Presigned && !signed(r, now()):
		refuse(counted, http.StatusForbidden, "SignatureDoesNotMatch")
	case !call.Presigned && !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 "):
		refuse(counted, http.StatusForbidden, "AccessDenied")
	default:
		s.handle(counted, r, call, body)
	}
	call.Out = counted.n
	s.mu.Lock()
	s.calls = append(s.calls, call)
	s.mu.Unlock()
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request, call Call, body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, exists := s.objects[call.Key]
	switch call.Method {
	case http.MethodPut:
		if r.Header.Get("If-None-Match") == "*" && exists {
			refuse(w, http.StatusPreconditionFailed, "PreconditionFailed")
			return
		}
		o = newObject(body, http.Header{"Content-Type": r.Header["Content-Type"], "Content-Encoding": r.Header["Content-Encoding"]})
		s.objects[call.Key] = o
		w.Header().Set("ETag", o.etag)
	case "COPY":
		source, _ := url.PathUnescape(strings.TrimPrefix(r.Header.Get("X-Amz-Copy-Source"), "/"))
		src, ok := s.objects[strings.TrimPrefix(source, bucket+"/"+prefix+"/")]
		switch {
		case !ok:
			refuse(w, http.StatusNotFound, "NoSuchKey")
		case r.Header.Get("X-Amz-Copy-Source-If-Match") != "" && r.Header.Get("X-Amz-Copy-Source-If-Match") != src.etag,
			exists && (r.Header.Get("If-None-Match") == "*" || r.Header.Get("Cf-Copy-Destination-If-None-Match") == "*"):
			refuse(w, http.StatusPreconditionFailed, "PreconditionFailed")
		default:
			hdr := src.hdr
			if r.Header.Get("X-Amz-Metadata-Directive") == "REPLACE" {
				hdr = http.Header{"Content-Type": r.Header["Content-Type"]}
			}
			s.objects[call.Key] = object{data: src.data, etag: src.etag, hdr: hdr}
			fmt.Fprintf(w, "<CopyObjectResult><ETag>%s</ETag></CopyObjectResult>", src.etag)
		}
	case http.MethodGet, http.MethodHead:
		if !exists {
			refuse(w, http.StatusNotFound, "NoSuchKey")
			return
		}
		for name, values := range o.hdr {
			if len(values) > 0 {
				w.Header()[name] = values
			}
		}
		w.Header().Set("ETag", o.etag)
		for param, name := range map[string]string{"response-content-type": "Content-Type", "response-content-disposition": "Content-Disposition"} {
			if v := r.URL.Query().Get(param); v != "" {
				w.Header().Set(name, v)
			}
		}
		if call.Method == http.MethodHead { // ServeContent leaves the length out with a Content-Encoding
			w.Header().Set("Content-Length", strconv.Itoa(len(o.data)))
			return
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(o.data)) // Range and If-Match
	case http.MethodDelete:
		delete(s.objects, call.Key)
		w.WriteHeader(http.StatusNoContent)
	default:
		refuse(w, http.StatusMethodNotAllowed, "MethodNotAllowed")
	}
}

// signed reports whether a presigned request is the one that was signed, in time.
func signed(r *http.Request, now time.Time) bool {
	q := r.URL.Query()
	at, err := time.Parse("20060102T150405Z", q.Get("X-Amz-Date"))
	seconds, serr := strconv.Atoi(q.Get("X-Amz-Expires"))
	if err != nil || serr != nil || now.After(at.Add(time.Duration(seconds)*time.Second)) {
		return false
	}
	names := strings.Split(q.Get("X-Amz-SignedHeaders"), ";")
	again := &http.Request{Method: r.Method, Host: r.Host, Header: http.Header{}}
	for name, values := range r.Header {
		if slices.Contains(names, strings.ToLower(name)) {
			again.Header[name] = values
		} else if strings.HasPrefix(name, "X-Amz-") {
			return false // S3 refuses these unless they are signed
		}
	}
	if slices.Contains(names, "content-length") {
		again.ContentLength = r.ContentLength
		again.Header.Del("Content-Length")
	}
	want := q.Get("X-Amz-Signature")
	for _, name := range []string{"X-Amz-Signature", "X-Amz-Date", "X-Amz-Credential", "X-Amz-SignedHeaders", "X-Amz-Algorithm"} {
		q.Del(name)
	}
	again.URL = &url.URL{Scheme: "http", Host: r.Host, Path: r.URL.Path, RawPath: r.URL.RawPath, RawQuery: q.Encode()}
	uri, _, err := v4.NewSigner(func(o *v4.SignerOptions) { o.DisableURIPathEscaping = true }).PresignHTTP(context.Background(),
		aws.Credentials{AccessKeyID: accessKey, SecretAccessKey: secretKey}, again, "UNSIGNED-PAYLOAD", "s3", region, at)
	if err != nil {
		return false
	}
	got, err := url.Parse(uri)
	return err == nil && got.Query().Get("X-Amz-Signature") == want && got.Query().Get("X-Amz-SignedHeaders") == r.URL.Query().Get("X-Amz-SignedHeaders")
}

func refuse(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, "<Error><Code>%s</Code></Error>", code)
}

type counter struct {
	http.ResponseWriter
	n int64
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.ResponseWriter.Write(p)
	c.n += int64(n)
	return n, err
}
