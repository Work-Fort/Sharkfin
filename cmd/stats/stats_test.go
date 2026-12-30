// SPDX-License-Identifier: Apache-2.0
package stats

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

const (
	messages = `{"days":7,"time_zone":"UTC","totals":{"today":{"count":5,"previous":8},"week":{"count":20,"previous":8},"all_time":{"count":1200,"previous":1180}},` +
		`"daily":[{"date":"2026-12-29","count":15,"total":1195},{"date":"2026-12-30","count":5,"total":1200}],"hourly":[0,20],` +
		`"channels":[{"uuid":"u","name":"general","count":12}],"senders":{"people":4,"agents":15,"services":1}}`
	activity = `{"chat_people_sending":"SMALL_COUNT_BUCKET_SIX_TO_TWENTY","chat_agents_sending":"SMALL_COUNT_BUCKET_ZERO"}`
)

func TestStats(t *testing.T) {
	var asked []string
	status, body := http.StatusOK, messages
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.RequestURI())
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", nil) })
	t.Setenv("SHARKFIN_TOKEN", "test-token")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	run := func(args ...string) (string, error) {
		asked = nil
		cmd := NewStatsCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(args)
		err := cmd.Execute()
		return out.String(), err
	}

	out, err := run()
	require.NoError(t, err)
	require.Equal(t, []string{"GET /api/v1/stats/messages?days=30&tz=UTC"}, asked)
	require.Equal(t, `PERIOD     MESSAGES  CHANGE
Today      5         -3 compared with this time yesterday
This week  20        +12 compared with this time last week
All time   1200      +20 in the last 7 days

People and agents
SENDER    MESSAGES
People    4
Agents    15
Services  1

Busiest channels
CHANNEL   MESSAGES
#general  12

Messages per day
DATE        MESSAGES  ALL MESSAGES
2026-12-29  15        1195
2026-12-30  5         1200

By hour of the day
HOUR   MESSAGES
00:00  0
01:00  20

Counts include private channels and direct messages. Days and hours are in UTC.
`, out)

	out, err = run("--json", "--days", "7", "--tz", "America/Edmonton")
	require.NoError(t, err)
	require.Equal(t, []string{"GET /api/v1/stats/messages?days=7&tz=America%2FEdmonton"}, asked)
	require.Equal(t, messages+"\n", out)

	body = activity
	out, err = run("usage", "--since", "2026-12-14T00:00:00Z", "--until", "2026-12-21T00:00:00Z")
	require.NoError(t, err)
	require.Equal(t, []string{"GET /api/v1/usage/activity?window_end=2026-12-21T00%3A00%3A00Z&window_start=2026-12-14T00%3A00%3A00Z"}, asked)
	require.Equal(t, "SENDER  ACTIVE\nPeople  6-20\nAgents  0\n\nFrom 2026-12-14T00:00:00Z to 2026-12-21T00:00:00Z.\n", out)
	out, err = run("usage", "--until", "2026-12-21T00:00:00Z", "--json")
	require.NoError(t, err)
	require.Contains(t, asked[0], "window_start=2026-12-14T00%3A00%3A00Z")
	require.Equal(t, activity+"\n", out)

	for _, args := range [][]string{{"extra"}, {"usage", "--since", "monday"}, {"usage", "--until", "2026-12-21"}} {
		_, err = run(args...)
		require.Error(t, err)
		require.Empty(t, asked)
	}

	status, body = http.StatusForbidden, "permission denied: sharkfin:usage:view"
	_, err = run("usage")
	require.ErrorContains(t, err, "permission denied: sharkfin:usage:view")
	_, err = run("--json")
	require.ErrorContains(t, err, "403")
}

func TestUsageDefaultWindow(t *testing.T) {
	var q map[string][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q = r.URL.Query()
		_, _ = io.WriteString(w, activity)
	}))
	defer srv.Close()
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", nil) })
	t.Setenv("SHARKFIN_TOKEN", "test-token")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	cmd := NewStatsCmd()
	cmd.SetOut(io.Discard)
	cmd.SetContext(context.Background())
	var o options
	require.NoError(t, o.usage(cmd, time.Date(2026, 12, 30, 12, 0, 0, 5, time.UTC)))
	require.Equal(t, []string{"2026-12-23T12:00:00Z"}, q["window_start"])
	require.Equal(t, []string{"2026-12-30T12:00:00Z"}, q["window_end"])
}
