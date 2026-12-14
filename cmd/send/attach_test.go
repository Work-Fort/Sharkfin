// SPDX-License-Identifier: Apache-2.0
package send

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func TestSendWithAttachments(t *testing.T) {
	var mu sync.Mutex
	var uploads []string
	var sent map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		require.Equal(t, "Bearer sf_sess_attach", r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/api/v1/channels/general/attachments":
			data, _ := io.ReadAll(r.Body)
			uploads = append(uploads, fmt.Sprintf("%s|%s|%s", r.URL.Query().Get("filename"), r.Header.Get("Content-Type"), data))
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprintf(w, `{"attachment":{"id":"att_%032d"}}`, len(uploads))
		case "/api/v1/channels/general/messages":
			require.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":9}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("SHARKFIN_TOKEN", "sf_sess_attach")
	t.Setenv("SHARKFIN_CREDENTIALS_FILE", "")
	t.Setenv("SHARKFIN_TOKEN_FILE", "")
	t.Setenv("XDG_CONFIG_HOME", dir)
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", "") })

	png := filepath.Join(dir, "shot.png")
	logf := filepath.Join(dir, "blob.sfunknownext")
	require.NoError(t, os.WriteFile(png, []byte("pngdata"), 0o600))
	require.NoError(t, os.WriteFile(logf, []byte("logdata"), 0o600))

	// Attachment-only: no caption and stdin is never read.
	cmd := NewSendCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetIn(errReader{})
	cmd.SetArgs([]string{"general", "--attach", png, "--attach", logf})
	require.NoError(t, cmd.Execute())
	require.Equal(t, []string{"shot.png|image/png|pngdata", "blob.sfunknownext|application/octet-stream|logdata"}, uploads)
	require.Equal(t, "", sent["body"])
	require.Equal(t, []any{fmt.Sprintf("att_%032d", 1), fmt.Sprintf("att_%032d", 2)}, sent["attachment_ids"])
	require.Equal(t, "sent id=9 channel=general\n", out.String())

	// Missing files fail before the message is sent.
	sent = nil
	cmd = NewSendCmd()
	cmd.SetOut(io.Discard)
	cmd.SetArgs([]string{"general", "caption", "--attach", filepath.Join(dir, "nope.png")})
	require.Error(t, cmd.Execute())
	require.Nil(t, sent)
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, fmt.Errorf("stdin must not be read") }
