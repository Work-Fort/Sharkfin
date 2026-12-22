// SPDX-License-Identifier: Apache-2.0
package send

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func TestSendFromCredentialsFileAndStdin(t *testing.T) {
	var gotAuth string
	var gotPath string
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		require.NoError(t, json.NewDecoder(r.Body).Decode(&gotBody))
		w.WriteHeader(http.StatusCreated)
		parts := strings.Split(strings.TrimSuffix(r.URL.Path, "/messages"), "/")
		ch := parts[len(parts)-1]
		if ch == "alerts" { // seq-aware server
			_, _ = w.Write([]byte(`{"id":42,"seq":5,"channel":"` + ch + `"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":42,"channel":"` + ch + `"}`))
	}))
	defer srv.Close()

	xdg := t.TempDir()
	t.Chdir(xdg)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("SHARKFIN_CREDENTIALS_FILE", "")
	t.Setenv("SHARKFIN_TOKEN_FILE", "")
	t.Setenv("SHARKFIN_TOKEN", "")
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", "") })

	credFile := filepath.Join(xdg, "sharkfin", "credentials")
	require.NoError(t, os.MkdirAll(filepath.Dir(credFile), 0700))
	require.NoError(t, os.WriteFile(credFile, []byte("sf_sess_sendtest\n"), 0600))

	// Positional message reads default XDG credentials file.
	cmd := NewSendCmd()
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetArgs([]string{"agent-infra-claude", "hello", "from", "agent"})
	require.NoError(t, cmd.Execute())

	require.Equal(t, "Bearer sf_sess_sendtest", gotAuth)
	require.Equal(t, "/api/v1/channels/agent-infra-claude/messages", gotPath)
	require.Equal(t, "hello from agent", gotBody["body"])
	require.Equal(t, "sent id=42 channel=agent-infra-claude\n", stdout.String())

	// Explicit --credentials-file + stdin body + --thread + --format json.
	customFile := filepath.Join(t.TempDir(), "custom.creds")
	require.NoError(t, os.WriteFile(customFile, []byte("sf_sess_custom\n"), 0600))

	cmd2 := NewSendCmd()
	var stdout2 bytes.Buffer
	cmd2.SetOut(&stdout2)
	cmd2.SetIn(strings.NewReader("stdin payload line\n"))
	cmd2.SetArgs([]string{"alerts", "--credentials-file", customFile, "--thread", "7", "--format", "json"})
	require.NoError(t, cmd2.Execute())

	require.Equal(t, "Bearer sf_sess_custom", gotAuth)
	require.Equal(t, "/api/v1/channels/alerts/messages", gotPath)
	require.Equal(t, "stdin payload line", gotBody["body"])
	require.Equal(t, float64(7), gotBody["thread_id"])
	require.JSONEq(t, `{"id":42,"seq":5,"channel":"alerts"}`, stdout2.String())

	cmd3 := NewSendCmd()
	var stdout3 bytes.Buffer
	cmd3.SetOut(&stdout3)
	cmd3.SetArgs([]string{"alerts", "hi", "--credentials-file", customFile})
	require.NoError(t, cmd3.Execute())
	require.Equal(t, "sent #alerts#5 (id=42)\n", stdout3.String())
}

func TestSendReturnsErrorWhenCredentialsMissingOrRejected(t *testing.T) {
	xdg := t.TempDir()
	t.Chdir(xdg)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("SHARKFIN_CREDENTIALS_FILE", "")
	t.Setenv("SHARKFIN_TOKEN_FILE", "")
	t.Setenv("SHARKFIN_TOKEN", "")
	viper.Set("daemon", "http://127.0.0.1:19999")
	t.Cleanup(func() { viper.Set("daemon", "") })

	cmd := NewSendCmd()
	cmd.SetArgs([]string{"general", "hello"})
	err := cmd.Execute()
	require.Error(t, err)
	require.Contains(t, err.Error(), "no credentials found")

	// Server 401 surfaces cleanly as error.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer srv.Close()
	viper.Set("daemon", srv.URL)

	credFile := filepath.Join(xdg, "sharkfin", "credentials")
	require.NoError(t, os.MkdirAll(filepath.Dir(credFile), 0700))
	require.NoError(t, os.WriteFile(credFile, []byte("sf_sess_bad\n"), 0600))

	cmd2 := NewSendCmd()
	cmd2.SetArgs([]string{"general", "hello"})
	err = cmd2.Execute()
	require.Error(t, err)
	require.Contains(t, err.Error(), "401")
}

