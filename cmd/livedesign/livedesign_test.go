// SPDX-License-Identifier: Apache-2.0
package livedesign

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func TestLiveDesignCommands(t *testing.T) {
	const (
		file    = `{"id":"ld_1","channel_id":"uuid-1","channel":"design","owner":"cad-dev","title":"Bracket","kind":"artifact","status":"live","revision":"2","attachment_id":"att_new"}`
		preview = `{"id":"ld_2","channel_id":"uuid-1","channel":"design","owner":"cad-dev","title":"Site","kind":"web_preview","status":"ended","revision":"1","preview_ref":"pvw_1"}`
		line    = "ld_1  live  #design  r2  artifact  @cad-dev  \"Bracket\"  att_new\n"
	)
	var asked []string
	empty := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/media/config" {
			_, _ = io.WriteString(w, `{"enabled":true}`)
			return
		}
		body, _ := io.ReadAll(r.Body)
		asked = append(asked, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(body)))
		switch {
		case strings.HasSuffix(r.URL.Path, "/attachments"):
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"attachment":{"id":"att_new"}}`)
		case strings.HasSuffix(r.URL.Path, "/live-designs") && r.Method == http.MethodGet && empty:
			_, _ = io.WriteString(w, `{}`)
		case strings.HasSuffix(r.URL.Path, "/live-designs") && r.Method == http.MethodGet:
			_, _ = io.WriteString(w, `{"sessions":[`+file+`,`+preview+`]}`)
		case strings.Contains(r.URL.Path, "ld_gone"):
			http.Error(w, "live design has ended", http.StatusConflict)
		default:
			_, _ = io.WriteString(w, file)
		}
	}))
	defer srv.Close()
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", nil) })
	t.Setenv("SHARKFIN_TOKEN", "test-token")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	t.Chdir(dir)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a b.png"), []byte("PIXELS"), 0o600))

	run := func(args ...string) (string, error) {
		asked = nil
		cmd := NewLiveDesignCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(args)
		err := cmd.Execute()
		return out.String(), err
	}

	const upload = " /attachments?filename=a+b.png PIXELS"
	for _, tc := range []struct {
		args []string
		want []string // requests; JSON bodies are compared as JSON
	}{
		{[]string{"start", "#design", "--title", "Bracket", "--file", "a b.png", "--message", "Look"}, []string{
			"POST /api/v1/channels/design" + strings.TrimSpace(upload),
			`POST /api/v1/live-designs {"channel":"design","title":"Bracket","kind":"artifact","attachment_id":"att_new","message_body":"Look"}`,
		}},
		{[]string{"start", "design", "--title", "Site", "--kind", "web_preview", "--preview-ref", "pvw_1"}, []string{
			`POST /api/v1/live-designs {"channel":"design","title":"Site","kind":"web_preview","preview_ref":"pvw_1"}`,
		}},
		// The file goes to the channel of the design.
		{[]string{"update", "ld_1", "--file", "a b.png", "--revision", "7"}, []string{
			"GET /api/v1/live-designs/ld_1",
			"POST /api/v1/channels/uuid-1" + strings.TrimSpace(upload),
			`PATCH /api/v1/live-designs/ld_1 {"revision":"7","attachment_id":"att_new"}`,
		}},
		{[]string{"update", "ld_1", "--attachment", "att_9", "--title", "Better"}, []string{
			`PATCH /api/v1/live-designs/ld_1 {"title":"Better","attachment_id":"att_9"}`,
		}},
		{[]string{"end", "ld_1"}, []string{`POST /api/v1/live-designs/ld_1/end {}`}},
		{[]string{"end", "ld_1", "--attachment", "att_9"}, []string{`POST /api/v1/live-designs/ld_1/end {"ended_snapshot_attachment_id":"att_9"}`}},
		{[]string{"get", "ld_1"}, []string{"GET /api/v1/live-designs/ld_1"}},
	} {
		out, err := run(tc.args...)
		require.NoError(t, err, "%v", tc.args)
		require.Equal(t, line, out, "%v", tc.args)
		require.Len(t, asked, len(tc.want), "%v: %v", tc.args, asked)
		for i, want := range tc.want {
			wantHead, wantBody, isJSON := strings.Cut(want, " {")
			gotHead, gotBody, _ := strings.Cut(asked[i], " {")
			require.Equal(t, wantHead, gotHead, "%v", tc.args)
			if isJSON {
				require.JSONEq(t, "{"+wantBody, "{"+gotBody, "%v", tc.args)
			}
		}
	}

	out, err := run("list", "#design")
	require.NoError(t, err)
	require.Equal(t, []string{"GET /api/v1/channels/design/live-designs"}, asked)
	require.Equal(t, line+"ld_2  ended  #design  r1  web_preview  @cad-dev  \"Site\"  pvw_1\n", out)
	out, err = run("get", "ld_1", "--json")
	require.NoError(t, err)
	require.JSONEq(t, file, out)
	empty = true
	out, err = run("list", "design")
	require.NoError(t, err)
	require.Equal(t, "No live designs.\n", out)
	out, err = run("list", "design", "--json")
	require.NoError(t, err)
	require.JSONEq(t, `{"sessions":[]}`, out)

	// Mistakes that need no request, so nothing is uploaded for them.
	for _, args := range [][]string{
		{"start", "design", "--file", "a b.png"},
		{"start", "design", "--title", "x"},
		{"start", "design", "--title", "x", "--file", "a b.png", "--attachment", "att_9"},
		{"start", "design", "--title", "x", "--kind", "cad_live", "--file", "a b.png"},
		{"start", "design", "--title", "x", "--file", "missing.png"},
	} {
		_, err := run(args...)
		require.Error(t, err, "%v", args)
		require.Empty(t, asked, "%v", args)
	}
	_, err = run("end", "ld_gone")
	require.ErrorContains(t, err, "live design has ended")
}
