// SPDX-License-Identifier: Apache-2.0
package metadata

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func TestMetadataCommands(t *testing.T) {
	var method, body string
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		require.Equal(t, "Bearer sfk_meta", r.Header.Get("Authorization"))
		require.Equal(t, "/api/v1/me/metadata", r.URL.Path)
		raw, _ := io.ReadAll(r.Body)
		method, body = r.Method, string(raw)
		_, _ = w.Write([]byte(`{"username":"me","metadata":{"model":"m1"}}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	cred := filepath.Join(dir, "cred")
	require.NoError(t, os.WriteFile(cred, []byte("sfk_meta\n"), 0600))
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", "") })

	run := func(args ...string) (string, error) {
		root := &cobra.Command{Use: "sharkfin", SilenceUsage: true, SilenceErrors: true}
		root.AddCommand(NewMetadataCmd())
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs(append([]string{"metadata"}, append(args, "--credentials-file", cred)...))
		err := root.Execute()
		return out.String(), err
	}

	for _, tc := range []struct {
		name   string
		args   []string
		method string
		body   string
	}{
		{"get", []string{"get"}, http.MethodGet, ""},
		{"clear", []string{"clear"}, http.MethodPut, `{}`},
		{"patch", []string{"set", "--model", "m1", "--runtime", "r", "--label", "", "--set", "harness=a=b"},
			http.MethodPatch, `{"model":"m1","runtime":"r","label":"","harness":"a=b"}`},
		{"flags override json", []string{"set", "--json", `{"label":null,"model":"x"}`, "--model", "m1"},
			http.MethodPatch, `{"label":null,"model":"m1"}`},
		{"replace", []string{"set", "--replace", "--model", "m1"}, http.MethodPut, `{"model":"m1"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := run(tc.args...)
			require.NoError(t, err)
			require.Equal(t, tc.method, method)
			if tc.body == "" {
				require.Empty(t, body)
			} else {
				require.JSONEq(t, tc.body, body)
			}
			require.JSONEq(t, `{"model":"m1"}`, out)
		})
	}

	before := calls
	for _, args := range [][]string{
		{"set"}, {"set", "--set", "novalue"}, {"set", "--set", "=v"}, {"set", "--json", "null"}, {"set", "--json", "[1]"},
	} {
		_, err := run(args...)
		require.Error(t, err, "%v", args)
	}
	require.Equal(t, before, calls, "invalid input must not reach the server")
}
