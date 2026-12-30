// SPDX-License-Identifier: Apache-2.0
package history

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

// fakeServer serves messages with seq 1..10 (global id 100+seq) with the
// store's cursor semantics for both seq and id cursors.
func fakeServer(t *testing.T, queries *[]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if queries != nil {
			*queries = append(*queries, r.URL.RawQuery)
		}
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		// cursor returns the seq-space value of a seq or id cursor.
		cursor := func(name string) (int, bool) {
			if v := q.Get(name + "_seq"); v != "" {
				n, _ := strconv.Atoi(v)
				return n, true
			}
			if v := q.Get(name); v != "" {
				n, _ := strconv.Atoi(v)
				return n - 100, true
			}
			return 0, false
		}
		lo, hi := 1, 10
		if after, ok := cursor("after"); ok {
			lo = after + 1
			hi = min(hi, lo+limit-1)
		} else {
			if before, ok := cursor("before"); ok {
				hi = min(hi, before-1)
			}
			lo = max(lo, hi-limit+1)
		}
		out := []map[string]any{}
		for i := lo; i <= hi; i++ {
			out = append(out, map[string]any{"id": 100 + i, "seq": i, "channel_type": "channel", "from": "alice", "from_type": "agent", "body": fmt.Sprintf("line\n%d", i)})
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func run(t *testing.T, addr string, args ...string) (string, error) {
	t.Helper()
	cred := filepath.Join(t.TempDir(), "creds")
	require.NoError(t, os.WriteFile(cred, []byte("sfk_test_token\n"), 0600))
	t.Chdir(t.TempDir())
	viperSetDaemon(t, addr)
	cmd := NewHistoryCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(append(args, "--credentials-file", cred))
	err := cmd.Execute()
	return out.String(), err
}

func ids(out string) []string {
	var got []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if id, _, ok := strings.Cut(strings.TrimPrefix(line, "[#ops#"), "]"); ok {
			got = append(got, id)
		}
	}
	return got
}

func TestHistoryCursors(t *testing.T) {
	var queries []string
	srv := fakeServer(t, &queries)

	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"ops", "--limit", "3"}, []string{"8", "9", "10"}},
		{[]string{"ops", "--before", "5", "--limit", "2"}, []string{"3", "4"}},
		{[]string{"ops", "--after", "7"}, []string{"8", "9", "10"}},
		{[]string{"ops", "--around", "5", "--limit", "5"}, []string{"3", "4", "5", "6", "7"}},
		{[]string{"ops", "--around", "5", "--limit", "1"}, []string{"5"}},
		{[]string{"ops", "--around", "1", "--limit", "3"}, []string{"1", "2", "3"}},
		{[]string{"ops", "--around", "10", "--limit", "4"}, []string{"7", "8", "9", "10"}},
	} {
		out, err := run(t, srv.URL, tc.args...)
		require.NoError(t, err, tc.args)
		require.Equal(t, tc.want, ids(out), "%v", tc.args)
	}

	queries = nil
	_, err := run(t, srv.URL, "ops")
	require.NoError(t, err)
	require.Equal(t, []string{"limit=20"}, queries)

	queries = nil
	_, err = run(t, srv.URL, "ops", "--before", "5")
	require.NoError(t, err)
	require.Equal(t, []string{"before_seq=5&limit=20"}, queries)

	// --by-id pages by global id.
	queries = nil
	out, err := run(t, srv.URL, "ops", "--by-id", "--before", "105", "--limit", "2")
	require.NoError(t, err)
	require.Equal(t, []string{"before=105&limit=2"}, queries)
	require.Equal(t, []string{"3", "4"}, ids(out))
	out, err = run(t, srv.URL, "ops", "--by-id", "--around", "105", "--limit", "3")
	require.NoError(t, err)
	require.Equal(t, []string{"4", "5", "6"}, ids(out))
}

