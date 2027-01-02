// SPDX-License-Identifier: Apache-2.0
package s3fake

import (
	"bytes"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/media"
)

// The store's direct uploads against the strict server.
func TestDirectUploader(t *testing.T) {
	s := New(t)
	ctx := t.Context()
	data := bytes.Repeat([]byte("x"), 9000)
	put := func(req *media.UploadRequest, body []byte, change func(http.Header)) int {
		r, err := http.NewRequestWithContext(ctx, req.Method, req.URL, bytes.NewReader(body))
		require.NoError(t, err)
		for k, v := range req.Headers {
			if k != "Content-Length" {
				r.Header.Set(k, v)
			}
		}
		if change != nil {
			change(r.Header)
		}
		res, err := http.DefaultClient.Do(r)
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())
		return res.StatusCode
	}
	req, err := s.Store.PresignUpload(ctx, "pending/a", int64(len(data)), time.Minute)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"Content-Length": "9000", "Content-Type": "application/octet-stream", "If-None-Match": "*"}, req.Headers)

	require.Equal(t, 403, put(req, data[1:], nil), "shorter")
	require.Equal(t, 403, put(req, append(data, 'x'), nil), "longer")
	require.Equal(t, 403, put(req, data, func(h http.Header) { h.Set("Content-Type", "text/html") }))
	require.Equal(t, 403, put(req, data, func(h http.Header) { h.Del("If-None-Match") }), "without the condition")
	require.Equal(t, 403, put(req, data, func(h http.Header) { h.Set("X-Amz-Meta-A", "b") }))
	require.Empty(t, s.Keys())
	require.Equal(t, 200, put(req, data, func(h http.Header) { h.Set("Content-Encoding", "br") }))
	require.Equal(t, 412, put(req, data, nil), "only once")
	s.SetNow(func() time.Time { return time.Now().Add(2 * time.Minute) })
	require.Equal(t, 403, put(req, data, nil), "expired")
	s.SetNow(time.Now)

	info, err := s.Store.Head(ctx, "pending/a")
	require.NoError(t, err)
	require.EqualValues(t, 9000, info.Size)
	_, err = s.Store.Head(ctx, "pending/b")
	require.ErrorIs(t, err, media.ErrNotFound)
	s.Before(func(Call) int { return 403 })
	_, err = s.Store.Head(ctx, "pending/a")
	require.Error(t, err)
	require.NotErrorIs(t, err, media.ErrNotFound, "a refusal says nothing about the object")
	s.Before(nil)

	s.Calls()
	head, err := s.Store.ReadStart(ctx, "pending/a", info.ETag, 4096)
	require.NoError(t, err)
	require.Equal(t, data[:4096], head)
	require.EqualValues(t, 4096, s.Calls()[0].Out)
	_, err = s.Store.ReadStart(ctx, "pending/a", `"other"`, 4096)
	require.ErrorIs(t, err, media.ErrPrecondition)

	require.ErrorIs(t, s.Store.Promote(ctx, "pending/a", "blobs/a", `"other"`), media.ErrPrecondition)
	require.ErrorIs(t, s.Store.Promote(ctx, "pending/b", "blobs/a", info.ETag), media.ErrNotFound)
	require.NoError(t, s.Store.Promote(ctx, "pending/a", "blobs/a", info.ETag))
	require.ErrorIs(t, s.Store.Promote(ctx, "pending/a", "blobs/a", info.ETag), media.ErrPrecondition, "never over another object")

	link, err := s.Store.Presign(ctx, "blobs/a", time.Minute, "text/plain", "attachment")
	require.NoError(t, err)
	res, err := http.Get(link)
	require.NoError(t, err)
	require.NoError(t, res.Body.Close())
	require.Equal(t, 200, res.StatusCode)
	require.Empty(t, res.Header.Get("Content-Encoding"), "the uploader's unsigned header is gone")
	require.Equal(t, "attachment", res.Header.Get("Content-Disposition"))
}
