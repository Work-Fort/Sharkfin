// SPDX-License-Identifier: Apache-2.0
package decisions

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

func card(id int, prompt string) string {
	return fmt.Sprintf(`{"message":{"id":"%d","seq":"%d","channel":"general","from":"builder","body":"text","metadata":%q,"sent_at":"2026-12-01T09:00:00Z"},"channel_uuid":"u"}`,
		id, id, `{"a2ui_prompt":`+prompt+`}`)
}

func TestDecisions(t *testing.T) {
	question := `{"kind":"question","question":"Ship\n it?","options":[{"id":"A","label":"Yes"}],"for":["alice"]}`
	checklist := `{"kind":"checklist","mode":"checklist","question":"Release","options":[{"id":"A","label":"Tag"}]}`
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RequestURI())
		switch q := r.URL.Query(); {
		case q.Get("scope") == "untargeted":
			_, _ = io.WriteString(w, `{"decisions":[`+card(7, checklist)+`],"open_count":3}`)
		case q.Get("scope") == "sent":
			_, _ = io.WriteString(w, `{"decisions":[`+card(8, question)+`],"open_count":3,"next_cursor":"n"}`)
		case q.Get("cursor") == "":
			_, _ = io.WriteString(w, `{"decisions":[`+card(1, question)+`,`+card(2, question)+`],"open_count":3,"next_cursor":"n"}`)
		default:
			_, _ = io.WriteString(w, `{"decisions":[`+card(3, question)+`],"open_count":3}`)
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
		cmd := NewDecisionsCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(args)
		err := cmd.Execute()
		return out.String(), err
	}

	out, err := run()
	require.NoError(t, err)
	require.Equal(t, []string{"/api/v1/me/decisions?limit=50&scope=for_me", "/api/v1/me/decisions?cursor=n&limit=48&scope=for_me"}, asked)
	require.Contains(t, out, "3 open for you\n#general#1  2026-12-01T09:00:00Z  @builder  question  Ship it?\n")
	require.Contains(t, out, "#general#3 ")

	out, err = run("--limit", "2")
	require.NoError(t, err)
	require.Len(t, asked, 1)
	require.Contains(t, out, "raise --limit")

	out, err = run("--untargeted")
	require.NoError(t, err)
	require.Equal(t, []string{"/api/v1/me/decisions?limit=50&scope=untargeted"}, asked)
	require.Equal(t, "1 open in your channels\n#general#7  2026-12-01T09:00:00Z  @builder  checklist  Release\n", out)

	out, err = run("--json", "--untargeted")
	require.NoError(t, err)
	require.JSONEq(t, `{"decisions":[`+card(7, checklist)+`],"open_count":3}`, out)

	out, err = run("--json", "--all")
	require.NoError(t, err)
	require.Contains(t, out, `"for_me":{`)
	require.Contains(t, out, `"untargeted":{`)

	out, err = run("--sent", "--limit", "1")
	require.NoError(t, err)
	require.Equal(t, []string{"/api/v1/me/decisions?limit=1&scope=sent"}, asked)
	require.Equal(t, "1 open sent by you, and more\n#general#8  2026-12-01T09:00:00Z  @builder  question  Ship it?\n", out)

	out, err = run("--json", "--sent", "--limit", "1")
	require.NoError(t, err)
	require.JSONEq(t, `{"decisions":[`+card(8, question)+`],"open_count":3,"next_cursor":"n"}`, out)

	for _, both := range [][]string{{"--all", "--untargeted"}, {"--all", "--sent"}, {"--untargeted", "--sent"}} {
		_, err = run(both...)
		require.Error(t, err, both)
	}
	_, err = run("--order", "desc")
	require.NoError(t, err)
	require.Equal(t, []string{"/api/v1/me/decisions?limit=50&order=desc&scope=for_me", "/api/v1/me/decisions?cursor=n&limit=48&order=desc&scope=for_me"}, asked)
	_, err = run("--order", "asc")
	require.NoError(t, err)
	require.Equal(t, "/api/v1/me/decisions?limit=50&scope=for_me", asked[0])
	_, err = run("--order", "newest")
	require.ErrorContains(t, err, "--order must be asc or desc")
	require.Empty(t, asked)

	_, err = run("--limit", "0")
	require.Error(t, err)
	require.Empty(t, asked)
}