func TestSendDiscoversWorkspaceIdentity(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":99,"channel":"general"}`))
	}))
	defer srv.Close()

	ws := t.TempDir()
	worktreeSub := filepath.Join(ws, "master", "sub")
	require.NoError(t, os.MkdirAll(worktreeSub, 0755))
	idDir := filepath.Join(ws, ".sharkfin", "identities")
	require.NoError(t, os.MkdirAll(idDir, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(idDir, "agent-a"), []byte("sfk_agent_a\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(idDir, "agent-b"), []byte("sfk_agent_b\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(ws, ".sharkfin", "config.yaml"), []byte("identity: agent-b\n"), 0600))

	t.Chdir(worktreeSub)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("SHARKFIN_CREDENTIALS_FILE", "")
	t.Setenv("SHARKFIN_TOKEN_FILE", "")
	t.Setenv("SHARKFIN_TOKEN", "")
	t.Setenv("SHARKFIN_IDENTITY", "")
	viper.Set("daemon", srv.URL)
	viper.Set("identity", "")
	t.Cleanup(func() {
		viper.Set("daemon", "")
		viper.Set("identity", "")
	})

	cmd := NewSendCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"general", "workspace message"})
	require.NoError(t, cmd.Execute())
	require.Equal(t, "Bearer sfk_agent_b", gotAuth)
}

func TestSendHelpHidesThreadAndDocumentsConventions(t *testing.T) {
	cmd := NewSendCmd()
	var helpBuf bytes.Buffer
	cmd.SetOut(&helpBuf)
	cmd.SetArgs([]string{"--help"})
	require.NoError(t, cmd.Execute())

	help := helpBuf.String()
	require.NotContains(t, help, "--thread")
	require.Contains(t, help, "@author #<channel>#<seq>")
	require.Contains(t, help, "sharkfin send general <<'EOF'")
	require.Contains(t, help, "sharkfin skills show sharkfin-agent-quickstart")
}

func TestSendWarnsAboutUnreadableMentions(t *testing.T) {
	names := `["sharkfin"]`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":42,"seq":5,"channel":"alerts","unreadable_mentions":` + names + `}`))
	}))
	defer srv.Close()
	xdg := t.TempDir()
	t.Chdir(xdg)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("SHARKFIN_CREDENTIALS_FILE", "")
	t.Setenv("SHARKFIN_TOKEN_FILE", "")
	t.Setenv("SHARKFIN_TOKEN", "sf_sess_test")
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", "") })

	send := func(args ...string) (string, string) {
		t.Helper()
		cmd := NewSendCmd()
		var stdout, stderr bytes.Buffer
		cmd.SetOut(&stdout)
		cmd.SetErr(&stderr)
		cmd.SetArgs(append([]string{"alerts", "@sharkfin hi"}, args...))
		require.NoError(t, cmd.Execute())
		return stdout.String(), stderr.String()
	}

	out, errOut := send()
	require.Equal(t, "sent #alerts#5 (id=42)\n", out)
	require.Equal(t, "warning: @sharkfin can't read #alerts and wasn't notified\n", errOut)

	out, errOut = send("--format", "json")
	require.JSONEq(t, `{"id":42,"seq":5,"channel":"alerts","unreadable_mentions":["sharkfin"]}`, out)
	require.Equal(t, "warning: @sharkfin can't read #alerts and wasn't notified\n", errOut)

	names = `["sharkfin","bob"]`
	_, errOut = send()
	require.Equal(t, "warning: @sharkfin, @bob can't read #alerts and weren't notified\n", errOut)

	names = `[]`
	_, errOut = send()
	require.Empty(t, errOut)
}