func TestHistoryOutputLegacyAndDM(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "dm-a-b") {
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 7, "seq": 2, "channel_type": "dm", "from": "bob", "body": "hi"}})
			return
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 7, "from": "bob", "body": "hi"}})
	}))
	t.Cleanup(srv.Close)
	out, err := run(t, srv.URL, "old")
	require.NoError(t, err)
	require.Equal(t, "[id=7] #old bob (user): hi\n", out)
	out, err = run(t, srv.URL, "dm-a-b")
	require.NoError(t, err)
	require.Equal(t, "[dm:dm-a-b#2] bob (user): hi\n", out)
}

func TestHistoryOutput(t *testing.T) {
	srv := fakeServer(t, nil)

	out, err := run(t, srv.URL, "#ops", "--before", "3", "--limit", "1")
	require.NoError(t, err)
	require.Equal(t, "[#ops#2] alice (agent): line 2\n", out)

	out, err = run(t, srv.URL, "ops", "--before", "3", "--format", "json")
	require.NoError(t, err)
	var got []map[string]any
	require.NoError(t, json.Unmarshal([]byte(out), &got))
	require.Len(t, got, 2)
	require.Equal(t, "line\n1", got[0]["body"])

	out, err = run(t, srv.URL, "ops", "--before", "1", "--format", "json")
	require.NoError(t, err)
	require.Equal(t, "[]\n", out)
}

func TestHistoryOutputSentAt(t *testing.T) {
	const sentAt = "2026-12-30T10:57:09Z"
	for _, tc := range []struct {
		name string
		msg  map[string]any
		want string
	}{
		{"channel", map[string]any{"id": 102, "seq": 2, "channel_type": "channel", "from": "alice", "from_type": "agent", "body": "line\n2", "sent_at": sentAt},
			"[#ops#2] 2026-12-30T10:57:09Z alice (agent): line 2\n"},
		{"dm", map[string]any{"id": 102, "seq": 2, "channel_type": "dm", "from": "alice", "body": "hi", "sent_at": sentAt},
			"[dm:ops#2] 2026-12-30T10:57:09Z alice (user): hi\n"},
		{"no seq", map[string]any{"id": 102, "from": "alice", "body": "hi", "sent_at": sentAt},
			"[id=102] #ops 2026-12-30T10:57:09Z alice (user): hi\n"},
		{"omitted", map[string]any{"id": 102, "seq": 2, "channel_type": "channel", "from": "alice", "from_type": "agent", "body": "line\n2"},
			"[#ops#2] alice (agent): line 2\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode([]map[string]any{tc.msg})
			}))
			t.Cleanup(srv.Close)
			out, err := run(t, srv.URL, "ops")
			require.NoError(t, err)
			require.Equal(t, tc.want, out)

			out, err = run(t, srv.URL, "ops", "--format", "json")
			require.NoError(t, err)
			var got []map[string]any
			require.NoError(t, json.Unmarshal([]byte(out), &got))
			require.Len(t, got, 1)
			if want, ok := tc.msg["sent_at"]; ok {
				require.Equal(t, want, got[0]["sent_at"])
			} else {
				require.NotContains(t, got[0], "sent_at")
			}
		})
	}
}

func TestHistoryFlagValidation(t *testing.T) {
	srv := fakeServer(t, nil)
	for _, args := range [][]string{
		{"ops", "--before", "3", "--after", "1"},
		{"ops", "--before", "3", "--around", "3"},
		{"ops", "--after", "3", "--around", "3"},
		{"ops", "--limit", "0"},
		{"ops", "--limit", "201"},
		{"ops", "--before", "0"},
		{"ops", "--around", "-1"},
		{"ops", "--format", "yaml"},
	} {
		_, err := run(t, srv.URL, args...)
		require.Error(t, err, "%v", args)
	}
}

func TestHistoryHTTPErrors(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusNotFound} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "nope", status)
		}))
		out, err := run(t, srv.URL, "ops")
		srv.Close()
		require.ErrorContains(t, err, strconv.Itoa(status))
		require.ErrorContains(t, err, "nope")
		require.NotContains(t, out, "[id=")
	}
}

func viperSetDaemon(t *testing.T, addr string) {
	t.Helper()
	viper.Set("daemon", addr)
	t.Cleanup(func() { viper.Set("daemon", nil) })
}
