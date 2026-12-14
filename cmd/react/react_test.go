// SPDX-License-Identifier: Apache-2.0
package react

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func setupReactCreds(t *testing.T, serverURL string) {
	t.Helper()
	xdg := t.TempDir()
	t.Chdir(xdg)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("SHARKFIN_CREDENTIALS_FILE", "")
	t.Setenv("SHARKFIN_TOKEN_FILE", "")
	t.Setenv("SHARKFIN_TOKEN", "")
	viper.Set("daemon", serverURL)
	t.Cleanup(func() { viper.Set("daemon", "") })

	credFile := filepath.Join(xdg, "sharkfin", "credentials")
	require.NoError(t, os.MkdirAll(filepath.Dir(credFile), 0700))
	require.NoError(t, os.WriteFile(credFile, []byte("sf_sess_react\n"), 0600))
}

func TestReact_AddDefault_Explicit_Toggle_Remove_List(t *testing.T) {
	var gotMethod string
	var gotPath string
	var gotAuth string
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotBody = nil
		if r.Body != nil && r.ContentLength > 0 {
			require.NoError(t, json.NewDecoder(r.Body).Decode(&gotBody))
		}
		switch {
		case r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"message_id":42,"channel":"general","reactions":[{"emoji":"👍","count":2,"users":["alice","bob"]}]}`))
		case r.Method == http.MethodDelete:
			_, _ = w.Write([]byte(`{"message_id":42,"channel":"general","emoji":"👍","added":false,"changed":true,"reactions":[]}`))
		default:
			emoji, _ := gotBody["emoji"].(string)
			added := true
			if toggle, _ := gotBody["toggle"].(bool); toggle {
				added = false
			}
			b, _ := json.Marshal(map[string]any{
				"message_id": 42,
				"channel":    "general",
				"emoji":      emoji,
				"added":      added,
				"changed":    true,
			})
			_, _ = w.Write(b)
		}
	}))
	defer srv.Close()
	setupReactCreds(t, srv.URL)

	// Default emoji is 👍
	cmd := NewReactCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"42"})
	require.NoError(t, cmd.Execute())
	require.Equal(t, http.MethodPost, gotMethod)
	require.Equal(t, "/api/v1/messages/42/reactions", gotPath)
	require.Equal(t, "Bearer sf_sess_react", gotAuth)
	require.Equal(t, "👍", gotBody["emoji"])
	require.Equal(t, "reacted id=42 emoji=👍 action=added channel=general\n", out.String())

	// Explicit emoji + --toggle
	cmdToggle := NewReactCmd()
	var outToggle bytes.Buffer
	cmdToggle.SetOut(&outToggle)
	cmdToggle.SetArgs([]string{"42", "🚀", "--toggle"})
	require.NoError(t, cmdToggle.Execute())
	require.Equal(t, http.MethodPost, gotMethod)
	require.Equal(t, "🚀", gotBody["emoji"])
	require.Equal(t, true, gotBody["toggle"])
	require.Equal(t, "reacted id=42 emoji=🚀 action=removed channel=general\n", outToggle.String())

	// --remove hits DELETE
	cmdRm := NewReactCmd()
	var outRm bytes.Buffer
	cmdRm.SetOut(&outRm)
	cmdRm.SetArgs([]string{"42", "--remove"})
	require.NoError(t, cmdRm.Execute())
	require.Equal(t, http.MethodDelete, gotMethod)
	require.Equal(t, "/api/v1/messages/42/reactions/👍", gotPath)
	require.Equal(t, "reacted id=42 emoji=👍 action=removed channel=general\n", outRm.String())

	// --list + --format json
	cmdList := NewReactCmd()
	var outList bytes.Buffer
	cmdList.SetOut(&outList)
	cmdList.SetArgs([]string{"42", "--list"})
	require.NoError(t, cmdList.Execute())
	require.Equal(t, http.MethodGet, gotMethod)
	require.Contains(t, outList.String(), "id=42 👍 2 (alice, bob)")

	cmdJSON := NewReactCmd()
	var outJSON bytes.Buffer
	cmdJSON.SetOut(&outJSON)
	cmdJSON.SetArgs([]string{"42", "--list", "--format", "json"})
	require.NoError(t, cmdJSON.Execute())
	require.JSONEq(t, `{"message_id":42,"channel":"general","reactions":[{"emoji":"👍","count":2,"users":["alice","bob"]}]}`, outJSON.String())
}

func TestReact_ValidationErrors(t *testing.T) {
	setupReactCreds(t, "http://127.0.0.1:19999")

	cases := [][]string{
		{"0"},
		{"abc"},
		{"42", "--list", "--remove"},
		{"42", "--remove", "--toggle"},
		{"42", "👍", "--list"},
		{"42", "--format", "xml"},
		{"sharkfin#0"},
		{"sharkfin#x"},
		{"a#b#3"},
		{"-c", "sharkfin", "sharkfin#3"},
	}
	for _, args := range cases {
		cmd := NewReactCmd()
		cmd.SetArgs(args)
		require.Error(t, cmd.Execute(), "args=%v", args)
	}
}

func TestReact_ChannelSeqTargets(t *testing.T) {
	var gotMethod, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"message_id":900,"seq":42,"channel":"sharkfin","emoji":"👍","added":true,"changed":true,"reactions":[]}`))
	}))
	defer srv.Close()
	setupReactCreds(t, srv.URL)

	for _, args := range [][]string{
		{"sharkfin#42"},
		{"#sharkfin#42"},
		{"sharkfin/42"},
		{"-c", "sharkfin", "42"},
		{"--channel", "#sharkfin", "42"},
	} {
		cmd := NewReactCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetArgs(args)
		require.NoError(t, cmd.Execute(), "%v", args)
		require.Equal(t, http.MethodPost, gotMethod, "%v", args)
		require.Equal(t, "/api/v1/channels/sharkfin/messages/42/reactions", gotPath, "%v", args)
		require.Equal(t, "reacted #sharkfin#42 emoji=👍 action=added channel=sharkfin\n", out.String(), "%v", args)
	}

	cmd := NewReactCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"sharkfin#42", "--list"})
	require.NoError(t, cmd.Execute())
	require.Equal(t, http.MethodGet, gotMethod)
	require.Equal(t, "#sharkfin#42 (no reactions)\n", out.String())

	cmd = NewReactCmd()
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetArgs([]string{"sharkfin#42", "--remove"})
	require.NoError(t, cmd.Execute())
	require.Equal(t, http.MethodDelete, gotMethod)
	require.Equal(t, "/api/v1/channels/sharkfin/messages/42/reactions/👍", gotPath)
}
