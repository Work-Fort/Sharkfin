// SPDX-License-Identifier: Apache-2.0
package admin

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

func TestDeactivateExternal(t *testing.T) {
	status, reply := http.StatusOK, `{"username":"kevin","deactivated":true,"deactivated_at":"2026-12-28T00:00:00Z"}`
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls = append(calls, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
		require.JSONEq(t, `{"issuer":"https://a.example/","subject":" Sub:é "}`, string(body), "sent as given")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, reply)
	}))
	defer srv.Close()
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", nil) })
	for _, name := range []string{"SHARKFIN_CLIENT_CERT", "SHARKFIN_CLIENT_KEY", "SHARKFIN_CA_CERT"} {
		t.Setenv(name, "")
	}
	cred := filepath.Join(t.TempDir(), "cred")
	require.NoError(t, os.WriteFile(cred, []byte("tok\n"), 0600))
	run := func(args ...string) (string, error) {
		cmd := NewAdminCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(append([]string{"deactivate-external", "--credentials-file", cred}, args...))
		err := cmd.Execute()
		return out.String(), err
	}
	named := []string{"--issuer", "https://a.example/", "--subject", " Sub:é "}

	out, err := run(named...)
	require.NoError(t, err)
	require.Contains(t, out, `Deactivated external identity "kevin"`)
	require.Equal(t, []string{"POST /api/v1/admin/external-identities/deactivate Bearer tok"}, calls)

	for want, args := range map[string][]string{
		"are required":     {"--issuer", "https://a.example/"},
		"--db has no":      append([]string{"--db", "x.db"}, named...),
		"unknown command":  append([]string{"kevin"}, named...),
		"unknown flag":     append([]string{"--username", "kevin"}, named...),
		"invalid UTF-8":    {"--issuer", "https://a.example/", "--subject", "\xff"},
		"must be set toge": append([]string{"--client-cert", "c.pem"}, named...),
	} {
		_, err := run(args...)
		require.ErrorContains(t, err, want)
	}
	require.Len(t, calls, 1, "nothing was sent")

	reply = `{"username":"kevin"}`
	out, err = run(named...)
	require.ErrorContains(t, err, "did not confirm")
	require.NotContains(t, out, "Deactivated")
	status, reply = http.StatusNotFound, "no identity"
	_, err = run(named...)
	require.ErrorContains(t, err, "404")
}
