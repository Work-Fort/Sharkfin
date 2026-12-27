// SPDX-License-Identifier: Apache-2.0
package watch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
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
			want:   "ws://127.0.0.1:16000/notifications/subscribe?full_body=true&include_reactions=1&ping_interval=1m0s&pong_timeout=2m30s",
		},
		{
			name:   "bare host with mTLS and since zero",
			addr:   "127.0.0.1:16443",
			useTLS: true,
			since:  0,
			has:    true,
			want:   "wss://127.0.0.1:16443/notifications/subscribe?full_body=true&include_reactions=1&ping_interval=1m0s&pong_timeout=2m30s&since=0",
		},
		{
			name:   "https url converts to wss with since",
			addr:   "https://chat.example.com/subpath/",
			useTLS: true,
			since:  42,
			has:    true,
			want:   "wss://chat.example.com/subpath/notifications/subscribe?full_body=true&include_reactions=1&ping_interval=1m0s&pong_timeout=2m30s&since=42",
		},
		{
			name:   "http url converts to ws",
			addr:   "http://localhost:8080",
			useTLS: false,
			has:    false,
			want:   "ws://localhost:8080/notifications/subscribe?full_body=true&include_reactions=1&ping_interval=1m0s&pong_timeout=2m30s",
		},
		{
			name:    "empty addr errors",
			addr:    "",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := buildWatchURL(tc.addr, tc.useTLS, watchCursor{messageID: tc.since, hasMessage: tc.has}, 60*time.Second, 150*time.Second)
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
	msg := Notification{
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
	chMsg := Notification{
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

	dmMsg := Notification{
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

	withSeq := withID
	withSeq.Seq = 7
	if got, want := formatNotification(withSeq, nil, &watchOptions{format: "line", prefix: "inbox"}),
		"inbox [#general#7] alice (agent): line1 line2 indent line3"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	dmSeq := dmMsg
	dmSeq.ID, dmSeq.Seq = 99, 3
	if got, want := formatNotification(dmSeq, nil, &watchOptions{format: "line"}),
		"[dm:dm-alice-bob#3] bob (user): ping"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCursorLoadSave(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "watch.cursor")

	cur, err := loadCursor(path)
	require.NoError(t, err)
	require.Zero(t, cur)

	for _, want := range []watchCursor{
		{messageID: 42, hasMessage: true},
		{messageID: 99, hasMessage: true, reactionID: 3, hasReaction: true},
		{reactionID: 0, hasReaction: true},
	} {
		require.NoError(t, saveCursor(path, want))
		cur, err = loadCursor(path)
		require.NoError(t, err)
		require.Equal(t, want, cur)
	}

	// Files from before reactions hold only the message ID.
	require.NoError(t, os.WriteFile(path, []byte("7\n"), 0o600))
	cur, err = loadCursor(path)
	require.NoError(t, err)
	require.Equal(t, watchCursor{messageID: 7, hasMessage: true}, cur)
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
	require.NoError(t, runWatchSet(context.Background(), opts, "#general", "mentions", 0, nil))
	require.Equal(t, "/api/v1/channels/general/notify", lastPutPath)
	require.JSONEq(t, `{"level":"mentions","permanent":true}`, lastPutLevel)
	require.Contains(t, setOut.String(), "Updated #general notification level to mentions")

	var rmOut bytes.Buffer
	opts.out = &rmOut
	require.NoError(t, runWatchSet(context.Background(), opts, "general", "none", 0, nil))
	require.JSONEq(t, `{"level":"none","permanent":true}`, lastPutLevel)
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

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func writeTestExecutable(t *testing.T, path, content string) {
	t.Helper()
	tmp := path + ".tmp"
	require.NoError(t, os.WriteFile(tmp, []byte(content), 0755))
	require.NoError(t, os.Rename(tmp, path))
}

func TestBuildReexecArgs(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		lastID   int64
		hasSince bool
		noState  bool
		want     []string
	}{
		{
			name:     "updates space-separated --since",
			args:     []string{"sharkfin", "watch", "--once", "--since", "10"},
			lastID:   42,
			hasSince: true,
			want:     []string{"sharkfin", "watch", "--once", "--since", "42"},
		},
		{
			name:     "updates equals --since",
			args:     []string{"sharkfin", "watch", "--since=10", "--once"},
			lastID:   42,
			hasSince: true,
			want:     []string{"sharkfin", "watch", "--since=42", "--once"},
		},
		{
			name:     "leaves state-backed command unchanged when no --since",
			args:     []string{"sharkfin", "watch", "--once"},
			lastID:   42,
			hasSince: true,
			noState:  false,
			want:     []string{"sharkfin", "watch", "--once"},
		},
		{
			name:     "appends --since when noState and hasSince",
			args:     []string{"sharkfin", "watch", "--once", "--no-state"},
			lastID:   42,
			hasSince: true,
			noState:  true,
			want:     []string{"sharkfin", "watch", "--once", "--no-state", "--since", "42"},
		},
		{
			name:     "no-op when hasSince is false",
			args:     []string{"sharkfin", "watch", "--once", "--no-state"},
			lastID:   0,
			hasSince: false,
			noState:  true,
			want:     []string{"sharkfin", "watch", "--once", "--no-state"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := buildReexecArgs(tc.args, tc.lastID, tc.hasSince, tc.noState)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestWatchReloadsTokenFileOnReconnect(t *testing.T) {
	tokenPath := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(tokenPath, []byte("tok-one\n"), 0600))

	upgrader := websocket.Upgrader{}
	var attempt atomic.Int32
	var authMu sync.Mutex
	var seenAuth []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/notifications/subscribe" {
			http.NotFound(w, r)
			return
		}
		authMu.Lock()
		seenAuth = append(seenAuth, r.Header.Get("Authorization"))
		authMu.Unlock()

		n := attempt.Add(1)
		conn, err := upgrader.Upgrade(w, r, nil)
		require.NoError(t, err)
		defer conn.Close()
		if n == 1 {
			// Rotate token file before forcing reconnect.
			require.NoError(t, os.WriteFile(tokenPath, []byte("tok-two\n"), 0600))
			return
		}
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"id":9,"channel":"general","channel_type":"channel","from":"alice","from_type":"user","title":"Msg","body":"reconnected","urgency":"active","sent_at":"2026-12-13T00:00:00Z"}`))
		time.Sleep(50 * time.Millisecond)
	}))
	defer srv.Close()

	var out, errOut syncBuffer
	opts := &watchOptions{
		addr:           srv.URL,
		tokenFile:      tokenPath,
		once:           true,
		burst:          10 * time.Millisecond,
		urgency:        "all",
		format:         "line",
		since:          -1,
		noState:        true,
		initialBackoff: 5 * time.Millisecond,
		maxBackoff:     20 * time.Millisecond,
		out:            &out,
		errOut:         &errOut,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, runWatch(ctx, opts))

	authMu.Lock()
	defer authMu.Unlock()
	require.GreaterOrEqual(t, len(seenAuth), 2)
	require.Equal(t, "Bearer tok-one", seenAuth[0])
	require.Equal(t, "Bearer tok-two", seenAuth[1])
	require.Contains(t, out.String(), "reconnected")
}

func TestWatchResetsBackoffAfterHealthyStream(t *testing.T) {
	upgrader := websocket.Upgrader{}
	var attempt atomic.Int32
	var tsMu sync.Mutex
	var dialTimes []time.Time

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tsMu.Lock()
		dialTimes = append(dialTimes, time.Now())
		tsMu.Unlock()

		n := attempt.Add(1)
		switch {
		case n == 1:
			http.Error(w, "bad gateway", http.StatusBadGateway)
			return
		case n == 2:
			// Distinct status ensures rate-limited logger prints the escalated 20ms wait before healthy connect.
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		case n == 3:
			// Healthy connection delivers a message then drops -> should reset backoff back to 10ms.
			conn, err := upgrader.Upgrade(w, r, nil)
			require.NoError(t, err)
			_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"id":15,"channel":"general","channel_type":"channel","from":"alice","from_type":"user","title":"Msg","body":"first","urgency":"active","sent_at":"2026-12-13T00:00:00Z"}`))
			conn.Close()
			return
		default:
			conn, err := upgrader.Upgrade(w, r, nil)
			require.NoError(t, err)
			defer conn.Close()
			_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"id":16,"channel":"general","channel_type":"channel","from":"alice","from_type":"user","title":"Msg","body":"second","urgency":"active","sent_at":"2026-12-13T00:00:01Z"}`))
			time.Sleep(50 * time.Millisecond)
		}
	}))
	defer srv.Close()

	var out, errOut syncBuffer
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var delivered atomic.Int32
	opts := &watchOptions{
		addr:           srv.URL,
		token:          "sfk_test",
		urgency:        "all",
		format:         "line",
		since:          -1,
		noState:        true,
		initialBackoff: 10 * time.Millisecond,
		maxBackoff:     80 * time.Millisecond,
		out: &watchCountWriter{target: &out, onWrite: func() {
			if delivered.Add(1) >= 2 {
				cancel()
			}
		}},
		errOut: &errOut,
	}

	require.NoError(t, runWatch(ctx, opts))

	logs := errOut.String()
	require.Contains(t, logs, "HTTP 502")
	require.Contains(t, logs, "HTTP 503")
	require.Contains(t, logs, "retrying in 10ms")
	require.Contains(t, logs, "retrying in 20ms")
	require.Regexp(t, `close 1006.*retrying in 10ms`, logs)
	tsMu.Lock()
	defer tsMu.Unlock()
	require.GreaterOrEqual(t, len(dialTimes), 4)
}

type watchCountWriter struct {
	target  *syncBuffer
	onWrite func()
}

func (w *watchCountWriter) Write(p []byte) (int, error) {
	n, err := w.target.Write(p)
	if w.onWrite != nil {
		w.onWrite()
	}
	return n, err
}

func TestWatchLogsRetryErrorsAndRedirect(t *testing.T) {
	upgrader := websocket.Upgrader{}
	var attempt atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempt.Add(1) == 1 {
			http.Redirect(w, r, "https://example.com/login", http.StatusFound)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		require.NoError(t, err)
		defer conn.Close()
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"id":21,"channel":"general","channel_type":"channel","from":"alice","from_type":"user","title":"Msg","body":"ok","urgency":"active","sent_at":"2026-12-13T00:00:00Z"}`))
		time.Sleep(40 * time.Millisecond)
	}))
	defer srv.Close()

	var out, errOut syncBuffer
	opts := &watchOptions{
		addr:           srv.URL,
		token:          "sfk_test",
		once:           true,
		burst:          10 * time.Millisecond,
		urgency:        "all",
		format:         "line",
		since:          -1,
		noState:        true,
		initialBackoff: 5 * time.Millisecond,
		maxBackoff:     20 * time.Millisecond,
		out:            &out,
		errOut:         &errOut,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, runWatch(ctx, opts))

	logs := errOut.String()
	require.Contains(t, logs, "HTTP 302 redirect to \"https://example.com/login\"")
	require.Contains(t, out.String(), "ok")
}

