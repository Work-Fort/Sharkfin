// SPDX-License-Identifier: Apache-2.0
package restcall

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"google.golang.org/protobuf/proto"
)

const commitAttempts = 4

// commitRetryDelay is the wait before the second try of a commit; it doubles for
// each one after that. A variable for tests.
var commitRetryDelay = time.Second

// Daemon is how to reach the daemon, signed in.
type Daemon struct {
	Client *http.Client
	// URL is the address of an API path.
	URL   func(apiPath string) (string, error)
	Token string
}

// File is a file to upload.
type File struct {
	Name, ContentType string
	Size              int64
	Body              io.Reader
}

// UploadDirect sends a file straight to the daemon's object store and returns the
// daemon's UploadAttachmentResponse. It returns nil, with nothing read from the
// file, when the daemon takes uploads only itself.
func UploadDirect(ctx context.Context, d Daemon, channel string, f File) ([]byte, error) {
	var cfg struct {
		DirectUpload bool `json:"direct_upload"`
	}
	asking, cancel := context.WithTimeout(ctx, requestTimeout)
	raw, err := d.call(asking, http.MethodGet, "/api/v1/media/config", nil)
	cancel()
	// Without an answer, the upload itself reports what is wrong.
	if err != nil || json.Unmarshal(raw, &cfg) != nil || !cfg.DirectUpload {
		return nil, ctx.Err()
	}

	path := "/api/v1/channels/" + url.PathEscape(channel) + "/attachments/direct-uploads"
	raw, err = d.call(ctx, http.MethodPost, path, &sharkfinv1.InitDirectUploadRequest{
		Filename: f.Name, DeclaredContentType: f.ContentType, SizeBytes: f.Size,
	})
	var status *StatusError
	if errors.As(err, &status) && status.Code == http.StatusNotImplemented {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var up sharkfinv1.InitDirectUploadResponse
	if err := wire.Unmarshal(raw, &up); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	if err := putSigned(ctx, d.Client, &up, f); err != nil {
		return nil, err
	}

	// A commit can be repeated: the daemon answers with the same attachment.
	for attempt, delay := 1, commitRetryDelay; ; attempt, delay = attempt+1, delay*2 {
		raw, err = d.call(ctx, http.MethodPost, path+"/"+url.PathEscape(up.GetUploadId())+"/commit", &sharkfinv1.CommitDirectUploadRequest{})
		if err == nil || attempt == commitAttempts || ctx.Err() != nil || (errors.As(err, &status) && status.Code < 500) {
			return raw, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}
}

func (d Daemon) call(ctx context.Context, method, apiPath string, msg proto.Message) ([]byte, error) {
	endpoint, err := d.URL(apiPath)
	if err != nil {
		return nil, err
	}
	var body []byte
	if msg != nil {
		if body, err = wire.Marshal(msg); err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if msg != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if d.Token != "" {
		req.Header.Set("Authorization", "Bearer "+d.Token)
	}
	resp, err := d.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request: %w", err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &StatusError{Code: resp.StatusCode, Body: strings.TrimSpace(string(out))}
	}
	return out, nil
}

// putSigned sends the file with exactly the signed headers and no credentials of
// the daemon. Its errors never contain the URL, which anyone could upload with.
func putSigned(ctx context.Context, base *http.Client, up *sharkfinv1.InitDirectUploadResponse, f File) error {
	req, err := http.NewRequestWithContext(ctx, up.GetMethod(), up.GetUploadUrl(), io.NopCloser(f.Body))
	if err != nil {
		return errors.New("the daemon sent an unusable upload address")
	}
	for name, v := range up.GetHeaders() {
		if !strings.EqualFold(name, "Content-Length") && !strings.EqualFold(name, "Host") {
			req.Header.Set(name, v)
		}
	}
	req.ContentLength = f.Size
	client := http.Client{
		Transport:     base.Transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		return fmt.Errorf("upload to storage: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	// 412: a repeat of this request already stored the file. The commit checks it.
	if resp.StatusCode/100 != 2 && resp.StatusCode != http.StatusPreconditionFailed {
		return fmt.Errorf("the storage refused the upload (%s)", resp.Status)
	}
	return nil
}

// UploadAttachment uploads a file to a channel, straight to the object store when
// the daemon offers that, and returns the daemon's UploadAttachmentResponse.
func UploadAttachment(ctx context.Context, o *Options, channel, filename, contentType string, data []byte) ([]byte, error) {
	token, err := resolveToken(o)
	if err != nil {
		return nil, err
	}
	httpClient, useTLS, err := buildHTTPClient(o)
	if err != nil {
		return nil, err
	}
	limited, cancel := context.WithTimeout(ctx, uploadTimeout)
	defer cancel()
	d := Daemon{Client: httpClient, Token: token, URL: func(p string) (string, error) { return buildURL(o.Addr, useTLS, p) }}
	raw, err := UploadDirect(limited, d, channel, File{Name: filename, ContentType: contentType, Size: int64(len(data)), Body: bytes.NewReader(data)})
	if raw != nil || err != nil {
		return raw, err
	}
	path := "/api/v1/channels/" + url.PathEscape(channel) + "/attachments?" + url.Values{"filename": {filename}}.Encode()
	return Upload(ctx, o, http.MethodPost, path, contentType, data)
}
