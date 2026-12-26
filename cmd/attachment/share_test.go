// SPDX-License-Identifier: Apache-2.0
package attachment

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func TestShareCommands(t *testing.T) {
	const id = "att_0123456789abcdef0123456789abcdef"
	const link = `"token":"tok","url":"https://fort.example/s/tok","expires_at":"2027-01-01T00:00:00Z","created_at":"2026-12-24T00:00:00Z"`
	var got string
	status, reply := 0, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		require.Equal(t, "Bearer tok", r.Header.Get("Authorization"))
		got = r.Method + " " + r.URL.Path + " " + string(body)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(srv.Close)
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", nil) })
	run := func(code int, body string, args ...string) (string, error) {
		got, status, reply = "", code, body
		cmd := NewAttachmentCmd()
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetArgs(append(args, "--token", "tok"))
		err := cmd.Execute()
		return out.String(), err
	}
	path := "/api/v1/attachments/" + id + "/share"

	out, err := run(201, "{"+link+"}", "share", id)
	require.NoError(t, err)
	require.Equal(t, "POST "+path+` {"replace":false,"ttl_seconds":86400}`, got)
	require.Equal(t, "https://fort.example/s/tok\nexpires 2027-01-01T00:00:00Z\n", out)

	_, err = run(201, "{"+link+"}", "share", id, "--ttl", "90d", "--replace")
	require.NoError(t, err)
	require.Contains(t, got, `{"replace":true,"ttl_seconds":7776000}`)

	_, err = run(409, `{"error":"exists","active":true,`+link+"}", "share", id)
	require.ErrorContains(t, err, "already exists: https://fort.example/s/tok")
	require.ErrorContains(t, err, "--replace")

	for _, ttl := range []string{"4m", "91d", "-1d", "99999999999999d", "soon", "d"} {
		_, err = run(201, "{}", "share", id, "--ttl="+ttl)
		require.ErrorContains(t, err, "--ttl", ttl)
		require.Empty(t, got, "nothing is sent")
	}
	_, err = run(403, "permission denied: share_media\n", "share", id)
	require.ErrorContains(t, err, "permission denied: share_media")

	out, err = run(200, `{"active":true,"can_share":false,`+link+"}", "share-get", id)
	require.NoError(t, err)
	require.Equal(t, "GET "+path+" ", got)
	require.Contains(t, out, "https://fort.example/s/tok")
	_, err = run(200, `{"active":false,"can_share":true}`, "share-get", id)
	require.ErrorContains(t, err, "no active public link")
	out, err = run(200, `{"active":false,"can_share":true}`, "share-get", id, "--format", "json")
	require.NoError(t, err)
	require.JSONEq(t, `{"active":false}`, out)

	const noURL = `{"active":true,"can_share":true,"token":"tok","expires_at":"2027-01-01T00:00:00Z","created_at":"2026-12-24T00:00:00Z"}`
	_, err = run(200, noURL, "share-get", id)
	require.ErrorContains(t, err, "public_share_url")
	out, err = run(200, noURL, "share-get", id, "--format", "json")
	require.NoError(t, err)
	require.JSONEq(t, `{"active":true,"token":"tok","expires_at":"2027-01-01T00:00:00Z","created_at":"2026-12-24T00:00:00Z"}`, out)

	out, err = run(204, "", "share-revoke", id)
	require.NoError(t, err)
	require.Equal(t, "DELETE "+path+" ", got)
	require.Contains(t, out, id)
	_, err = run(404, "no active public link\n", "share-revoke", id)
	require.ErrorContains(t, err, "no active public link")
	_, err = run(204, "", "share-revoke", "nope")
	require.ErrorContains(t, err, "invalid attachment id")
}