func TestWatchBinaryUpdateExecMode(t *testing.T) {
	binPath := filepath.Join(t.TempDir(), "sharkfin")
	writeTestExecutable(t, binPath, "#!/bin/sh\necho v1\n")

	statePath := filepath.Join(t.TempDir(), "watch.cursor")
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		require.NoError(t, err)
		defer conn.Close()
		// Send a message filtered out by --channel so cursor advances to 55 without exiting --once.
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"id":55,"channel":"other","channel_type":"channel","from":"alice","from_type":"user","title":"Msg","body":"hidden","urgency":"active","sent_at":"2026-12-13T00:00:00Z"}`))
		time.Sleep(30 * time.Millisecond)
		writeTestExecutable(t, binPath, "#!/bin/sh\necho v2-longer-binary\n")
		time.Sleep(300 * time.Millisecond)
	}))
	defer srv.Close()

	now := time.Unix(1700000100, 0)
	var execCalled atomic.Int32
	var gotArgv0 string
	var gotArgv, gotEnvv []string
	var errOut syncBuffer

	opts := &watchOptions{
		addr:                srv.URL,
		token:               "sfk_test",
		once:                true,
		channels:            []string{"general"},
		urgency:             "all",
		format:              "line",
		since:               10,
		stateFile:           statePath,
		onUpdate:            "exec",
		updateCheckInterval: 15 * time.Millisecond,
		initialBackoff:      5 * time.Millisecond,
		out:                 &syncBuffer{},
		errOut:              &errOut,
		exePathFn:           func() (string, error) { return binPath, nil },
		nowFn:               func() time.Time { return now },
		argsFn:              func() []string { return []string{"sharkfin", "watch", "--once", "--since", "10"} },
		envFn:               func() []string { return []string{"PATH=/bin"} },
		execFn: func(argv0 string, argv, envv []string) error {
			execCalled.Add(1)
			gotArgv0 = argv0
			gotArgv = append([]string(nil), argv...)
			gotEnvv = append([]string(nil), envv...)
			return nil
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, runWatch(ctx, opts))

	require.Equal(t, int32(1), execCalled.Load())
	require.Equal(t, binPath, gotArgv0)
	require.Equal(t, []string{"sharkfin", "watch", "--once", "--since", "55"}, gotArgv)
	require.Contains(t, gotEnvv, fmt.Sprintf("%s=%d", reexecEnvVar, now.Unix()))

	saved, err := loadCursor(statePath)
	require.NoError(t, err)
	require.Equal(t, watchCursor{messageID: 55, hasMessage: true}, saved)

	// Verify cooldown suppresses re-exec when re-exec happened recently.
	var cooldownExec atomic.Int32
	var coolErr syncBuffer
	err = attemptReexec(&watchOptions{
		noState:        true,
		errOut:         &coolErr,
		nowFn:          func() time.Time { return now.Add(10 * time.Second) },
		envFn:          func() []string { return gotEnvv },
		reexecCooldown: 30 * time.Second,
		execFn: func(argv0 string, argv, envv []string) error {
			cooldownExec.Add(1)
			return nil
		},
	}, binPath, watchCursor{messageID: 55, hasMessage: true}, "", "binary updated")
	require.ErrorIs(t, err, errReexecCooldown)
	require.Equal(t, int32(0), cooldownExec.Load())
	require.Contains(t, coolErr.String(), "cooldown")
}

func TestWatchBinaryUpdateExitMode(t *testing.T) {
	binPath := filepath.Join(t.TempDir(), "sharkfin")
	writeTestExecutable(t, binPath, "#!/bin/sh\necho v1\n")

	statePath := filepath.Join(t.TempDir(), "watch.cursor")
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		require.NoError(t, err)
		defer conn.Close()
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"id":77,"channel":"other","channel_type":"channel","from":"alice","from_type":"user","title":"Msg","body":"hidden","urgency":"active","sent_at":"2026-12-13T00:00:00Z"}`))
		time.Sleep(30 * time.Millisecond)
		writeTestExecutable(t, binPath, "#!/bin/sh\necho v2-updated\n")
		time.Sleep(300 * time.Millisecond)
	}))
	defer srv.Close()

	var errOut syncBuffer
	opts := &watchOptions{
		addr:                srv.URL,
		token:               "sfk_test",
		once:                true,
		channels:            []string{"general"},
		urgency:             "all",
		format:              "line",
		since:               -1,
		stateFile:           statePath,
		onUpdate:            "exit",
		updateCheckInterval: 15 * time.Millisecond,
		out:                 &syncBuffer{},
		errOut:              &errOut,
		exePathFn:           func() (string, error) { return binPath, nil },
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := runWatch(ctx, opts)
	require.Error(t, err)

	var ec interface{ ExitCode() int }
	require.True(t, errors.As(err, &ec))
	require.Equal(t, UpdateExitCode, ec.ExitCode())
	require.Contains(t, errOut.String(), "exiting with code 75")

	saved, loadErr := loadCursor(statePath)
	require.NoError(t, loadErr)
	require.Equal(t, watchCursor{messageID: 77, hasMessage: true}, saved)
}

