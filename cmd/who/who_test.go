// SPDX-License-Identifier: Apache-2.0
package who

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func runCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := &cobra.Command{Use: "sharkfin"}
	cmd := NewWhoCmd()
	root.AddCommand(cmd)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

func TestWho(t *testing.T) {
	now := time.Now().UTC()
	seen := now.Add(-5 * time.Minute).Format(time.RFC3339)
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer sfk_who", r.Header.Get("Authorization"))
		calls = append(calls, r.Method+" "+r.URL.RequestURI())
		switch r.URL.Path {
		case "/api/v1/presence":
			_, _ = w.Write([]byte(`{"users":[
				{"username":"alice","type":"user","online":false,"last_seen":"` + seen + `","connections":{"ws":0,"watch":0,"presence":false}},
				{"username":"zed-agent","type":"agent","online":true,"state":"working","work_item":"wi_e15decb7","connections":{"ws":1,"watch":2,"presence":true}},
				{"username":"bob","type":"agent","online":true,"state":"idle","connections":{"ws":0,"watch":1,"presence":false}}
			]}`))
		case "/api/v1/presence/sharkfin":
			_, _ = w.Write([]byte(`{"username":"agent-sharkfin-claude","type":"agent","online":true,"state":"working","work_item":"wi_1","last_seen":"` + seen + `","connections":{"ws":0,"watch":1,"presence":false},"resolved_handle":"sharkfin"}`))
		default:
			http.Error(w, "user or handle not found: ghost", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	cred := filepath.Join(dir, "cred")
	require.NoError(t, os.WriteFile(cred, []byte("sfk_who\n"), 0600))
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", "") })

	out, err := runCLI(t, "who", "--credentials-file", cred, "--online", "--type", "agent")
	require.NoError(t, err)
	require.Equal(t, "GET /api/v1/presence?online=true&type=agent", calls[len(calls)-1])
	lines := strings.Split(strings.TrimSpace(out), "\n")
	require.Len(t, lines, 4, out)
	require.Contains(t, lines[0], "USERNAME")
	require.Contains(t, lines[0], "LAST_SEEN")
	// Online first, then alphabetical.
	require.True(t, strings.HasPrefix(lines[1], "bob "), out)
	require.True(t, strings.HasPrefix(lines[2], "zed-agent "), out)
	require.Contains(t, lines[2], "wi_e15decb7")
	require.Contains(t, lines[2], "ws:1,watch:2,presence")
	require.True(t, strings.HasPrefix(lines[3], "alice "), out)
	require.Contains(t, lines[3], "offline")
	require.Contains(t, lines[3], "5m ago")

	out, err = runCLI(t, "who", "--credentials-file", cred, "@sharkfin")
	require.NoError(t, err)
	require.Equal(t, "GET /api/v1/presence/sharkfin", calls[len(calls)-1])
	require.Contains(t, out, "@sharkfin → agent-sharkfin-claude (agent): online")
	require.Contains(t, out, "work item:   wi_1")

	out, err = runCLI(t, "who", "--credentials-file", cred, "--json", "sharkfin")
	require.NoError(t, err)
	var e Entry
	require.NoError(t, json.Unmarshal([]byte(out), &e))
	require.Equal(t, "sharkfin", e.ResolvedHandle)
	require.Equal(t, 1, e.Connections.Watch)

	_, err = runCLI(t, "who", "--credentials-file", cred, "ghost")
	require.Error(t, err)
	require.Contains(t, err.Error(), "not found")

	_, err = runCLI(t, "who", "--credentials-file", cred, "--type", "robot")
	require.Error(t, err)
}
