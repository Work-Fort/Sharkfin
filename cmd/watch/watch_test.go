// SPDX-License-Identifier: Apache-2.0
package watch

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func TestBuildWatchURL(t *testing.T) {
	cases := []struct {
		name    string
		addr    string
		useTLS  bool
		since   int64
		has     bool
		want    string
		wantErr bool
	}{
		{
			name:   "bare host without since",
			addr:   "127.0.0.1:16000",
			useTLS: false,
			since:  -1,
			has:    false,
			want:   "ws://127.0.0.1:16000/notifications/subscribe?full_body=true&ping_interval=1m0s&pong_timeout=2m30s",
		},
		{
			name:   "bare host with mTLS and since zero",
			addr:   "127.0.0.1:16443",
			useTLS: true,
			since:  0,
			has:    true,
			want:   "wss://127.0.0.1:16443/notifications/subscribe?full_body=true&ping_interval=1m0s&pong_timeout=2m30s&since=0",
		},
		{
			name:   "https url converts to wss with since",
			addr:   "https://chat.example.com/subpath/",
			useTLS: true,
			since:  42,
			has:    true,
			want:   "wss://chat.example.com/subpath/notifications/subscribe?full_body=true&ping_interval=1m0s&pong_timeout=2m30s&since=42",
		},
		{
			name:   "http url converts to ws",
			addr:   "http://localhost:8080",
			useTLS: false,
			has:    false,
			want:   "ws://localhost:8080/notifications/subscribe?full_body=true&ping_interval=1m0s&pong_timeout=2m30s",
		},
		{
			name:    "empty addr errors",
			addr:    "",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := buildWatchURL(tc.addr, tc.useTLS, tc.since, tc.has, 60*time.Second, 150*time.Second)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestMatchesNotification(t *testing.T) {
	msg := notificationMsg{
		ID:          10,
		Channel:     "agent-alerts",
		ChannelType: "channel",
		From:        "agent-one",
		FromType:    "agent",
		Urgency:     "active",
		Body:        "hello",
	}

	if !matchesNotification(msg, &watchOptions{urgency: "all", channels: []string{"agent-*"}}) {
		t.Fatal("expected glob channel match")
	}
	if matchesNotification(msg, &watchOptions{urgency: "all", channels: []string{"general"}}) {
		t.Fatal("expected channel mismatch")
	}
	if matchesNotification(msg, &watchOptions{urgency: "passive"}) {
		t.Fatal("expected urgency mismatch")
	}
	if matchesNotification(msg, &watchOptions{urgency: "all", fromType: "user"}) {
		t.Fatal("expected from_type mismatch")
	}
	if !matchesNotification(msg, &watchOptions{urgency: "active", fromType: "agent", channels: []string{"agent-*"}}) {
		t.Fatal("expected full filter match")
	}
}

func TestFormatNotification(t *testing.T) {
	chMsg := notificationMsg{
		Channel:     "general",
		ChannelType: "channel",
		From:        "alice",
		FromType:    "agent",
		Body:        "line1\nline2\tindent\r\nline3",
	}
	got := formatNotification(chMsg, nil, &watchOptions{format: "line", prefix: "inbox"})
	want := "inbox #general alice (agent): line1 line2 indent line3"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	dmMsg := notificationMsg{
		Channel:     "dm-alice-bob",
		ChannelType: "dm",
		From:        "bob",
		Body:        "ping",
	}
	gotDM := formatNotification(dmMsg, nil, &watchOptions{format: "line"})
	wantDM := "dm:dm-alice-bob bob (user): ping"
	if gotDM != wantDM {
		t.Fatalf("got %q, want %q", gotDM, wantDM)
	}

	raw := []byte(`{"id":5,"channel":"general"}` + "\n")
	gotJSON := formatNotification(chMsg, raw, &watchOptions{format: "json"})
	if gotJSON != `{"id":5,"channel":"general"}` {
		t.Fatalf("got %q", gotJSON)
	}

	withID := chMsg
	withID.ID = 42
	gotID := formatNotification(withID, nil, &watchOptions{format: "line"})
	wantID := "[id=42] #general alice (agent): line1 line2 indent line3"
	if gotID != wantID {
		t.Fatalf("got %q, want %q", gotID, wantID)
	}
}

func TestCursorLoadSave(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "watch.cursor")

	_, ok, err := loadCursor(path)
	if err != nil || ok {
		t.Fatalf("expected missing cursor, got ok=%v err=%v", ok, err)
	}

	if err := saveCursor(path, 42); err != nil {
		t.Fatalf("save cursor: %v", err)
	}
	id, ok, err := loadCursor(path)
	if err != nil || !ok || id != 42 {
		t.Fatalf("load cursor: got id=%d ok=%v err=%v", id, ok, err)
	}

	if err := saveCursor(path, 99); err != nil {
		t.Fatalf("overwrite cursor: %v", err)
	}
	id, ok, err = loadCursor(path)
	if err != nil || !ok || id != 99 {
		t.Fatalf("reload cursor: got id=%d ok=%v err=%v", id, ok, err)
	}
}

func TestWatchCredentialsFileAndJoin(t *testing.T) {
	var joined []string
	var wsAuth string
	upgrader := websocket.Upgrader{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v1/channels/") && strings.HasSuffix(r.URL.Path, "/join") {
			require.Equal(t, http.MethodPost, r.Method)
			require.Equal(t, "Bearer sf_sess_watchcred", r.Header.Get("Authorization"))
			joined = append(joined, r.URL.Path)
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.URL.Path == "/notifications/subscribe" {
			wsAuth = r.Header.Get("Authorization")
			conn, err := upgrader.Upgrade(w, r, nil)
			require.NoError(t, err)
			defer conn.Close()
			_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"id":7,"channel":"agent-scope","channel_type":"channel","from":"alice","from_type":"user","title":"New message in #agent-scope","body":"ping","urgency":"passive","sent_at":"2026-12-11T09:00:00Z"}`))
			time.Sleep(100 * time.Millisecond)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	credFile := filepath.Join(t.TempDir(), "credentials")
	require.NoError(t, os.WriteFile(credFile, []byte("sf_sess_watchcred\n"), 0600))

	var out bytes.Buffer
	opts := &watchOptions{
		addr:            srv.URL,
		credentialsFile: credFile,
		once:            true,
		join:            true,
		burst:           20 * time.Millisecond,
		channels:        []string{"agent-scope", "agent-*"},
		urgency:         "all",
		format:          "line",
		since:           -1,
		noState:         true,
		pingInterval:    30 * time.Second,
		pongTimeout:     90 * time.Second,
		out:             &out,
	}

	require.NoError(t, runWatch(context.Background(), opts))
	require.Equal(t, "Bearer sf_sess_watchcred", wsAuth)
	require.Equal(t, []string{"/api/v1/channels/agent-scope/join"}, joined)
	require.Contains(t, out.String(), "#agent-scope alice (user): ping")
}

func TestWatchRefusesAmbiguousWorkspaceIdentities(t *testing.T) {
	ws := t.TempDir()
	worktree := filepath.Join(ws, "master")
	require.NoError(t, os.MkdirAll(worktree, 0755))
	idDir := filepath.Join(ws, ".sharkfin", "identities")
	require.NoError(t, os.MkdirAll(idDir, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(idDir, "claude"), []byte("sfk_claude\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(idDir, "antigravity"), []byte("sfk_antigravity\n"), 0600))

	t.Chdir(worktree)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("SHARKFIN_CREDENTIALS_FILE", "")
	t.Setenv("SHARKFIN_TOKEN_FILE", "")
	t.Setenv("SHARKFIN_TOKEN", "")
	t.Setenv("SHARKFIN_IDENTITY", "")

	err := runWatch(context.Background(), &watchOptions{
		addr:         "http://127.0.0.1:19999",
		urgency:      "all",
		format:       "line",
		noState:      true,
		pingInterval: 30 * time.Second,
		pongTimeout:  90 * time.Second,
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "multiple identities found")
	require.NotContains(t, err.Error(), "sfk_")
}

func TestWatchSubcommandsAndDistinctCursorState(t *testing.T) {
	var lastPutLevel string
	var lastPutPath string
	var listQueries []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer sfk_testtoken", r.Header.Get("Authorization"))
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/watches":
			listQueries = append(listQueries, r.URL.RawQuery)
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("all") == "true" {
				_, _ = w.Write([]byte(`[{"channel":"agent-a","notify_level":"all"},{"channel":"general","notify_level":"mentions"},{"channel":"noisy","notify_level":"none"}]`))
				return
			}
			_, _ = w.Write([]byte(`[{"channel":"agent-a","notify_level":"all"},{"channel":"general","notify_level":"mentions"}]`))
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/notify"):
			lastPutPath = r.URL.Path
			buf := make([]byte, 256)
			n, _ := r.Body.Read(buf)
			lastPutLevel = string(buf[:n])
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"channel":"general","notify_level":"mentions"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Setenv("SHARKFIN_TOKEN", "")
	t.Setenv("SHARKFIN_TOKEN_FILE", "")
	t.Setenv("SHARKFIN_CREDENTIALS_FILE", "")

	credFile := filepath.Join(t.TempDir(), "agent-a")
	require.NoError(t, os.WriteFile(credFile, []byte("sfk_testtoken\n"), 0600))
	opts := &watchOptions{
		addr:            srv.URL,
		credentialsFile: credFile,
	}

	// watch list (line)
	var listOut bytes.Buffer
	opts.out = &listOut
	require.NoError(t, runWatchList(context.Background(), opts, false, "line"))
	require.Contains(t, listOut.String(), "#agent-a")
	require.Contains(t, listOut.String(), "#general")
	require.Contains(t, listOut.String(), "mentions")
	require.NotContains(t, listOut.String(), "noisy")

	// watch list --all --format json
	var jsonOut bytes.Buffer
	opts.out = &jsonOut
	require.NoError(t, runWatchList(context.Background(), opts, true, "json"))
	require.Contains(t, jsonOut.String(), `"noisy"`)
	require.Equal(t, []string{"", "all=true"}, listQueries)

	// watch set / add / remove via Cobra subcommands
	t.Setenv("SHARKFIN_DAEMON", srv.URL)
	viperSetDaemon := srv.URL
	_ = viperSetDaemon

	var setOut bytes.Buffer
	opts.out = &setOut
	require.NoError(t, runWatchSet(context.Background(), opts, "#general", "mentions"))
	require.Equal(t, "/api/v1/channels/general/notify", lastPutPath)
	require.JSONEq(t, `{"level":"mentions"}`, lastPutLevel)
	require.Contains(t, setOut.String(), "Updated #general notification level to mentions")

	var rmOut bytes.Buffer
	opts.out = &rmOut
	require.NoError(t, runWatchSet(context.Background(), opts, "general", "none"))
	require.JSONEq(t, `{"level":"none"}`, lastPutLevel)
	require.Contains(t, rmOut.String(), "Muted #general notifications (level=none)")

	// watch add rejects --level none
	addCmd := NewWatchCmd()
	addCmd.SetArgs([]string{"add", "general", "--level", "none"})
	require.Error(t, addCmd.Execute())

	// Verify Cobra subcommands share PersistentFlags (--credentials-file) end-to-end
	prevDaemon := viper.Get("daemon")
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", prevDaemon) })

	listCmd := NewWatchCmd()
	var cobraOut bytes.Buffer
	listCmd.SetOut(&cobraOut)
	listCmd.SetArgs([]string{"list", "--credentials-file", credFile})
	require.NoError(t, listCmd.Execute())
	require.Contains(t, cobraOut.String(), "#agent-a")

	setCmd := NewWatchCmd()
	cobraOut.Reset()
	setCmd.SetOut(&cobraOut)
	setCmd.SetArgs([]string{"set", "general", "mentions", "--credentials-file", credFile})
	require.NoError(t, setCmd.Execute())
	require.Contains(t, cobraOut.String(), "Updated #general notification level to mentions")

	rmCmd := NewWatchCmd()
	cobraOut.Reset()
	rmCmd.SetOut(&cobraOut)
	rmCmd.SetArgs([]string{"remove", "general", "--credentials-file", credFile})
	require.NoError(t, rmCmd.Execute())
	require.Contains(t, cobraOut.String(), "Muted #general notifications (level=none)")

	// Distinct identities with empty --channel produce distinct defaultStateFilePath cursor files
	optsA := &watchOptions{addr: srv.URL, identityScope: "cred:/ws/.sharkfin/identities/agent-a", urgency: "all"}
	optsB := &watchOptions{addr: srv.URL, identityScope: "cred:/ws/.sharkfin/identities/agent-b", urgency: "all"}
	require.NotEqual(t, defaultStateFilePath(optsA), defaultStateFilePath(optsB))
}

func TestWatchBareWithoutChannelFlag(t *testing.T) {
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/notifications/subscribe" {
			conn, err := upgrader.Upgrade(w, r, nil)
			require.NoError(t, err)
			defer conn.Close()
			_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"id":1,"channel":"general","channel_type":"channel","from":"alice","from_type":"user","title":"Mention in #general","body":"@agent-a check","urgency":"active","sent_at":"2026-12-11T09:00:00Z"}`))
			_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"id":2,"channel":"dm-agent-a-alice","channel_type":"dm","from":"alice","from_type":"user","title":"DM from alice","body":"hello dm","urgency":"active","sent_at":"2026-12-11T09:00:01Z"}`))
			time.Sleep(100 * time.Millisecond)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	t.Setenv("SHARKFIN_TOKEN", "")
	t.Setenv("SHARKFIN_TOKEN_FILE", "")
	t.Setenv("SHARKFIN_CREDENTIALS_FILE", "")

	credFile := filepath.Join(t.TempDir(), "agent-a")
	require.NoError(t, os.WriteFile(credFile, []byte("sfk_testtoken\n"), 0600))

	prevDaemon := viper.Get("daemon")
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", prevDaemon) })

	cmd := NewWatchCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--once", "--burst", "30ms", "--no-state", "--credentials-file", credFile})
	require.NoError(t, cmd.Execute())

	got := out.String()
	require.Contains(t, got, "#general alice (user): @agent-a check")
	require.Contains(t, got, "dm:dm-agent-a-alice alice (user): hello dm")
}
