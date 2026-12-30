// SPDX-License-Identifier: Apache-2.0
package emoji

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

const (
	wave     = `{"id":"cm_1","kind":"CUSTOM_MEDIA_KIND_EMOJI","scope":"CUSTOM_MEDIA_SCOPE_FORT","name":"wave","alt_text":"Waving hand","width":16,"height":16,"bytes":"120"}`
	shipIt   = `{"id":"cm_2","kind":"CUSTOM_MEDIA_KIND_STICKER","scope":"CUSTOM_MEDIA_SCOPE_FORT","name":"ship-it","alt_text":"Ship it","width":320,"height":200}`
	teamWave = `{"id":"cm_3","kind":"CUSTOM_MEDIA_KIND_EMOJI","scope":"CUSTOM_MEDIA_SCOPE_TEAM","team_id":"tm_1","name":"wave","alt_text":"Team wave","width":16,"height":16}`
	waving   = `{"id":"cm_4","kind":"CUSTOM_MEDIA_KIND_EMOJI","scope":"CUSTOM_MEDIA_SCOPE_FORT","name":"waving","alt_text":"wave","width":16,"height":16}`

	denied = `{"code":"CUSTOM_MEDIA_ERROR_CODE_PERMISSION_DENIED","message":"permission denied: sharkfin:emoji:manage"}`
)

// serve answers with handle and returns how to run a command against it.
func serve(t *testing.T, handle http.HandlerFunc) func(args ...string) (string, error) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		handle(w, r)
	}))
	t.Cleanup(srv.Close)
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", nil) })
	t.Setenv("SHARKFIN_TOKEN", "test-token")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	return func(args ...string) (string, error) {
		cmd := NewEmojiCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(args)
		err := cmd.Execute()
		return out.String(), err
	}
}

func TestEmojiList(t *testing.T) {
	var asked []string
	empty := false
	run := serve(t, func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.RequestURI())
		switch {
		case empty:
			_, _ = io.WriteString(w, `{}`)
		case r.URL.Query().Get("cursor") == "":
			_, _ = io.WriteString(w, `{"assets":[`+wave+`,`+teamWave+`],"next_cursor":"7"}`)
		default:
			_, _ = io.WriteString(w, `{"assets":[`+shipIt+`]}`)
		}
	})

	out, err := run("list")
	require.NoError(t, err)
	require.Equal(t, []string{"GET /api/v1/custom-media?limit=200", "GET /api/v1/custom-media?cursor=7&limit=200"}, asked)
	require.Equal(t, `NAME     KIND     SCOPE  SIZE     DESCRIPTION
wave     emoji    fort   16x16    Waving hand
wave     emoji    tm_1   16x16    Team wave
ship-it  sticker  fort   320x200  Ship it
`, out)

	out, err = run("list", "--json")
	require.NoError(t, err)
	require.JSONEq(t, `{"assets":[`+wave+`,`+teamWave+`,`+shipIt+`]}`, out)

	empty, asked = true, nil
	out, err = run("list", "--kind", "sticker", "--scope", "tm_1")
	require.NoError(t, err)
	require.Equal(t, "No custom emojis or stickers.\n", out)
	require.Equal(t, []string{"GET /api/v1/custom-media?kind=CUSTOM_MEDIA_KIND_STICKER&limit=200&scope=CUSTOM_MEDIA_SCOPE_TEAM&team_id=tm_1"}, asked)
	out, err = run("list", "--json")
	require.NoError(t, err)
	require.Equal(t, "{\"assets\":[]}\n", out)

	asked = nil
	_, err = run("list", "--kind", "gif")
	require.ErrorContains(t, err, `invalid --kind "gif"`)
	require.Empty(t, asked)
}

func TestEmojiUpload(t *testing.T) {
	var parts []string
	refuse := false
	run := serve(t, func(w http.ResponseWriter, r *http.Request) {
		parts = nil
		mr, err := r.MultipartReader()
		if err != nil || r.Method != http.MethodPost || r.URL.Path != mediaPath {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		for {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			v, _ := io.ReadAll(p)
			parts = append(parts, fmt.Sprintf("%s=%s%s", p.FormName(), v, p.Header.Get("Content-Type")))
		}
		if refuse {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, denied)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, shipIt)
	})
	file := filepath.Join(t.TempDir(), "a.webp")
	require.NoError(t, os.WriteFile(file, []byte("DATA:"), 0o600))

	// The file is the last part, and the name stands in for a missing description.
	out, err := run("upload", ":ship-it:", file)
	require.NoError(t, err)
	require.Equal(t, "Uploaded sticker :ship-it:\n", out)
	require.Equal(t, []string{"scope=CUSTOM_MEDIA_SCOPE_FORT", "kind=CUSTOM_MEDIA_KIND_EMOJI", "name=ship-it", "alt_text=ship-it", "file=DATA:image/webp"}, parts)

	_, err = run("upload", "ship-it", file, "--kind", "sticker", "--scope", "tm_1", "--alt", "Ship it")
	require.NoError(t, err)
	require.Equal(t, []string{"scope=CUSTOM_MEDIA_SCOPE_TEAM", "team_id=tm_1", "kind=CUSTOM_MEDIA_KIND_STICKER", "name=ship-it", "alt_text=Ship it", "file=DATA:image/webp"}, parts)

	refuse = true
	_, err = run("upload", "ship-it", file)
	require.EqualError(t, err, "PERMISSION_DENIED: permission denied: sharkfin:emoji:manage")

	parts = nil
	for _, args := range [][]string{
		{"ship-it"}, {"ship-it", file + ".missing"}, {"ship-it", file, "--kind", "gif"},
		{"ship-it", file, "--kind", ""}, {"ship-it", file, "--scope", "all"},
	} {
		_, err = run(append([]string{"upload"}, args...)...)
		require.Error(t, err, args)
		require.Empty(t, parts, args)
	}
}

func TestEmojiDelete(t *testing.T) {
	var deleted []string
	assets, refuse := wave+`,`+waving, false
	run := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"assets":[`+assets+`]}`)
			return
		}
		deleted = append(deleted, r.Method+" "+r.URL.Path)
		if refuse {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, denied)
			return
		}
		_, _ = io.WriteString(w, `{"id":"cm_1","retired":true}`)
	})

	// Only the exact name, though the server also finds "waving".
	out, err := run("delete", "wave")
	require.NoError(t, err)
	require.Equal(t, "Deleted emoji :wave:\n", out)
	require.Equal(t, []string{"DELETE /api/v1/custom-media/cm_1"}, deleted)

	refuse = true
	_, err = run("delete", ":wave:")
	require.EqualError(t, err, "PERMISSION_DENIED: permission denied: sharkfin:emoji:manage")

	deleted = nil
	_, err = run("delete", "wav")
	require.EqualError(t, err, `no custom emoji or sticker named "wav"`)
	_, err = run("delete", "wav", "--kind", "sticker")
	require.EqualError(t, err, `no custom sticker named "wav"`)
	assets = wave + `,` + teamWave
	_, err = run("delete", "wave")
	require.EqualError(t, err, `"wave" exists more than once; choose one with --scope: fort, tm_1`)
	_, err = run("delete", "::")
	require.Error(t, err)
	require.Empty(t, deleted)
}
