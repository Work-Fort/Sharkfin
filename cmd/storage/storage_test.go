// SPDX-License-Identifier: Apache-2.0
package storage

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

const channelID = "11111111-1111-4111-8111-111111111111"

func TestStorageCommands(t *testing.T) {
	var method, uri, body, answer string
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/channels/builds" {
			_, _ = io.WriteString(w, `{"id":1,"uuid":"`+channelID+`","name":"builds"}`)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		method, uri, body = r.Method, r.URL.RequestURI(), string(raw)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	defer srv.Close()
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", nil) })
	t.Setenv("SHARKFIN_TOKEN", "test-token")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	run := func(args ...string) (string, error) {
		method, uri, body = "", "", ""
		cmd := NewStorageCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(args)
		err := cmd.Execute()
		return out.String(), err
	}

	answer = `{"channels":[{"channel_uuid":"` + channelID + `","channel":"builds","channel_type":"channel","attachment_count":"2","live_bytes":"3072",
		"media_kinds":[{"media_kind":"ATTACHMENT_MEDIA_KIND_ARCHIVE","attachment_count":"2","live_bytes":"3072"}]}],"next_page_token":"next"}`
	out, err := run("attachments", "--channel", "#builds", "--kind", "archive,video")
	require.NoError(t, err)
	require.Equal(t, "/api/v1/storage/attachments?channel_uuid="+channelID+"&media_kinds=ATTACHMENT_MEDIA_KIND_ARCHIVE&media_kinds=ATTACHMENT_MEDIA_KIND_VIDEO", uri)
	require.Contains(t, out, "#builds  3KB  2 attachments  archive 3KB (2)")
	require.Contains(t, out, "--page-token next")

	answer = `{"scope":{"kind":"ATTACHMENT_STORAGE_SCOPE_KIND_FORT"},"matching_count":"3","excluded_count":"1","preview_token":"tok","expires_at":"2026-12-29T07:00:00Z"}`
	out, err = run("prune", "preview", "--fort", "--min-size", "10MB", "--older-than", "2026-01-31T00:00:00Z")
	require.NoError(t, err)
	require.JSONEq(t, `{"scope":{"kind":"ATTACHMENT_STORAGE_SCOPE_KIND_FORT"},"filter":{"older_than":"2026-01-31T00:00:00Z","min_size_bytes":"10485760"}}`, body)
	require.Contains(t, out, "Would remove 3 attachments")
	require.Contains(t, out, "execute tok --confirm")
	require.NotContains(t, out, "Could free", "no estimate was sent")

	for _, args := range [][]string{
		{"prune", "preview"}, // no scope is never the Fort
		{"prune", "preview", "--fort", "--channel", "builds"},
		{"prune", "preview", "--fort=false"},
		{"prune", "preview", "--channel", ""},
		{"prune", "preview", "--fort", "--kind", "films"},
		{"prune", "execute", "tok"},
		{"retention", "get"},
		{"retention", "set", "ttl", "--fort", "--ttl", "30d"},
		{"retention", "set", "ttl", "--fort", "--expected-revision", "0"},
		{"retention", "set", "inherit", "--channel", "builds", "--expected-revision", "0"},
	} {
		_, err := run(args...)
		require.Error(t, err, args)
		require.Empty(t, method, args)
	}

	answer = `{"removed_count":"3","removed_at":"2026-12-29T06:00:00Z"}`
	out, err = run("prune", "execute", "tok", "--confirm", "--idempotency-key", "k1")
	require.NoError(t, err)
	require.JSONEq(t, `{"preview_token":"tok","confirm":true,"idempotency_key":"k1"}`, body)
	require.Contains(t, out, "Removed 3 attachments")

	answer = `{"policy":{"mode":"ATTACHMENT_RETENTION_MODE_TTL","ttl_seconds":"2592000","revision":"1"},"effective":{"mode":"ATTACHMENT_RETENTION_MODE_TTL","ttl_seconds":"2592000"},
		"fort_policy":{"mode":"ATTACHMENT_RETENTION_MODE_DISABLED","revision":"0"}}`
	out, err = run("retention", "set", "ttl", "--channel", "builds", "--ttl", "30d", "--expected-revision", "0")
	require.NoError(t, err)
	require.Equal(t, http.MethodPut, method)
	require.JSONEq(t, `{"scope":{"kind":"ATTACHMENT_STORAGE_SCOPE_KIND_CHANNEL","channel_uuid":"`+channelID+`"},"mode":"ATTACHMENT_RETENTION_MODE_TTL","ttl_seconds":"2592000","expected_revision":"0"}`, body)
	require.Contains(t, out, "Policy: remove after 30d (revision 1)")
	require.Contains(t, out, "Fort policy: disabled (revision 0)")
	_, err = run("retention", "get", "--channel", channelID)
	require.NoError(t, err)
	require.Equal(t, "/api/v1/admin/storage/retention?channel_uuid="+channelID+"&scope_kind=ATTACHMENT_STORAGE_SCOPE_KIND_CHANNEL", uri)

	status, answer = http.StatusConflict, `{"code":"ATTACHMENT_STORAGE_ERROR_CODE_PREVIEW_STALE","message":"make a new one"}`
	_, err = run("prune", "execute", "tok", "--confirm", "--idempotency-key", "k1")
	require.EqualError(t, err, "PREVIEW_STALE: make a new one (idempotency key k1)")
}

func TestParse(t *testing.T) {
	d, err := parseAge("90d")
	require.NoError(t, err)
	require.Equal(t, 90*24*time.Hour, d)
	for _, bad := range []string{"", "0d", "-1d", "d", "-5h", "99999999999d"} {
		_, err := parseAge(bad)
		require.Error(t, err, bad)
	}
	for raw, want := range map[string]int64{"5": 5, "5B": 5, "2KB": 2048, "1gb": 1 << 30} {
		n, err := parseSize(raw)
		require.NoError(t, err)
		require.Equal(t, want, n)
	}
	_, err = parseSize("-1MB")
	require.Error(t, err)
}
