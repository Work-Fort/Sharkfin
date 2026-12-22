// SPDX-License-Identifier: Apache-2.0
package channel

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := NewChannelCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestVisibilityCommand(t *testing.T) {
	var method, path, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		method, path, body = r.Method, r.URL.Path, string(raw)
		_, _ = w.Write([]byte(`{"id":1,"uuid":"u","name":"design","public":` + map[bool]string{true: "true", false: "false"}[strings.Contains(body, "true")] + `}`))
	}))
	defer srv.Close()
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", nil) })
	t.Setenv("SHARKFIN_TOKEN", "test-token")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Chdir(t.TempDir())

	for word, want := range map[string]string{"public": `{"public":true}`, "private": `{"public":false}`} {
		out, err := run(t, "visibility", "#design", word)
		if err != nil {
			t.Fatal(err)
		}
		if method != http.MethodPatch || path != "/api/v1/channels/design" || body != want {
			t.Fatalf("request = %s %s %s, want %s", method, path, body, want)
		}
		if out != "#design is now "+word+"\n" {
			t.Fatalf("output = %q", out)
		}
	}

	method = ""
	if _, err := run(t, "visibility", "design", "secret"); err == nil || method != "" {
		t.Fatalf("invalid visibility: err=%v, request=%q", err, method)
	}
}

func TestTeamCommand(t *testing.T) {
	var method, path, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		method, path, body = r.Method, r.URL.Path, string(raw)
		_, _ = w.Write([]byte(`{"id":1,"uuid":"u","name":"design"}`))
	}))
	defer srv.Close()
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", nil) })
	t.Setenv("SHARKFIN_TOKEN", "test-token")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Chdir(t.TempDir())

	for arg, want := range map[string][2]string{
		"core": {`{"team":"core"}`, "#design is now grouped under core\n"},
		"none": {`{"team":""}`, "#design has no team\n"},
	} {
		out, err := run(t, "team", "#design", arg)
		if err != nil {
			t.Fatal(err)
		}
		if method != http.MethodPatch || path != "/api/v1/channels/design" || body != want[0] {
			t.Fatalf("request = %s %s %s, want %s", method, path, body, want[0])
		}
		if out != want[1] {
			t.Fatalf("output = %q", out)
		}
	}

	method = ""
	if _, err := run(t, "team", "design", " "); err == nil || method != "" {
		t.Fatalf("empty team: err=%v, request=%q", err, method)
	}
}
