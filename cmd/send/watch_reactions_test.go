// SPDX-License-Identifier: Apache-2.0
package send

import (
	"bytes"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func TestSendWatchReactions(t *testing.T) {
	srv, got := captureServer(t, `{"id":1,"seq":1,"channel":"dev"}`)
	old := viper.Get("daemon")
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", old) })
	run := func(args ...string) {
		cmd := NewSendCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append(args, "dev", "hi"))
		t.Setenv("SHARKFIN_CLIENT_CERT", "")
		t.Setenv("SHARKFIN_CLIENT_KEY", "")
		require.NoError(t, cmd.Execute(), out.String())
	}
	run()
	require.NotContains(t, *got, "metadata")
	run("--watch-reactions")
	require.Equal(t, map[string]any{"watch_reactions": true}, (*got)["metadata"])
	run("--watch-reactions", "--sender-metadata", `{"model":"m"}`)
	require.Equal(t, map[string]any{"watch_reactions": true, "sender_metadata": map[string]any{"model": "m"}}, (*got)["metadata"])
}
