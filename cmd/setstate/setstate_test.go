// SPDX-License-Identifier: Apache-2.0
package setstate

import (
	"bytes"
	"encoding/json"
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
	root.AddCommand(NewSetStateCmd())
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

func TestSetState(t *testing.T) {
	var gotMethod, gotPath string
	var gotBody map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer sfk_state", r.Header.Get("Authorization"))
		gotMethod, gotPath = r.Method, r.URL.Path
		gotBody = nil
		require.NoError(t, json.NewDecoder(r.Body).Decode(&gotBody))
		resp := map[string]any{"username": "agent-x", "type": "agent", "online": true, "state": gotBody["state"], "connections": map[string]any{"ws": 0, "watch": 1, "presence": false}}
		if wi := gotBody["work_item"]; wi != "" {
			resp["work_item"] = wi
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	cred := filepath.Join(dir, "cred")
	require.NoError(t, os.WriteFile(cred, []byte("sfk_state\n"), 0600))
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", "") })

	out, err := runCLI(t, "set-state", "--credentials-file", cred, "working", "--work-item", "wi_e15decb7")
	require.NoError(t, err)
	require.Equal(t, http.MethodPut, gotMethod)
	require.Equal(t, "/api/v1/me/state", gotPath)
	require.Equal(t, map[string]string{"state": "working", "work_item": "wi_e15decb7"}, gotBody)
	require.Equal(t, "agent-x: working (wi_e15decb7)\n", out)

	out, err = runCLI(t, "set-state", "--credentials-file", cred, "--json", "idle")
	require.NoError(t, err)
	require.Equal(t, map[string]string{"state": "idle"}, gotBody)
	require.Contains(t, out, `"state": "idle"`)

	_, err = runCLI(t, "set-state", "--credentials-file", cred, "sleeping")
	require.Error(t, err)
}
