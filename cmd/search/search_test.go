// SPDX-License-Identifier: Apache-2.0
package search

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func hit(id int) string {
	return fmt.Sprintf(`{"message":{"id":"%d","seq":"%d","channel":"general","from":"alice","body":"We\n deploy","sent_at":"2026-12-01T09:00:00Z"},"channel_uuid":"u","snippet":"We deploy"}`, id, id)
}

func TestSearch(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RequestURI())
		switch q := r.URL.Query(); {
		case q.Get("q") == "nothing":
			_, _ = io.WriteString(w, `{"results":[]}`)
		case q.Get("q") == "bad":
			http.Error(w, "after must be earlier than before", http.StatusBadRequest)
		case q.Get("cursor") == "":
			_, _ = io.WriteString(w, `{"results":[`+hit(3)+`,`+hit(2)+`],"next_cursor":"n"}`)
		default:
			_, _ = io.WriteString(w, `{"results":[`+hit(1)+`]}`)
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
		cmd := NewSearchCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(args)
		err := cmd.Execute()
		return out.String(), err
	}

	out, err := run("deploy", "now")
	require.NoError(t, err)
	require.Equal(t, []string{"/api/v1/messages/search?limit=25&q=deploy+now", "/api/v1/messages/search?cursor=n&limit=23&q=deploy+now"}, asked)
	require.Equal(t, "#general#3  2026-12-01T09:00:00Z  @alice  We deploy\n#general#2  2026-12-01T09:00:00Z  @alice  We deploy\n#general#1  2026-12-01T09:00:00Z  @alice  We deploy\n", out)

	out, err = run("deploy", "--limit", "2", "--channel", "#general", "--from", "@alice", "--after", "2026-12-01T00:00:00Z", "--before", "2026-12-02T00:00:00Z")
	require.NoError(t, err)
	require.Equal(t, []string{"/api/v1/messages/search?after=2026-12-01T00%3A00%3A00Z&before=2026-12-02T00%3A00%3A00Z&channel=general&from=alice&limit=2&q=deploy"}, asked)
	require.Contains(t, out, "raise --limit")

	out, err = run("deploy", "--cursor", "n", "--json")
	require.NoError(t, err)
	require.Len(t, asked, 1)
	require.JSONEq(t, `{"results":[`+hit(1)+`]}`, out)

	out, err = run("nothing")
	require.NoError(t, err)
	require.Equal(t, "No matching messages.\n", out)
	out, err = run("nothing", "--json")
	require.NoError(t, err)
	require.Equal(t, "{\"results\":[]}\n", out)

	_, err = run("bad")
	require.ErrorContains(t, err, "after must be earlier than before")
	for _, args := range [][]string{{}, {"a", "--limit", "0"}} {
		_, err = run(args...)
		require.Error(t, err)
		require.Empty(t, asked)
	}
}
