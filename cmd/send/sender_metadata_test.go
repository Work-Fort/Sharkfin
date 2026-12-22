// SPDX-License-Identifier: Apache-2.0
package send

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// captureServer records the last JSON payload posted to it.
func captureServer(t *testing.T, resp string) (*httptest.Server, *map[string]any) {
	t.Helper()
	got := map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = map[string]any{}
		require.NoError(t, json.Unmarshal(b, &got))
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(resp))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("SHARKFIN_TOKEN", "sfk_test")
	t.Setenv("SHARKFIN_CREDENTIALS_FILE", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("SHARKFIN_SENDER_METADATA", "")
	t.Setenv("SHARKFIN_SENDER_METADATA_FILE", "")
	return srv, &got
}

func metaFile(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "sender.json")
	require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
	return p
}

func sendWith(t *testing.T, srvURL, flag string) error {
	t.Helper()
	var out, stderr bytes.Buffer
	opts := &sendOptions{addr: srvURL, format: "line", out: &out, errOut: &stderr, senderMetadata: flag}
	return runSend(t.Context(), opts, "dev", "hi")
}

func TestSendSenderMetadata(t *testing.T) {
	srv, got := captureServer(t, `{"id":1,"seq":1,"channel":"dev"}`)

	// Unset: no metadata key at all.
	require.NoError(t, sendWith(t, srv.URL, ""))
	require.NotContains(t, *got, "metadata")

	// File.
	path := metaFile(t, `{"model":"m-file"}`)
	t.Setenv("SHARKFIN_SENDER_METADATA_FILE", path)
	require.NoError(t, sendWith(t, srv.URL, ""))
	require.Equal(t, map[string]any{"sender_metadata": map[string]any{"model": "m-file"}}, (*got)["metadata"])

	// File is re-read on every send.
	require.NoError(t, os.WriteFile(path, []byte(`{"model":"m-file2"}`), 0o600))
	require.NoError(t, sendWith(t, srv.URL, ""))
	require.Equal(t, map[string]any{"sender_metadata": map[string]any{"model": "m-file2"}}, (*got)["metadata"])

	// Env beats file.
	t.Setenv("SHARKFIN_SENDER_METADATA", `{"model":"m-env"}`)
	require.NoError(t, sendWith(t, srv.URL, ""))
	require.Equal(t, map[string]any{"sender_metadata": map[string]any{"model": "m-env"}}, (*got)["metadata"])

	// Flag beats env.
	require.NoError(t, sendWith(t, srv.URL, `{"model":"m-flag","harness":"claude-code"}`))
	require.Equal(t, map[string]any{"sender_metadata": map[string]any{"model": "m-flag", "harness": "claude-code"}}, (*got)["metadata"])
}

func TestSendSenderMetadataFlagStrict(t *testing.T) {
	srv, got := captureServer(t, `{"id":1,"seq":1,"channel":"dev"}`)
	*got = nil
	err := sendWith(t, srv.URL, `{"foo":"x"}`)
	require.Error(t, err)
	require.Contains(t, err.Error(), "--sender-metadata")
	require.Nil(t, *got, "nothing is sent")
}

func TestSendSenderMetadataFileFailOpen(t *testing.T) {
	srv, got := captureServer(t, `{"id":1,"seq":1,"channel":"dev"}`)
	t.Setenv("SHARKFIN_SENDER_METADATA_FILE", filepath.Join(t.TempDir(), "missing.json"))
	require.NoError(t, sendWith(t, srv.URL, ""))
	require.NotContains(t, *got, "metadata")

	t.Setenv("SHARKFIN_SENDER_METADATA_FILE", metaFile(t, `{broken`))
	var out, stderr bytes.Buffer
	opts := &sendOptions{addr: srv.URL, format: "line", out: &out, errOut: &stderr}
	require.NoError(t, runSend(t.Context(), opts, "dev", "hi"))
	require.NotContains(t, *got, "metadata")
	require.Contains(t, stderr.String(), "SHARKFIN_SENDER_METADATA_FILE")
}

