// SPDX-License-Identifier: Apache-2.0
package watch

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func TestUrgencyFilterCritical(t *testing.T) {
	for filter, want := range map[string][]string{
		"all":      {"passive", "active", "critical"},
		"active":   {"active", "critical"},
		"critical": {"critical"},
		"passive":  {"passive"},
	} {
		opts := &watchOptions{urgency: filter, format: "line", onUpdate: "ignore"}
		require.NoError(t, validateOptions(opts), filter)
		var got []string
		for _, u := range []string{"passive", "active", "critical"} {
			if matchesNotification(Notification{Channel: "ops", Urgency: u}, opts) {
				got = append(got, u)
			}
		}
		require.Equal(t, want, got, filter)
	}
}

func TestWatchSetCritical(t *testing.T) {
	var body string
	reply := `{"channel":"ops","notify_level":"mentions","notify_critical":true}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `[{"channel":"ops","notify_level":"all","notify_critical":true},{"channel":"dev","notify_level":"all"}]`)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		_, _ = io.WriteString(w, reply)
	}))
	defer srv.Close()
	prev := viper.Get("daemon")
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", prev) })
	cred := filepath.Join(t.TempDir(), "agent")
	require.NoError(t, os.WriteFile(cred, []byte("sfk_testtoken\n"), 0o600))
	run := func(args ...string) (string, string, error) {
		body = ""
		var out, errOut bytes.Buffer
		cmd := NewWatchCmd()
		cmd.SetOut(&out)
		cmd.SetErr(&errOut)
		cmd.SetArgs(append(args, "--credentials-file", cred))
		err := cmd.Execute()
		return out.String(), errOut.String(), err
	}

	out, _, err := run("set", "ops", "mentions", "--critical")
	require.NoError(t, err)
	require.JSONEq(t, `{"level":"mentions","permanent":true,"notify_critical":true}`, body)
	require.Contains(t, out, "Updated #ops notification level to mentions")
	require.Contains(t, out, "Critical alerts on for #ops")

	out, _, err = run("set", "ops", "--critical")
	require.NoError(t, err)
	require.JSONEq(t, `{"notify_critical":true}`, body)
	require.Equal(t, "Critical alerts on for #ops\n", out)

	reply = `{"channel":"ops","notify_level":"none","notify_critical":true}`
	out, _, err = run("set", "ops", "--critical")
	require.NoError(t, err)
	require.Contains(t, out, "muted")

	reply = `{"channel":"ops","notify_level":"mentions","notify_critical":false}`
	out, _, err = run("set", "ops", "--no-critical")
	require.NoError(t, err)
	require.JSONEq(t, `{"notify_critical":false}`, body)
	require.Equal(t, "Critical alerts off for #ops\n", out)

	// A server that predates the flag ignores it.
	reply = `{"channel":"ops","notify_level":"mentions"}`
	out, errOut, err := run("set", "ops", "mentions", "--critical")
	require.NoError(t, err)
	require.NotContains(t, out, "Critical alerts on")
	require.Contains(t, errOut, "does not support critical alerts")

	for _, args := range [][]string{{"set", "ops"}, {"set", "ops", "--critical", "--no-critical"}} {
		_, _, err = run(args...)
		require.Error(t, err, args)
		require.Empty(t, body)
	}

	out, _, err = run("list")
	require.NoError(t, err)
	require.Regexp(t, `#ops +all, critical\n`, out)
	require.Regexp(t, `#dev +all\n`, out)
}
