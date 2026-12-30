// SPDX-License-Identifier: Apache-2.0
package apikey

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

const secret = "sfk_test-secret"

const session = `{"auth_method":"jwt","identity":{"username":"alice"}}`

// setup serves h, and alice's session, and returns a function that runs the command.
func setup(t *testing.T, h http.HandlerFunc) func(args ...string) (stdout, stderr string, err error) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/auth/session" {
			_, _ = io.WriteString(w, session)
			return
		}
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", nil) })
	t.Setenv("SHARKFIN_TOKEN", "test-token")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	return func(args ...string) (string, string, error) {
		cmd := NewAPIKeyCmd()
		cmd.SilenceUsage, cmd.SilenceErrors = true, true // as the root command does
		var out, errOut bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&errOut)
		cmd.SetArgs(args)
		err := cmd.Execute()
		return out.String(), errOut.String(), err
	}
}

func TestAPIKeyList(t *testing.T) {
	const keys = `[{"id":"1","name":"a\nb","principal":"alice","key_prefix":"sfk_aa","scopes":["agent-build","ops"],"created_at":"2026-01-01T00:00:00Z"},` +
		`{"id":"2","name":"old","principal":"alice","key_prefix":"sfk_bb","scopes":null,"expires_at":"2026-01-02T00:00:00Z","created_at":"2026-01-01T00:00:00Z"},` +
		`{"id":"3","name":"gone","principal":"alice","key_prefix":"sfk_cc","scopes":["x"],"revoked_at":"2026-01-02T00:00:00Z","last_used_at":"2026-01-01T09:00:00Z","created_at":"2026-01-01T00:00:00Z"}]`
	var asked string
	run := setup(t, func(w http.ResponseWriter, r *http.Request) {
		asked = r.Method + " " + r.URL.RequestURI()
		_, _ = io.WriteString(w, keys)
	})
	out, _, err := run("list")
	require.NoError(t, err)
	require.Equal(t, "GET /api/v1/api-keys?principal=alice", asked)
	require.Regexp(t, `(?m)^1 +a b +alice +sfk_aa +agent-build,ops +active +never +never$`, out)
	require.Regexp(t, `(?m)^2 +old +.* expired +2026-01-02T00:00:00Z +never$`, out)
	require.Regexp(t, `(?m)^3 +gone +.* revoked +never +2026-01-01T09:00:00Z$`, out)

	out, _, err = run("list", "--all", "--json")
	require.NoError(t, err)
	require.Equal(t, "GET /api/v1/api-keys", asked)
	require.Equal(t, keys+"\n", out)

	_, _, err = run("list", "--principal", "@bob")
	require.NoError(t, err)
	require.Equal(t, "GET /api/v1/api-keys?principal=bob", asked)

	_, _, err = run("list", "--principal", "bob", "--all")
	require.Error(t, err)
	_, _, err = run("list", "--principal", "")
	require.Error(t, err, "an empty principal would list everyone's keys")
}

func TestAPIKeyCreate(t *testing.T) {
	var req map[string]any
	answer := `{"id":"7","name":"ci","principal":"alice","key_prefix":"sfk_te","scopes":["agent-build"],"created_at":"2026-01-01T00:00:00Z","key":"` + secret + `"}`
	run := setup(t, func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "POST /api/v1/api-keys", r.Method+" "+r.URL.Path)
		req = nil
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, answer)
	})

	before := time.Now()
	out, errOut, err := run("create", "ci")
	require.NoError(t, err)
	require.Equal(t, secret+"\n", out, "standard output has the secret alone")
	require.NotContains(t, errOut, secret)
	require.Contains(t, errOut, "@alice")
	expires, err := time.Parse(time.RFC3339, req["expires_at"].(string))
	require.NoError(t, err)
	require.WithinDuration(t, before.AddDate(0, 0, 90), expires, time.Minute)
	delete(req, "expires_at")
	require.Equal(t, map[string]any{"name": "ci", "principal": "alice", "scopes": []any{"agent-build"}}, req)

	out, _, err = run("create", "ci", "--principal", "@bot", "--scope", "a,b", "--scope", "c", "--expires", "never", "--json")
	require.NoError(t, err)
	require.Equal(t, answer+"\n", out)
	require.Equal(t, map[string]any{"name": "ci", "principal": "bot", "scopes": []any{"a", "b", "c"}}, req)

	req = nil
	for _, args := range [][]string{{"create"}, {"create", " "}, {"create", "ci", "--expires", "soon"}, {"create", "ci", "--principal", " "}} {
		_, _, err = run(args...)
		require.Error(t, err, args)
	}
	require.Nil(t, req, "invalid input must not create a key")

	answer = `{"key":"` + secret + `"`
	out, errOut, err = run("create", "ci")
	require.Error(t, err)
	require.NotContains(t, out+errOut+err.Error(), secret, "a broken answer must not leak the secret")
}

func TestParseExpiry(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for in, want := range map[string]time.Time{
		"30d":                  now.AddDate(0, 0, 30),
		"12h":                  now.Add(12 * time.Hour),
		"2026-02-01T00:00:00Z": now.AddDate(0, 1, 0),
	} {
		got, err := parseExpiry(in, now)
		require.NoError(t, err, in)
		require.Equal(t, want, got.AsTime(), in)
	}
	got, err := parseExpiry("never", now)
	require.NoError(t, err)
	require.Nil(t, got)
	for _, in := range []string{"", "0", "0d", "-1d", "-5h", "d", "99999999d", "30", "2025-01-01T00:00:00Z"} {
		_, err := parseExpiry(in, now)
		require.Error(t, err, in)
	}
}

func TestAPIKeyRevokeAndRefusals(t *testing.T) {
	var asked string
	status := http.StatusNoContent
	run := setup(t, func(w http.ResponseWriter, r *http.Request) {
		asked = r.Method + " " + r.URL.Path
		if status != http.StatusNoContent {
			http.Error(w, "permission denied: manage_roles", status)
			return
		}
		w.WriteHeader(status)
	})
	out, _, err := run("revoke", "7")
	require.NoError(t, err)
	require.Equal(t, "DELETE /api/v1/api-keys/7", asked)
	require.Equal(t, "Revoked API key 7\n", out)

	status = http.StatusForbidden
	for _, args := range [][]string{{"list"}, {"create", "ci"}, {"revoke", "7"}} {
		out, _, err := run(args...)
		require.ErrorContains(t, err, "permission denied: manage_roles", args)
		require.Empty(t, out)
	}
	_, _, err = run("revoke", "")
	require.ErrorContains(t, err, "key ID is required")
}
