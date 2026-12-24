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

func TestManageCommands(t *testing.T) {
	var got, reply string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got = r.Method + " " + r.URL.Path + " " + string(raw)
		_, _ = w.Write([]byte(reply))
	}))
	defer srv.Close()
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", nil) })
	t.Setenv("SHARKFIN_TOKEN", "test-token")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Chdir(t.TempDir())

	for _, tc := range []struct {
		args               []string
		reply, want, print string
	}{
		{[]string{"move", "#show-writers", "#show"}, `{"name":"show-writers","parent_name":"show"}`,
			`PATCH /api/v1/channels/show-writers {"parent":"show"}`, "#show-writers is now a sub-channel of #show\n"},
		{[]string{"move", "show-writers", "none"}, `{"name":"show-writers"}`,
			`PATCH /api/v1/channels/show-writers {"parent":""}`, "#show-writers is now a top-level channel\n"},
		{[]string{"rename", "show", "studio"}, `{"old_name":"show","new_name":"studio","sub_channels":[{"old_name":"show-a","new_name":"studio-a"}]}`,
			`PATCH /api/v1/channels/show {"name":"studio"}`, "#show is now #studio\n#show-a is now #studio-a\n"},
		{[]string{"archive", "old"}, `{"name":"old","archived":true}`, `POST /api/v1/channels/old/archive `, "#old is now archived\n"},
		{[]string{"unarchive", "old"}, `{"name":"old","archived":false}`, `POST /api/v1/channels/old/unarchive `, "#old is now active again\n"},
	} {
		reply = tc.reply
		out, err := run(t, tc.args...)
		if err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}
		if got != tc.want || out != tc.print {
			t.Fatalf("%v: request %q, output %q; want %q, %q", tc.args, got, out, tc.want, tc.print)
		}
	}

	got = ""
	if _, err := run(t, "move", "show-writers", ""); err == nil || got != "" {
		t.Fatalf("empty parent: err=%v, request=%q", err, got)
	}
}

func TestDisplayNameCommands(t *testing.T) {
	var method, path, body, reply string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		method, path, body = r.Method, r.URL.Path, string(raw)
		_, _ = w.Write([]byte(reply))
	}))
	defer srv.Close()
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", nil) })
	t.Setenv("SHARKFIN_TOKEN", "test-token")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Chdir(t.TempDir())

	for _, tc := range []struct {
		args                            []string
		reply, method, path, body, want string
	}{
		{[]string{"create", "#tangledcubed", "--display-name", "Tangled³"}, `{"name":"tangledcubed"}`,
			"POST", "/api/v1/channels", `{"display_name":"Tangled³","name":"tangledcubed","public":true}`, "created #tangledcubed\n"},
		{[]string{"create", "secret", "--private"}, `{"name":"secret"}`,
			"POST", "/api/v1/channels", `{"name":"secret","public":false}`, "created #secret\n"},
		{[]string{"create", "editor", "--parent", "#show"}, `{"name":"show-editor","parent_name":"show"}`,
			"POST", "/api/v1/channels", `{"name":"editor","parent":"show"}`, "created #show-editor under #show\n"},
		{[]string{"rename", "tangledcubed", "--display-name", "Tangled³"}, `{"name":"tangledcubed","display_name":"Tangled³"}`,
			"PATCH", "/api/v1/channels/tangledcubed", `{"display_name":"Tangled³"}`, "#tangledcubed now shows as Tangled³\n"},
		{[]string{"rename", "tangledcubed", "--display-name", ""}, `{"name":"tangledcubed","display_name":""}`,
			"PATCH", "/api/v1/channels/tangledcubed", `{"display_name":""}`, "#tangledcubed has no display name\n"},
	} {
		reply = tc.reply
		out, err := run(t, tc.args...)
		if err != nil {
			t.Fatal(err)
		}
		if method != tc.method || path != tc.path || body != tc.body {
			t.Fatalf("%v: request = %s %s %s", tc.args, method, path, body)
		}
		if out != tc.want {
			t.Fatalf("%v: output = %q", tc.args, out)
		}
	}

	method = ""
	for _, args := range [][]string{{"rename", "ops"}, {"rename", "ops", "new", "--display-name", "New"}} {
		if _, err := run(t, args...); err == nil || method != "" {
			t.Fatalf("%v: err=%v, request=%q", args, err, method)
		}
	}
}