func TestWatchTLSUnknownAuthorityTriggersReexec(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	binPath := filepath.Join(t.TempDir(), "sharkfin")
	writeTestExecutable(t, binPath, "#!/bin/sh\necho v1\n")

	now := time.Unix(1700000200, 0)
	var execCalled atomic.Int32
	var gotArgv0 string
	var gotEnvv []string
	var errOut syncBuffer

	opts := &watchOptions{
		addr:      srv.URL,
		token:     "sfk_test",
		once:      true,
		urgency:   "all",
		format:    "line",
		since:     -1,
		noState:   true,
		onUpdate:  "exec",
		out:       &syncBuffer{},
		errOut:    &errOut,
		exePathFn: func() (string, error) { return binPath, nil },
		nowFn:     func() time.Time { return now },
		argsFn:    func() []string { return []string{"sharkfin", "watch", "--once"} },
		envFn:     func() []string { return []string{"PATH=/bin"} },
		execFn: func(argv0 string, argv, envv []string) error {
			execCalled.Add(1)
			gotArgv0 = argv0
			gotEnvv = append([]string(nil), envv...)
			return nil
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, runWatch(ctx, opts))

	require.Equal(t, int32(1), execCalled.Load())
	require.Equal(t, binPath, gotArgv0)
	require.Contains(t, gotEnvv, fmt.Sprintf("%s=%d", reexecEnvVar, now.Unix()))
	require.Contains(t, errOut.String(), "TLS unknown authority")

	// When already within reexec cooldown, runWatch skips repeat exec and backs off cleanly.
	var secondExec atomic.Int32
	var errOutCooldown syncBuffer
	ctx2, cancel2 := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel2()
	opts2 := &watchOptions{
		addr:           srv.URL,
		token:          "sfk_test",
		once:           true,
		urgency:        "all",
		format:         "line",
		since:          -1,
		noState:        true,
		onUpdate:       "exec",
		initialBackoff: 100 * time.Millisecond,
		reexecCooldown: 30 * time.Second,
		out:            &syncBuffer{},
		errOut:         &errOutCooldown,
		exePathFn:      func() (string, error) { return binPath, nil },
		nowFn:          func() time.Time { return now.Add(5 * time.Second) },
		argsFn:         func() []string { return []string{"sharkfin", "watch", "--once"} },
		envFn:          func() []string { return gotEnvv },
		execFn: func(argv0 string, argv, envv []string) error {
			secondExec.Add(1)
			return nil
		},
	}
	require.NoError(t, runWatch(ctx2, opts2))
	require.Equal(t, int32(0), secondExec.Load())
	require.Contains(t, errOutCooldown.String(), "cooldown")
}

func TestWatchAddIsTemporaryByDefault(t *testing.T) {
	for _, key := range []string{"SHARKFIN_TOKEN", "SHARKFIN_TOKEN_FILE", "SHARKFIN_CREDENTIALS_FILE", "SHARKFIN_API_KEY", "SHARKFIN_CLIENT_CERT", "SHARKFIN_CLIENT_KEY", "SHARKFIN_CA_CERT"} {
		t.Setenv(key, "")
	}
	var lastBody string
	supportsTTL := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`[{"channel":"workfort","notify_level":"all","remaining_seconds":1421},{"channel":"general","notify_level":"all"}]`))
			return
		}
		body, _ := io.ReadAll(r.Body)
		lastBody = string(body)
		if supportsTTL && strings.Contains(lastBody, "duration") {
			_, _ = w.Write([]byte(`{"channel":"workfort","notify_level":"all","expires_at":"2026-01-02T03:04:05Z"}`))
			return
		}
		_, _ = w.Write([]byte(`{"channel":"workfort","notify_level":"all"}`))
	}))
	defer srv.Close()

	prevDaemon := viper.Get("daemon")
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", prevDaemon) })
	credFile := filepath.Join(t.TempDir(), "agent-a")
	require.NoError(t, os.WriteFile(credFile, []byte("sfk_testtoken\n"), 0600))

	run := func(args ...string) (string, string, error) {
		cmd := NewWatchCmd()
		var out, errOut bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&errOut)
		cmd.SetArgs(append(args, "--credentials-file", credFile))
		err := cmd.Execute()
		return out.String(), errOut.String(), err
	}

	out, _, err := run("add", "workfort")
	require.NoError(t, err)
	require.JSONEq(t, `{"level":"all","duration":"30m0s"}`, lastBody)
	require.Contains(t, out, "Watching #workfort at all for 30m (expires 2026-01-02T03:04:05Z)")

	_, _, err = run("add", "workfort", "mentions", "--for", "1h")
	require.NoError(t, err)
	require.JSONEq(t, `{"level":"mentions","duration":"1h0m0s"}`, lastBody)

	out, _, err = run("add", "workfort", "--permanent")
	require.NoError(t, err)
	require.JSONEq(t, `{"level":"all","permanent":true}`, lastBody)
	require.Contains(t, out, "Updated #workfort notification level to all")

	for _, args := range [][]string{
		{"add", "workfort", "--permanent", "--for", "1h"},
		{"add", "workfort", "--for", "0s"},
		{"add", "workfort", "none"},
		{"add", "workfort", "all", "--level", "mentions"},
	} {
		_, _, err := run(args...)
		require.Error(t, err, args)
	}

	out, _, err = run("list")
	require.NoError(t, err)
	require.Regexp(t, `#workfort\s+all\s+\(24m left\)`, out)
	require.NotRegexp(t, `#general\s+all\s+\(`, out)

	// A server without temporary watches ignores the duration: say so.
	supportsTTL = false
	_, errOut, err := run("add", "workfort")
	require.NoError(t, err)
	require.Contains(t, errOut, "watched permanently")
}

