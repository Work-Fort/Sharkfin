// SPDX-License-Identifier: Apache-2.0
package send

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func replyToServer(t *testing.T, got *map[string]any) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		require.NoError(t, json.Unmarshal(b, got))
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":9,"seq":4,"channel":"design"}`))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("SHARKFIN_TOKEN", "sfk_test")
	t.Setenv("SHARKFIN_CREDENTIALS_FILE", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	return srv
}

func TestRunSendReplyTo(t *testing.T) {
	var got map[string]any
	srv := replyToServer(t, &got)
	var out bytes.Buffer
	opts := &sendOptions{addr: srv.URL, format: "line", out: &out, errOut: io.Discard, replyTo: []string{"@flow", "kazw", "FLOW"}}
	require.NoError(t, runSend(t.Context(), opts, "design", "hello"))
	require.Equal(t, []any{"flow", "kazw"}, got["reply_to"])

	got = nil
	opts.replyTo = nil
	require.NoError(t, runSend(t.Context(), opts, "design", "hello"))
	_, has := got["reply_to"]
	require.False(t, has)

	opts.replyTo = []string{"not valid"}
	err := runSend(t.Context(), opts, "design", "hello")
	require.ErrorContains(t, err, "--reply-to")
}

func TestRunAskReplyTo(t *testing.T) {
	var got map[string]any
	srv := replyToServer(t, &got)
	var out bytes.Buffer
	opts := &askOptions{options: []string{"A:One", "B:Two"}}
	opts.addr, opts.format, opts.out, opts.errOut = srv.URL, "line", &out, io.Discard
	opts.replyTo = []string{"sharkfin", "@kazw"}
	require.NoError(t, runAsk(t.Context(), opts, "design", "Which?"))
	require.Equal(t, []any{"sharkfin", "kazw"}, got["reply_to"])

	opts.replyTo = make([]string, 11)
	for i := range opts.replyTo {
		opts.replyTo[i] = string(rune('a' + i))
	}
	require.ErrorContains(t, runAsk(t.Context(), opts, "design", "Which?"), "--reply-to")
}

func TestReplyToFlagsRegistered(t *testing.T) {
	require.NotNil(t, NewSendCmd().Flags().Lookup("reply-to"))
	require.NotNil(t, NewAskCmd().Flags().Lookup("reply-to"))
}
