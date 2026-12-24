// SPDX-License-Identifier: Apache-2.0
package watch

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

const (
	cursorFrame   = `{"type":"reaction_cursor","reaction_id":7}`
	reactionFrame = `{"id":"rxn:9","channel":"human-needed","channel_type":"channel","from":"kaz","from_type":"user","title":"Reaction in #human-needed","body":"reacted","urgency":"active","sent_at":"2026-12-24T00:00:00Z","metadata":{"kind":"reaction","reaction_id":9,"emoji":"👍","target_id":501,"target_seq":42,"target_excerpt":"Ready to ship?"}}`
	messageFrame  = `{"id":"600","channel":"general","channel_type":"channel","from":"kaz","from_type":"user","body":"hi","urgency":"active","sent_at":"2026-12-24T00:00:00Z","metadata":{"seq":3}}`
)

// runOnce runs watch --once against a server sending frames, and returns its
// output and the query it connected with.
func runOnce(t *testing.T, statePath, format string, set func(*watchOptions), frames ...string) (string, url.Values) {
	t.Helper()
	query := make(chan url.Values, 8)
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query <- r.URL.Query()
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for _, f := range frames {
			_ = conn.WriteMessage(websocket.TextMessage, []byte(f))
		}
		_, _, _ = conn.ReadMessage()
	}))
	defer srv.Close()
	out := &syncBuffer{}
	opts := &watchOptions{
		addr: srv.URL, token: "sfk_test", once: true, burst: 50 * time.Millisecond, urgency: "all", format: format,
		since: -1, stateFile: statePath, noState: statePath == "", out: out, errOut: &syncBuffer{},
	}
	if set != nil {
		set(opts)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, runWatch(ctx, opts))
	return out.String(), <-query
}

func TestWatchPrintsReactions(t *testing.T) {
	out, q := runOnce(t, "", "line", nil, cursorFrame, reactionFrame)
	require.Equal(t, "[#human-needed#42] kaz (user) reacted 👍 to your message: \"Ready to ship?\"\n", out)
	require.Equal(t, "1", q.Get("include_reactions"))

	out, _ = runOnce(t, "", "json", nil, cursorFrame, reactionFrame)
	require.Equal(t, `{"type":"reaction","reaction_id":9,"target_id":501,"target_seq":42,"emoji":"👍","from":"kaz","from_type":"user","channel":"human-needed"}`+"\n", out)
	var line map[string]any
	require.NoError(t, json.Unmarshal([]byte(out), &line))
	require.NotContains(t, line, "id")

	// The usual filters apply.
	out, _ = runOnce(t, "", "line", func(o *watchOptions) { o.channels = []string{"general"} }, reactionFrame, messageFrame)
	require.Equal(t, "[#general#3] kaz (user): hi\n", out)
}

func TestWatchReactionCursorState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "watch.cursor")

	// The baseline is kept when only a message arrives, so that a reaction
	// before the next run isn't lost.
	_, q := runOnce(t, path, "line", nil, cursorFrame, messageFrame)
	require.False(t, q.Has("since_reaction_id"))
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "600\nlast_reaction_id=7\n", string(raw))

	_, q = runOnce(t, path, "line", nil, reactionFrame)
	require.Equal(t, "600", q.Get("since"))
	require.Equal(t, "7", q.Get("since_reaction_id"))
	raw, err = os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "600\nlast_reaction_id=9\n", string(raw))

	// The server's cursor wins, also when it goes back.
	_, q = runOnce(t, path, "line", nil, `{"type":"reaction_cursor","reaction_id":2}`, messageFrame)
	require.Equal(t, "9", q.Get("since_reaction_id"))
	cur, err := loadCursor(path)
	require.NoError(t, err)
	require.Equal(t, watchCursor{messageID: 600, hasMessage: true, reactionID: 2, hasReaction: true}, cur)

	// A reaction before any message leaves the message cursor unset.
	path = filepath.Join(t.TempDir(), "watch.cursor")
	runOnce(t, path, "line", nil, reactionFrame)
	_, q = runOnce(t, path, "line", nil, messageFrame)
	require.False(t, q.Has("since"))
	require.Equal(t, "9", q.Get("since_reaction_id"))

	// --no-state --since replays messages only.
	_, q = runOnce(t, "", "line", func(o *watchOptions) { o.since = 5 }, messageFrame)
	require.Equal(t, "5", q.Get("since"))
	require.False(t, q.Has("since_reaction_id"))
}

func TestWatchReactionsCommand(t *testing.T) {
	var method, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/v1/me/reaction-wakes", r.URL.Path)
		b, _ := io.ReadAll(r.Body)
		method, body = r.Method, string(b)
		_, _ = io.WriteString(w, `{"mode":"opted_in","channels":{"ops":"all","dev":"none"}}`)
	}))
	defer srv.Close()
	run := func(args ...string) (string, error) {
		cmd := newWatchReactionsCmd(&watchOptions{addr: srv.URL, token: "sfk_test"})
		var out strings.Builder
		cmd.SetOut(&out)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(args)
		err := cmd.Execute()
		return out.String(), err
	}

	const list = "default  opted_in\n#dev     none\n#ops     all\n"
	out, err := run()
	require.NoError(t, err)
	require.Equal(t, list, out)
	require.Equal(t, http.MethodGet, method)

	_, err = run("all")
	require.NoError(t, err)
	require.Equal(t, http.MethodPut, method)
	require.JSONEq(t, `{"mode":"all"}`, body)
	_, err = run("default", "--channel", "#ops")
	require.NoError(t, err)
	require.JSONEq(t, `{"mode":"default","channel":"ops"}`, body)

	for _, args := range [][]string{{"loud"}, {"default"}, {"--channel", "ops"}} {
		_, err = run(args...)
		require.Error(t, err, args)
	}
}

// With --no-state the reloaded binary has no state file to resume from.
func TestReexecCarriesReactionCursorWithoutState(t *testing.T) {
	var got []string
	reexec := func(noState bool, env []string) {
		t.Helper()
		got = nil
		require.NoError(t, attemptReexec(&watchOptions{
			noState: noState,
			errOut:  io.Discard,
			argsFn:  func() []string { return []string{"sharkfin", "watch"} },
			envFn:   func() []string { return env },
			execFn:  func(_ string, _, envv []string) error { got = envv; return nil },
		}, "/bin/sharkfin", watchCursor{reactionID: 7, hasReaction: true}, "", "test"))
	}
	reexec(true, []string{"A=1", "SHARKFIN_WATCH_REACTION_ID=3"})
	require.Contains(t, got, "SHARKFIN_WATCH_REACTION_ID=7")
	require.NotContains(t, got, "SHARKFIN_WATCH_REACTION_ID=3")
	reexec(false, []string{"A=1"})
	require.NotContains(t, strings.Join(got, " "), "SHARKFIN_WATCH_REACTION_ID")

	query := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case query <- r.URL.Query().Get("since_reaction_id"):
		default:
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	_ = runWatch(t.Context(), &watchOptions{
		addr: srv.URL, token: "sfk_test", noState: true, since: -1, urgency: "all", format: "line",
		out: io.Discard, errOut: io.Discard,
		envFn: func() []string { return []string{"SHARKFIN_WATCH_REACTION_ID=7"} },
	})
	require.Equal(t, "7", <-query)
}
