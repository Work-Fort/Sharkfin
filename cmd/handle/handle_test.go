// SPDX-License-Identifier: Apache-2.0
package handle

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func runCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := &cobra.Command{Use: "sharkfin"}
	root.AddCommand(NewHandleCmd())
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

func TestHandleClaimReleaseWhoList(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer sfk_handle", r.Header.Get("Authorization"))
		calls = append(calls, r.Method+" "+r.URL.RequestURI())
		switch r.Method + " " + r.URL.RequestURI() {
		case "POST /api/v1/handles/sharkfin/claim":
			_, _ = w.Write([]byte(`{"slug":"sharkfin","holder":"agent-sharkfin-claude","previous_holder":"agent-sharkfin-antigravity","changed":true}`))
		case "POST /api/v1/handles/hive/claim":
			_, _ = w.Write([]byte(`{"slug":"hive","holder":"agent-sharkfin-claude","changed":false}`))
		case "POST /api/v1/handles/sharkfin/release":
			_, _ = w.Write([]byte(`{"slug":"sharkfin","previous_holder":"agent-sharkfin-claude","changed":true}`))
		case "POST /api/v1/handles/flow/claim":
			http.Error(w, "not allowed to claim this handle", http.StatusForbidden)
		case "DELETE /api/v1/handles/old":
			w.WriteHeader(http.StatusNoContent)
		case "DELETE /api/v1/handles/sharkfin":
			http.Error(w, "handle is held", http.StatusConflict)
		case "GET /api/v1/handles/sharkfin":
			_, _ = w.Write([]byte(`{"slug":"sharkfin","mode":"exclusive","holder":"agent-sharkfin-claude","holder_online":true}`))
		case "GET /api/v1/handles?all=true":
			_, _ = w.Write([]byte(`[{"slug":"ops","mode":"exclusive"},{"slug":"sharkfin","mode":"exclusive","holder":"agent-sharkfin-claude"},{"slug":"team","mode":"broadcast","members":["a","b"]}]`))
		default:
			t.Logf("unexpected %s %s", r.Method, r.URL.RequestURI())
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	cred := filepath.Join(dir, "cred")
	require.NoError(t, os.WriteFile(cred, []byte("sfk_handle\n"), 0600))
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", "") })

	out, err := runCLI(t, "handle", "claim", "@sharkfin", "--credentials-file", cred)
	require.NoError(t, err)
	require.Equal(t, "claimed @sharkfin (previously agent-sharkfin-antigravity)\n", out)

	out, err = runCLI(t, "handle", "claim", "hive", "--credentials-file", cred)
	require.NoError(t, err)
	require.Equal(t, "@hive already held by agent-sharkfin-claude (unchanged)\n", out)

	out, err = runCLI(t, "handle", "who", "sharkfin", "--credentials-file", cred)
	require.NoError(t, err)
	require.Equal(t, "@sharkfin held by agent-sharkfin-claude (online)\n", out)

	out, err = runCLI(t, "handle", "list", "--all", "--credentials-file", cred)
	require.NoError(t, err)
	require.Contains(t, out, "@ops       -                      unheld")
	require.Contains(t, out, "@sharkfin  agent-sharkfin-claude  offline")
	require.Contains(t, out, "@team      a,b                    broadcast")

	out, err = runCLI(t, "handle", "release", "sharkfin", "--credentials-file", cred, "--format", "json")
	require.NoError(t, err)
	require.Contains(t, out, `"previous_holder":"agent-sharkfin-claude"`)

	_, err = runCLI(t, "handle", "claim", "flow", "--credentials-file", cred)
	require.ErrorContains(t, err, "403")
	require.ErrorContains(t, err, "not allowed to claim this handle")

	out, err = runCLI(t, "handle", "delete", "@old", "--credentials-file", cred)
	require.NoError(t, err)
	require.Equal(t, "deleted @old\n", out)

	out, err = runCLI(t, "handle", "delete", "old", "--credentials-file", cred, "--format", "json")
	require.NoError(t, err)
	require.JSONEq(t, `{"slug":"old","deleted":true}`, out)

	_, err = runCLI(t, "handle", "delete", "sharkfin", "--credentials-file", cred)
	require.ErrorContains(t, err, "409")
	require.ErrorContains(t, err, "handle is held")

	require.Len(t, calls, 9)
}