func TestFormatTTL(t *testing.T) {
	for d, want := range map[time.Duration]string{
		45 * time.Second:             "45s",
		time.Minute:                  "1m",
		23*time.Minute + time.Second: "24m",
		time.Hour:                    "1h",
		time.Hour + 5*time.Minute:    "1h5m",
	} {
		require.Equal(t, want, formatTTL(d), d)
	}
}

func TestWatchOnceReportsStateWriteFailure(t *testing.T) {
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"id":91,"channel":"general","channel_type":"channel","from":"alice","from_type":"user","title":"Msg","body":"delivered","urgency":"active","sent_at":"2026-12-13T00:00:00Z"}`))
		_, _, _ = conn.ReadMessage()
	}))
	defer srv.Close()

	// A regular file as the parent directory fails for root too, unlike
	// directory permissions.
	notDir := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(notDir, nil, 0600))
	statePath := filepath.Join(notDir, "watch.cursor")

	var out, errOut syncBuffer
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := runWatch(ctx, &watchOptions{
		addr: srv.URL, token: "sfk_test", once: true, urgency: "all", format: "line",
		since: -1, stateFile: statePath, out: &out, errOut: &errOut,
	})

	require.NoError(t, err, "delivered messages must keep exit code 0")
	require.Contains(t, out.String(), "delivered")
	require.NotContains(t, out.String(), "resume cursor")
	require.Contains(t, errOut.String(), statePath)
	require.Contains(t, errOut.String(), syscall.ENOTDIR.Error())
}

func TestPersistCursorRateLimitsWriteFailures(t *testing.T) {
	// Renaming over a directory fails with an error that names a new random
	// temporary file each time.
	statePath := t.TempDir()
	now := time.Unix(1700000000, 0)
	var errOut syncBuffer
	opts := &watchOptions{errOut: &errOut, nowFn: func() time.Time { return now }}
	persist := func(path string) int {
		persistCursorIfEnabled(opts, path, watchCursor{messageID: 1, hasMessage: true})
		return strings.Count(errOut.String(), "\n")
	}

	require.Equal(t, 1, persist(statePath))
	require.Contains(t, errOut.String(), statePath)
	require.Equal(t, 1, persist(statePath), "the same failure is logged once per interval")

	// A write that works in between does not reopen the flood.
	require.Equal(t, 1, persist(filepath.Join(t.TempDir(), "watch.cursor")))
	require.Equal(t, 1, persist(statePath))

	now = now.Add(stateWriteErrInterval)
	require.Equal(t, 2, persist(statePath), "a lasting failure is logged again after the interval")

	notDir := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(notDir, nil, 0600))
	require.Equal(t, 3, persist(filepath.Join(notDir, "watch.cursor")), "a different cause is logged at once")
}
