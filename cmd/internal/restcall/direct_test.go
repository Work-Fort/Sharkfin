// SPDX-License-Identifier: Apache-2.0
package restcall

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestUploadAttachment(t *testing.T) {
	old := commitRetryDelay
	commitRetryDelay = time.Millisecond
	t.Cleanup(func() { commitRetryDelay = old })
	t.Setenv("SHARKFIN_TOKEN", "tok")
	t.Setenv("SHARKFIN_CREDENTIALS_FILE", "")
	t.Setenv("SHARKFIN_TOKEN_FILE", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Chdir(t.TempDir())

	direct, initStatus, putStatus := true, http.StatusCreated, http.StatusOK
	var steps []string
	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		steps = append(steps, fmt.Sprintf("%s %s %q %s %s", r.Method, body, r.Header.Get("Authorization"), r.Header.Get("Content-Type"), r.Header.Get("If-None-Match")))
		w.WriteHeader(putStatus)
	}))
	defer storage.Close()
	commits := 0
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("%s without credentials", r.URL.Path)
		}
		switch r.URL.Path {
		case "/api/v1/media/config":
			_, _ = fmt.Fprintf(w, `{"enabled":true,"direct_upload":%t}`, direct)
		case "/api/v1/channels/general/attachments/direct-uploads":
			steps = append(steps, "init")
			w.WriteHeader(initStatus)
			_, _ = fmt.Fprintf(w, `{"upload_id":"up1","upload_url":"%s/pending/up1?sig=secret","method":"PUT",`+
				`"headers":{"Content-Type":"application/octet-stream","Content-Length":"5","If-None-Match":"*"}}`, storage.URL)
		case "/api/v1/channels/general/attachments/direct-uploads/up1/commit":
			steps = append(steps, "commit")
			if commits++; commits == 1 {
				http.Error(w, "later", http.StatusServiceUnavailable)
				return
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"attachment":{"id":"att_direct"}}`)
		case "/api/v1/channels/general/attachments":
			body, _ := io.ReadAll(r.Body)
			steps = append(steps, "stream "+string(body))
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"attachment":{"id":"att_streamed"}}`)
		}
	}))
	defer daemon.Close()
	upload := func() (string, error) {
		steps = nil
		raw, err := UploadAttachment(t.Context(), &Options{Addr: daemon.URL}, "general", "a.png", "image/png", []byte("hello"))
		return string(raw), err
	}
	put := `PUT hello "" application/octet-stream *`

	raw, err := upload()
	require.NoError(t, err)
	require.Contains(t, raw, "att_direct")
	require.Equal(t, []string{"init", put, "commit", "commit"}, steps)

	putStatus = http.StatusForbidden
	_, err = upload()
	require.ErrorContains(t, err, "the storage refused the upload")
	require.NotContains(t, err.Error(), "secret")
	require.Equal(t, []string{"init", put}, steps)

	initStatus = http.StatusInsufficientStorage
	_, err = upload()
	require.Error(t, err)
	require.Equal(t, []string{"init"}, steps)

	initStatus = http.StatusNotImplemented
	raw, err = upload()
	require.NoError(t, err)
	require.Contains(t, raw, "att_streamed")
	require.Equal(t, []string{"init", "stream hello"}, steps)

	direct = false
	_, err = upload()
	require.NoError(t, err)
	require.Equal(t, []string{"stream hello"}, steps)
}
