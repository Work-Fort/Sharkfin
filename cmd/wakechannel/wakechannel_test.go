// SPDX-License-Identifier: Apache-2.0
package wakechannel

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func TestWakeChannel(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.RequestURI())
		switch {
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPut:
			_, _ = io.WriteString(w, `{}`)
		case r.URL.Path == "/api/v1/channels/empty/wake-agents":
			_, _ = io.WriteString(w, `{}`)
		case r.URL.Path == "/api/v1/channels/ops/wake-agents":
			_, _ = io.WriteString(w, `{"agents":[{"identity_id":"a","username":"build","eligible":true,"created_at":"2026-12-30T08:00:00Z"},{"identity_id":"b","username":"old","created_at":"2026-12-30T08:01:00Z"}]}`)
		case r.URL.Query().Get("cursor") == "":
			_, _ = io.WriteString(w, `{"channels":[{"channel_uuid":"u","channel":"ops","created_at":"2026-12-30T08:00:00Z"}],"next_cursor":"n"}`)
		default:
			_, _ = io.WriteString(w, `{"channels":[{"channel_uuid":"v","channel":"old","archived":true,"created_at":"2026-12-30T08:01:00Z"}]}`)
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
		cmd := NewWakeChannelCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(args)
		err := cmd.Execute()
		return out.String(), err
	}

	for _, c := range []struct {
		args  []string
		asked []string
		out   string
	}{
		{[]string{"list"}, []string{"GET /api/v1/me/wake-channels?limit=200", "GET /api/v1/me/wake-channels?cursor=n&limit=200"},
			"#ops  since 2026-12-30T08:00:00Z\n#old  since 2026-12-30T08:01:00Z  (archived)\n"},
		{[]string{"list", "--channel", "#ops"}, []string{"GET /api/v1/channels/ops/wake-agents?limit=200"},
			"@build  since 2026-12-30T08:00:00Z\n@old  since 2026-12-30T08:01:00Z  (no longer eligible)\n"},
		{[]string{"list", "--channel", "empty"}, []string{"GET /api/v1/channels/empty/wake-agents?limit=200"}, "#empty wakes no agents.\n"},
		{[]string{"on", "ops"}, []string{"PUT /api/v1/me/wake-channels/ops"}, "#ops wakes you\n"},
		{[]string{"off", "--channel", "ops"}, []string{"DELETE /api/v1/me/wake-channels/ops"}, "#ops no longer wakes you\n"},
		{[]string{"on", "--channel", "ops", "--agent", "@build"}, []string{"PUT /api/v1/channels/ops/wake-agents/build"}, "#ops wakes @build\n"},
		{[]string{"off", "ops", "--agent", "build"}, []string{"DELETE /api/v1/channels/ops/wake-agents/build"}, "#ops no longer wakes @build\n"},
	} {
		out, err := run(c.args...)
		require.NoError(t, err, c.args)
		require.Equal(t, c.asked, asked)
		require.Equal(t, c.out, out)
	}
	out, err := run("list", "--channel", "ops", "--json")
	require.NoError(t, err)
	require.Contains(t, out, `"identity_id":"a"`)

	for _, args := range [][]string{{"on"}, {"on", "ops", "--channel", "dev"}, {"on", "ops", "--agent", ""}, {"list", "--channel", ""}} {
		_, err := run(args...)
		require.Error(t, err, args)
		require.Empty(t, asked, args)
	}
}
