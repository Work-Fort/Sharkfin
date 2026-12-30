// SPDX-License-Identifier: Apache-2.0
package policy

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

func TestSetupGrantsCommands(t *testing.T) {
	const op = "sharkfin:provisioning:channel_create"
	const rule = `{"service_principal":"service-flow","operation":"` + op + `","state":"SETUP_GRANT_RULE_STATE_SUSPENDED","suspension_reason":"SETUP_GRANT_SUSPENSION_REASON_EPOCH_CHANGED","active_grant_count":2}`
	var calls, bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		calls, bodies = append(calls, r.Method+" "+r.URL.RequestURI()), append(bodies, string(raw))
		answers := map[string]string{
			setupGrantsBase + "/rules":              `{"rules":[` + rule + `],"operations":["` + op + `"],"revision":"7"}`,
			setupGrantsBase + "/rules/enable":       `{"rules":[` + rule + `],"revision":"8"}`,
			setupGrantsBase + "/rules/disable":      `{"rules":[` + rule + `],"revision":"9"}`,
			setupGrantsBase + "/grants":             `{"grants":[{"service_principal":"service-flow","operation":"` + op + `","team_id":"t1","state":"SETUP_GRANT_STATE_ACTIVE"}]}`,
			setupGrantsBase + "/grants/revoke":      `{"grant":{"revoked_at":"2026-12-30T12:00:00Z"}}`,
			setupGrantsBase + "/grants/bulk-revoke": `{"revoked_count":3}`,
		}
		_, _ = io.WriteString(w, answers[r.URL.Path])
	}))
	defer srv.Close()
	credentials := filepath.Join(t.TempDir(), "credentials")
	require.NoError(t, os.WriteFile(credentials, []byte("not-a-real-token\n"), 0o600))
	old := viper.Get("daemon")
	viper.Set("daemon", srv.URL)
	defer viper.Set("daemon", old)
	run := func(args ...string) (string, error) {
		calls, bodies = nil, nil
		cmd := NewPolicyCmd()
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(append(append([]string{"setup-grants"}, args...), "--credentials-file", credentials))
		err := cmd.Execute()
		return out.String(), err
	}

	out, err := run("rules")
	require.NoError(t, err)
	require.Contains(t, out, "suspended (epoch_changed)")
	require.Contains(t, out, "Revision 7")

	_, err = run("enable", "service-flow", op)
	require.NoError(t, err)
	require.Equal(t, []string{"GET " + setupGrantsBase + "/rules", "POST " + setupGrantsBase + "/rules/enable"}, calls)
	require.Contains(t, bodies[1], `"base_revision":"7"`)
	require.Contains(t, bodies[1], `"idempotency_key":"`)
	_, err = run("enable", "service-flow", op, "--base-revision", "0", "--idempotency-key", "k")
	require.NoError(t, err)
	require.JSONEq(t, `{"idempotency_key":"k","service_principal":"service-flow","operations":["`+op+`"],"base_revision":"0"}`, bodies[0])
	_, err = run("enable", "service-flow", op, "--idempotency-key", "k")
	require.ErrorContains(t, err, "--base-revision")

	_, err = run("disable", "service-flow", op, "--idempotency-key", "k", "--note", "n")
	require.NoError(t, err)
	require.JSONEq(t, `{"idempotency_key":"k","service_principal":"service-flow","operations":["`+op+`"],"note":"n"}`, bodies[0])

	out, err = run("grants", "--team", "t1", "--include-revoked")
	require.NoError(t, err)
	require.Equal(t, []string{"GET " + setupGrantsBase + "/grants?include_revoked=true&team_id=t1"}, calls)
	require.Regexp(t, `t1\s+active`, out)

	_, err = run("revoke", "service-flow", op, "t1")
	require.NoError(t, err)
	require.JSONEq(t, `{"service_principal":"service-flow","operation":"`+op+`","team_id":"t1"}`, bodies[0])
	_, err = run("bulk-revoke", "service-flow", op)
	require.ErrorContains(t, err, "--all-teams")
	require.Empty(t, calls)
	out, err = run("bulk-revoke", "service-flow", op, "--all-teams")
	require.NoError(t, err)
	require.Contains(t, out, "Revoked 3 grants")
}
