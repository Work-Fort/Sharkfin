// SPDX-License-Identifier: Apache-2.0
package send

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func runWithdraw(t *testing.T, status int, body string, args ...string) (path string, sent map[string]any, out string, err error) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.Method + " " + r.URL.Path
		require.Equal(t, "Bearer sfk_test", r.Header.Get("Authorization"))
		require.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	t.Setenv("SHARKFIN_TOKEN", "sfk_test")
	t.Setenv("SHARKFIN_CREDENTIALS_FILE", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	prev := viper.GetString("daemon")
	viper.Set("daemon", srv.URL)
	defer viper.Set("daemon", prev)
	cmd := NewAskCmd()
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	cmd.SetArgs(append([]string{"withdraw"}, args...))
	err = cmd.ExecuteContext(t.Context())
	return path, sent, buf.String(), err
}

func TestAskWithdraw(t *testing.T) {
	const ok = `{"message_id":9,"seq":42,"channel":"design","response":{"withdrawn":true}}`
	const bySeq = "POST /api/v1/channels/design/messages/42/a2ui-resolve"
	for _, tc := range []struct {
		name string
		args []string
		path string
	}{
		{"channel#N", []string{"design#42"}, bySeq},
		{"#channel#N", []string{"#design#42"}, bySeq},
		{"channel/N", []string{"design/42"}, bySeq},
		{"-c channel N", []string{"-c", "design", "42"}, bySeq},
		{"message id", []string{"9"}, "POST /api/v1/messages/9/a2ui-resolve"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, sent, out, err := runWithdraw(t, http.StatusOK, ok, tc.args...)
			require.NoError(t, err)
			require.Equal(t, tc.path, path)
			require.Equal(t, map[string]any{"withdrawn": true}, sent)
			require.Equal(t, "withdrew #design#42 (id=9)\n", out)
		})
	}

	_, sent, out, err := runWithdraw(t, http.StatusOK, ok, "design#42", "--reason", "Wrong channel", "--format", "json")
	require.NoError(t, err)
	require.Equal(t, map[string]any{"withdrawn": true, "summary": "Wrong channel"}, sent)
	require.JSONEq(t, ok, out)
}

func TestAskWithdrawErrors(t *testing.T) {
	_, _, _, err := runWithdraw(t, http.StatusConflict, "question already answered", "design#42")
	require.ErrorContains(t, err, "question already answered")

	path, _, _, err := runWithdraw(t, http.StatusOK, `{}`, "design#x")
	require.Error(t, err)
	require.Empty(t, path, "nothing is sent for a bad reference")

	// A server from before withdrawals must never be reported as a success.
	_, _, _, err = runWithdraw(t, http.StatusOK, `{"message_id":9,"seq":42,"channel":"design","response":{}}`, "design#42")
	require.ErrorContains(t, err, "did not withdraw")
}
