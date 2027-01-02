// SPDX-License-Identifier: Apache-2.0
package send

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Work-Fort/sharkfin/cmd/internal/restcall"
	"github.com/Work-Fort/sharkfin/pkg/media"
)

const maxAttachments = 10

// attachUploadTimeout is the time allowed to upload a file of the given size.
// It is longer than the server's own limit, so the server gives up first and
// its answer still arrives.
func attachUploadTimeout(size int64) time.Duration {
	return media.TransferTimeout(size) + 2*media.ResponseGrace
}

// uploadAttachments uploads each --attach file as a pending attachment and
// returns their ids in order.
func uploadAttachments(ctx context.Context, opts *sendOptions, useTLS bool, token, channel string) ([]string, error) {
	if len(opts.attach) > maxAttachments {
		return nil, fmt.Errorf("too many --attach files (max %d)", maxAttachments)
	}
	client, _, err := buildHTTPClient(opts)
	if err != nil {
		return nil, err
	}
	client.Timeout = 0 // uploadOne sets a limit per file

	ids := make([]string, 0, len(opts.attach))
	for _, path := range opts.attach {
		id, err := uploadOne(ctx, client, opts, useTLS, token, channel, path)
		if err != nil {
			return nil, fmt.Errorf("attach %s: %w", path, err)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func uploadOne(ctx context.Context, client *http.Client, opts *sendOptions, useTLS bool, token, channel, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", fmt.Errorf("not a regular file")
	}
	if st.Size() == 0 {
		return "", fmt.Errorf("file is empty")
	}

	ctx, cancel := context.WithTimeout(ctx, attachUploadTimeout(st.Size()))
	defer cancel()
	// The server sniffs the real type; the declared type only disambiguates
	// sibling containers (e.g. audio vs video WebM).
	ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
	if ct == "" {
		ct = "application/octet-stream"
	}
	daemon := restcall.Daemon{Client: client, Token: token, URL: func(p string) (string, error) { return buildAPIURL(opts.addr, useTLS, p) }}
	body, err := restcall.UploadDirect(ctx, daemon, channel, restcall.File{Name: filepath.Base(path), ContentType: ct, Size: st.Size(), Body: f})
	if err != nil {
		return "", err
	}
	if body == nil {
		if body, err = uploadThroughDaemon(ctx, client, opts, useTLS, token, channel, path, ct, f, st.Size()); err != nil {
			return "", err
		}
	}
	var parsed struct {
		Attachment struct {
			ID string `json:"id"`
		} `json:"attachment"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || parsed.Attachment.ID == "" {
		return "", fmt.Errorf("unexpected upload response: %s", strings.TrimSpace(string(body)))
	}
	return parsed.Attachment.ID, nil
}

// uploadThroughDaemon sends the file to the daemon, which stores it.
func uploadThroughDaemon(ctx context.Context, client *http.Client, opts *sendOptions, useTLS bool, token, channel, path, contentType string, f io.Reader, size int64) ([]byte, error) {
	endpoint, err := buildAPIURL(opts.addr, useTLS, "/api/v1/channels/"+url.PathEscape(channel)+"/attachments")
	if err != nil {
		return nil, err
	}
	endpoint += "?filename=" + url.QueryEscape(filepath.Base(path))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, f)
	if err != nil {
		return nil, err
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", contentType)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusCreated {
		return nil, fmt.Errorf("upload failed (%s): %s", resp.Status, strings.TrimSpace(string(body)))
	}
	return body, nil
}
