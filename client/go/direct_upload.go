// SPDX-License-Identifier: Apache-2.0
package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// errNoDirectUpload means that the server takes uploads only itself.
var errNoDirectUpload = errors.New("client: no direct upload")

const commitAttempts = 4

// commitRetryDelay is the wait before the second try of a commit; it doubles
// for each one after that. A variable for tests.
var commitRetryDelay = time.Second

type directUpload struct {
	UploadID  string            `json:"upload_id"`
	UploadURL string            `json:"upload_url"`
	Method    string            `json:"method"`
	Headers   map[string]string `json:"headers"`
}

// uploadDirect sends the file straight to the object store of the server, with
// the signed request that the server makes for it. It returns errNoDirectUpload
// when it has read nothing of body and the file must go through the server.
func uploadDirect(ctx context.Context, t *restTransport, channel, filename string, body io.Reader, size int64, opts UploadOpts) (*Attachment, error) {
	path := "/api/v1/channels/" + url.PathEscape(channel) + "/attachments/direct-uploads"
	hints := map[string]any{}
	if opts.Width != nil {
		hints["width"] = *opts.Width
	}
	if opts.Height != nil {
		hints["height"] = *opts.Height
	}
	if opts.DurationMS != nil {
		hints["duration_ms"] = *opts.DurationMS
	}
	start := map[string]any{"filename": filename, "declared_content_type": opts.ContentType, "size_bytes": size}
	for name, v := range hints {
		start[name] = v
	}
	var up directUpload
	if status, err := t.do(ctx, http.MethodPost, path, start, &up); err != nil {
		if status == http.StatusNotImplemented {
			return nil, errNoDirectUpload
		}
		return nil, err
	}
	if err := putSigned(ctx, t.httpClient, &up, body, size); err != nil {
		return nil, err
	}

	// A commit can be repeated: the server answers with the same attachment.
	var out struct {
		Attachment Attachment `json:"attachment"`
	}
	for attempt, delay := 1, commitRetryDelay; ; attempt, delay = attempt+1, delay*2 {
		status, err := t.do(ctx, http.MethodPost, path+"/"+url.PathEscape(up.UploadID)+"/commit", hints, &out)
		if err == nil {
			out.Attachment.URL = resolveURL(t.baseURL, out.Attachment.URL)
			return &out.Attachment, nil
		}
		if attempt == commitAttempts || ctx.Err() != nil || (status != 0 && status < 500) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}
}

// putSigned sends the file with exactly the signed headers and no credentials of
// this client. Its errors never contain the URL, which anyone could upload with.
func putSigned(ctx context.Context, base *http.Client, up *directUpload, body io.Reader, size int64) error {
	req, err := http.NewRequestWithContext(ctx, up.Method, up.UploadURL, io.NopCloser(body))
	if err != nil {
		return errors.New("client: the server sent an unusable upload address")
	}
	for name, v := range up.Headers {
		if !strings.EqualFold(name, "Content-Length") && !strings.EqualFold(name, "Host") {
			req.Header.Set(name, v)
		}
	}
	req.ContentLength = size
	hc := http.Client{
		Transport:     base.Transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := hc.Do(req)
	if err != nil {
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		return fmt.Errorf("client: upload to storage: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	// 412: a repeat of this request already stored the file. The commit checks it.
	if resp.StatusCode/100 != 2 && resp.StatusCode != http.StatusPreconditionFailed {
		return &ServerError{Message: fmt.Sprintf("HTTP %d: the storage refused the upload", resp.StatusCode), Status: resp.StatusCode}
	}
	return nil
}

// knownSize returns the size of what is left in r. It reads r into memory, up to
// limit bytes, when nothing tells the size.
func knownSize(r io.Reader, size, limit int64) (io.Reader, int64, error) {
	if size > 0 {
		return r, size, nil
	}
	if l, ok := r.(interface{ Len() int }); ok {
		return r, int64(l.Len()), nil
	}
	if s, ok := r.(io.Seeker); ok {
		if at, err := s.Seek(0, io.SeekCurrent); err == nil {
			end, err := s.Seek(0, io.SeekEnd)
			if _, berr := s.Seek(at, io.SeekStart); berr != nil {
				return nil, 0, fmt.Errorf("client: read file: %w", berr)
			}
			if err == nil && end > at {
				return r, end - at, nil
			}
		}
	}
	// One byte more than allowed, so that the server refuses it as too large.
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, 0, fmt.Errorf("client: read file: %w", err)
	}
	return bytes.NewReader(b), int64(len(b)), nil
}
