// SPDX-License-Identifier: Apache-2.0
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// restTransport is the shared HTTP transport used by both the WS-backed
// *Client and the REST-only *RESTClient. It owns the base URL, HTTP
// client, and auth credentials, and performs authenticated JSON
// request/response round trips.
type restTransport struct {
	baseURL    string
	httpClient *http.Client
	apiKey     string
	initErr    error
}

// do performs an authenticated JSON request. If reqBody is non-nil it
// is marshaled as JSON. If out is non-nil and the response has a body,
// the body is decoded into out. Returns the HTTP status code and any
// error. On 4xx/5xx, returns a *ServerError that wraps a sentinel
// (ErrNotFound, ErrConflict, ErrBadRequest, ErrUnauthorized) when the
// status maps to one.
func (t *restTransport) do(ctx context.Context, method, path string, reqBody, out any) (int, error) {
	if t.initErr != nil {
		return 0, t.initErr
	}
	var bodyReader io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return 0, fmt.Errorf("client: marshal: %w", err)
		}
		bodyReader = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, t.baseURL+path, bodyReader)
	if err != nil {
		return 0, fmt.Errorf("client: new request: %w", err)
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	setAuth(req.Header, t.apiKey)

	return t.send(t.httpClient, req, out)
}

// doStream performs an authenticated request whose body is streamed
// from body without buffering. size > 0 is sent as Content-Length;
// otherwise the length is inferred for in-memory readers and chunked
// transfer encoding is used for the rest. The client's
// default overall timeout is not applied (large uploads can take
// longer); the deadline is governed by ctx.
func (t *restTransport) doStream(ctx context.Context, method, path string, body io.Reader, size int64, contentType string, out any) (int, error) {
	if t.initErr != nil {
		return 0, t.initErr
	}
	req, err := http.NewRequestWithContext(ctx, method, t.baseURL+path, body)
	if err != nil {
		return 0, fmt.Errorf("client: new request: %w", err)
	}
	// NewRequest only infers ContentLength for in-memory readers
	// (bytes/strings); for anything else an explicit size avoids chunking.
	if size > 0 {
		req.ContentLength = size
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	setAuth(req.Header, t.apiKey)
	hc := *t.httpClient
	hc.Timeout = 0
	return t.send(&hc, req, out)
}

// send executes req and decodes the response (see do).
func (t *restTransport) send(hc *http.Client, req *http.Request, out any) (int, error) {
	resp, err := hc.Do(req)
	if err != nil {
		return 0, fmt.Errorf("client: http: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return resp.StatusCode, responseError(resp)
	}

	if out != nil && resp.StatusCode != http.StatusNoContent {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return resp.StatusCode, fmt.Errorf("client: decode response: %w", err)
		}
	}
	return resp.StatusCode, nil
}

// resolveURL makes a server-issued URL absolute. Signed media URLs are
// returned by the server as root-relative paths ("/media/..."); these
// are joined onto baseURL the same way API paths are, so a base URL
// with a path prefix (reverse proxy) is preserved. Absolute URLs (e.g.
// presigned S3 URLs) and empty strings are returned unchanged.
func resolveURL(baseURL, u string) string {
	if strings.HasPrefix(u, "/") && !strings.HasPrefix(u, "//") {
		return strings.TrimSuffix(baseURL, "/") + u
	}
	return u
}

// resolveAttachments resolves URLs in place on a slice of attachments.
func resolveAttachments(baseURL string, atts []Attachment) {
	for i := range atts {
		atts[i].URL = resolveURL(baseURL, atts[i].URL)
	}
}

// resolveMessages resolves attachment URLs in place on messages.
func resolveMessages(baseURL string, msgs []Message) {
	for i := range msgs {
		resolveAttachments(baseURL, msgs[i].Attachments)
	}
}

// deriveBaseURL converts a ws(s):// URL into the corresponding
// http(s):// base, trimming any trailing "/ws". Exported indirectly
// through the constructors.
func deriveBaseURL(wsURL string) string {
	base := strings.TrimSuffix(wsURL, "/ws")
	base = strings.TrimSuffix(base, "/")
	switch {
	case strings.HasPrefix(base, "ws://"):
		return "http://" + base[len("ws://"):]
	case strings.HasPrefix(base, "wss://"):
		return "https://" + base[len("wss://"):]
	}
	return base
}

// responseError builds the *ServerError for a 4xx/5xx response, wrapping the
// matching sentinel error when there is one.
func responseError(resp *http.Response) *ServerError {
	b, _ := io.ReadAll(resp.Body)
	msg := strings.TrimSpace(string(b))
	serr := &ServerError{Message: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, msg), Status: resp.StatusCode}
	switch resp.StatusCode {
	case http.StatusBadRequest:
		serr.wrapped = ErrBadRequest
	case http.StatusUnauthorized:
		serr.wrapped = ErrUnauthorized
	case http.StatusNotFound:
		serr.wrapped = ErrNotFound
	case http.StatusConflict:
		serr.wrapped = ErrConflict
	}
	return serr
}
