// SPDX-License-Identifier: Apache-2.0
package webhook

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

const (
	hookA = `{"id":"a1","url":"https://a.example/h?x=1&y=2","active":true,"format":"proto"}`
	hookB = `{"id":"b2","url":"https://b.example/h","active":true,"format":"legacy"}`
)

// setup serves h and returns a function that runs the command.
func setup(t *testing.T, h http.HandlerFunc) func(args ...string) (string, error) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("Authorization = %q", got)
		}
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", nil) })
	t.Setenv("SHARKFIN_TOKEN", "test-token")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	return func(args ...string) (string, error) {
		cmd := NewWebhookCmd()
		cmd.SilenceUsage, cmd.SilenceErrors = true, true // as the root command does
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(args)
		err := cmd.Execute()
		return out.String(), err
	}
}

func TestWebhookList(t *testing.T) {
	body := "[" + hookA + "," + hookB + "]"
	run := setup(t, func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "GET /api/v1/webhooks", r.Method+" "+r.URL.Path)
		_, _ = io.WriteString(w, body)
	})
	out, err := run("list")
	require.NoError(t, err)
	require.Equal(t, "ID  FORMAT  URL\na1  proto   https://a.example/h?x=1&y=2\nb2  legacy  https://b.example/h\n", out)

	out, err = run("list", "--json")
	require.NoError(t, err)
	require.Equal(t, body+"\n", out)

	body = "[]"
	out, err = run("list")
	require.NoError(t, err)
	require.Equal(t, "No webhooks.\n", out)
	out, err = run("list", "--json")
	require.NoError(t, err)
	require.Equal(t, "[]\n", out)
}

func TestWebhookCreateAndUpdate(t *testing.T) {
	var asked []string
	run := setup(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked = append(asked, r.Method+" "+r.URL.Path+" "+string(body))
		_, _ = io.WriteString(w, hookB)
	})
	for _, tc := range []struct {
		args []string
		want string
		out  string
	}{
		{[]string{"create", "https://b.example/h"}, `POST /api/v1/webhooks {"url":"https://b.example/h"}`, "Added webhook b2 (legacy) for https://b.example/h\n"},
		{[]string{"create", "http://b.example/h", "--format", "proto"}, `POST /api/v1/webhooks {"url":"http://b.example/h","format":"proto"}`, "Added webhook b2 (legacy) for https://b.example/h\n"},
		{[]string{"create", "https://b.example/h", "--json"}, `POST /api/v1/webhooks {"url":"https://b.example/h"}`, hookB + "\n"},
		{[]string{"update", "b2", "--format", "legacy"}, `PATCH /api/v1/webhooks/b2 {"format":"legacy"}`, "Updated webhook b2 (legacy) for https://b.example/h\n"},
	} {
		asked = nil
		out, err := run(tc.args...)
		require.NoError(t, err, tc.args)
		require.Equal(t, []string{tc.want}, asked)
		require.Equal(t, tc.out, out)
	}

	asked = nil
	for _, args := range [][]string{
		{"create"}, {"create", "example.com/h"}, {"create", "ftp://example.com"}, {"create", "https://"},
		{"create", "https://b.example", "--format", "xml"}, {"create", "https://b.example", "--format", ""},
		{"update", "b2"}, {"update", "b2", "--format", "xml"}, {"update", " ", "--format", "proto"},
	} {
		_, err := run(args...)
		require.Error(t, err, args)
	}
	require.Empty(t, asked, "invalid input must not reach the daemon")
}

func TestWebhookDelete(t *testing.T) {
	var deleted []string
	run := setup(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			deleted = append(deleted, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = io.WriteString(w, "["+hookA+"]")
	})
	out, err := run("delete", "a1")
	require.NoError(t, err)
	require.Equal(t, "Deleted webhook a1 for https://a.example/h?x=1&y=2\n", out)
	require.Equal(t, []string{"/api/v1/webhooks/a1"}, deleted)

	deleted = nil
	for _, id := range []string{"b2", " "} {
		_, err = run("delete", id)
		require.Error(t, err)
	}
	require.Empty(t, deleted, "an unknown ID must not look deleted")
}

func TestWebhookForbidden(t *testing.T) {
	run := setup(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "forbidden: outside users", http.StatusForbidden)
	})
	for _, args := range [][]string{{"list"}, {"create", "https://b.example"}, {"update", "x", "--format", "proto"}, {"delete", "x"}} {
		out, err := run(args...)
		require.ErrorContains(t, err, "forbidden: outside users", args)
		require.Empty(t, out)
	}
}