func TestSendCmdHasSenderMetadataFlag(t *testing.T) {
	require.NotNil(t, NewSendCmd().Flags().Lookup("sender-metadata"))
	require.NotNil(t, NewAskCmd().Flags().Lookup("sender-metadata"))
}

func askWith(t *testing.T, srvURL, flag string) error {
	t.Helper()
	var out, stderr bytes.Buffer
	opts := &askOptions{options: []string{"A:x", "B:y"}}
	opts.addr, opts.format, opts.out, opts.errOut, opts.senderMetadata = srvURL, "line", &out, &stderr, flag
	return runAsk(t.Context(), opts, "dev", "Which?")
}

func TestAskSenderMetadata(t *testing.T) {
	srv, got := captureServer(t, `{"id":9,"seq":4,"channel":"dev"}`)

	require.NoError(t, askWith(t, srv.URL, ""))
	require.NotContains(t, *got, "sender_metadata")

	t.Setenv("SHARKFIN_SENDER_METADATA_FILE", metaFile(t, `{"model":"m-file"}`))
	require.NoError(t, askWith(t, srv.URL, ""))
	require.Equal(t, map[string]any{"model": "m-file"}, (*got)["sender_metadata"])

	t.Setenv("SHARKFIN_SENDER_METADATA", `{"model":"m-env"}`)
	require.NoError(t, askWith(t, srv.URL, ""))
	require.Equal(t, map[string]any{"model": "m-env"}, (*got)["sender_metadata"])

	require.NoError(t, askWith(t, srv.URL, `{"model":"m-flag"}`))
	require.Equal(t, map[string]any{"model": "m-flag"}, (*got)["sender_metadata"])

	require.ErrorContains(t, askWith(t, srv.URL, `not json`), "--sender-metadata")

	// Broken file fails open.
	t.Setenv("SHARKFIN_SENDER_METADATA", "")
	t.Setenv("SHARKFIN_SENDER_METADATA_FILE", metaFile(t, `[]`))
	require.NoError(t, askWith(t, srv.URL, ""))
	require.NotContains(t, *got, "sender_metadata")
}

func TestSenderMetadataFileWithAccount(t *testing.T) {
	want := map[string]any{"account": "claude-work", "profile_revision": "13"}
	srv, got := captureServer(t, `{"id":1,"seq":1,"channel":"dev"}`)
	t.Setenv("SHARKFIN_SENDER_METADATA_FILE", metaFile(t, `{"account":"claude-work","profile_revision":"13"}`))
	require.NoError(t, sendWith(t, srv.URL, ""))
	require.Equal(t, map[string]any{"sender_metadata": want}, (*got)["metadata"])
	require.NoError(t, askWith(t, srv.URL, ""))
	require.Equal(t, want, (*got)["sender_metadata"])
}

func TestSenderMetadataHoldTarget(t *testing.T) {
	const meta = `{"hold_target":"worker:wkr_wi_1234abcd"}`
	want := map[string]any{"hold_target": "worker:wkr_wi_1234abcd"}
	srv, got := captureServer(t, `{"id":1,"seq":1,"channel":"dev"}`)
	require.NoError(t, sendWith(t, srv.URL, meta))
	require.Equal(t, map[string]any{"sender_metadata": want}, (*got)["metadata"])
	require.NoError(t, askWith(t, srv.URL, meta))
	require.Equal(t, want, (*got)["sender_metadata"])

	t.Setenv("SHARKFIN_SENDER_METADATA_FILE", metaFile(t, meta))
	require.NoError(t, sendWith(t, srv.URL, ""))
	require.Equal(t, map[string]any{"sender_metadata": want}, (*got)["metadata"])

	*got = nil
	require.ErrorContains(t, sendWith(t, srv.URL, `{"hold_target":"worker:*"}`), "hold_target")
	require.Nil(t, *got, "nothing is sent")
}
