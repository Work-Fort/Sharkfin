// SPDX-License-Identifier: Apache-2.0
package references

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func TestReferences(t *testing.T) {
	const (
		head = `{"target_channel_uuid":"u","target_channel":"general","target_seq":"12"`
		one  = `{"message":{"id":"101","seq":"3","channel":"random","from":"ann","body":"see\n #general#12","sent_at":"2026-12-01T09:00:00Z"},"channel_uuid":"r"}`
		two  = `{"message":{"id":"102","seq":"4","channel":"random","from":"bob","body":"also #general#12","sent_at":"2026-12-01T09:01:00Z"},"channel_uuid":"r"}`
	)
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RequestURI())
		switch {
		case r.URL.Path == "/api/v1/channels/general/messages/13/references":
			_, _ = io.WriteString(w, head+`}`)
		case r.URL.Path == "/api/v1/channels/general/messages/14/references":
			http.Error(w, "message not found", http.StatusNotFound)
		case r.URL.Query().Get("cursor") == "":
			_, _ = io.WriteString(w, head+`,"references":[`+one+`],"next_cursor":"n"}`)
		default:
			_, _ = io.WriteString(w, head+`,"references":[`+two+`]}`)
		}
	}))
	defer srv.Close()
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", nil) })
	t.Setenv("SHARKFIN_TOKEN", "test-token")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	run := func(args ...string) (string, error) {
		asked = nil
		cmd := NewReferencesCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(args)
		err := cmd.Execute()
		return out.String(), err
	}

	out, err := run("#general#12")
	require.NoError(t, err)
	require.Equal(t, []string{
		"/api/v1/channels/general/messages/12/references?limit=50&order=asc",
		"/api/v1/channels/general/messages/12/references?cursor=n&limit=49&order=asc",
	}, asked)
	require.Equal(t, "#random#3  2026-12-01T09:00:00Z  @ann  see #general#12\n#random#4  2026-12-01T09:01:00Z  @bob  also #general#12\n", out)

	out, err = run("-c", "general", "12", "--limit", "1", "--order", "desc")
	require.NoError(t, err)
	require.Equal(t, []string{"/api/v1/channels/general/messages/12/references?limit=1&order=desc"}, asked)
	require.Contains(t, out, "raise --limit")

	out, err = run("general/12", "--json")
	require.NoError(t, err)
	require.JSONEq(t, head+`,"references":[`+one+`,`+two+`]}`, out)

	out, err = run("general#13")
	require.NoError(t, err)
	require.Equal(t, "No later messages link here.\n", out)

	_, err = run("general#14")
	require.ErrorContains(t, err, "message not found")

	for _, args := range [][]string{{"12"}, {"general#0"}, {"general#12", "--limit", "0"}, {"general#12", "--order", "DESC"}, {}} {
		_, err = run(args...)
		require.Error(t, err, args)
		require.Empty(t, asked, args)
	}
}
