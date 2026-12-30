// SPDX-License-Identifier: Apache-2.0
package mentiongroup

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

const (
	design = `{"id":1,"slug":"design","mode":"broadcast","created_by":"alice","members":["bob","carol"]}`
	ops    = `{"id":2,"slug":"a-ops","mode":"broadcast"}`
	handle = `{"id":3,"slug":"sharkfin","mode":"exclusive","created_by":"alice","members":["bob"]}`
)

// setup serves a socket that answers from replies, by request type, and with an
// error for the types in refused. run returns the requests it got as well.
func setup(t *testing.T, replies, refused map[string]string) (run func(args ...string) (string, []string, error)) {
	t.Helper()
	var mu sync.Mutex
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws" || r.Header.Get("Authorization") != "Bearer test-token" {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			var req struct {
				Type string          `json:"type"`
				Ref  string          `json:"ref"`
				D    json.RawMessage `json:"d"`
			}
			if conn.ReadJSON(&req) != nil {
				return
			}
			mu.Lock()
			asked = append(asked, req.Type+" "+string(req.D))
			mu.Unlock()
			// An event before the reply must be skipped.
			_ = conn.WriteJSON(map[string]any{"type": "presence", "d": map[string]string{"user": "bob"}})
			reply := map[string]any{"type": "reply", "ref": req.Ref, "ok": true}
			if msg, ok := refused[req.Type]; ok {
				reply = map[string]any{"type": "error", "ref": req.Ref, "ok": false, "d": map[string]string{"message": msg}}
			} else if d, ok := replies[req.Type]; ok {
				reply["d"] = json.RawMessage(d)
			}
			_ = conn.WriteJSON(reply)
		}
	}))
	t.Cleanup(srv.Close)
	viper.Set("daemon", srv.URL)
	t.Cleanup(func() { viper.Set("daemon", nil) })
	t.Setenv("SHARKFIN_TOKEN", "test-token")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	return func(args ...string) (string, []string, error) {
		mu.Lock()
		asked = nil
		mu.Unlock()
		cmd := NewMentionGroupCmd()
		cmd.SilenceUsage, cmd.SilenceErrors = true, true // as the root command does
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(args)
		err := cmd.Execute()
		mu.Lock()
		defer mu.Unlock()
		return out.String(), asked, err
	}
}

func TestMentionGroupList(t *testing.T) {
	replies := map[string]string{"mention_group_list": `{"groups":[` + design + `,` + handle + `,` + ops + `]}`}
	run := setup(t, replies, nil)
	out, _, err := run("list")
	require.NoError(t, err)
	require.Equal(t, "GROUP    CREATED BY  MEMBERS\n@a-ops   -           -\n@design  alice       bob, carol\n", out)

	out, _, err = run("list", "--json")
	require.NoError(t, err)
	require.Equal(t, "["+design+","+ops+"]\n", out)

	replies["mention_group_list"] = `{"groups":[]}`
	out, _, err = run("list")
	require.NoError(t, err)
	require.Equal(t, "No mention groups.\n", out)
	out, _, err = run("list", "--json")
	require.NoError(t, err)
	require.Equal(t, "[]\n", out)
}

func TestMentionGroupChanges(t *testing.T) {
	run := setup(t, map[string]string{"mention_group_get": design, "mention_group_create": `{"id":1,"slug":"design"}`}, nil)
	const get = `mention_group_get {"slug":"design"}`
	for _, tc := range []struct {
		args  []string
		asked []string
		out   string
	}{
		{[]string{"create", "@design"}, []string{`mention_group_create {"slug":"design"}`}, "Created @design\n"},
		{[]string{"delete", "design"}, []string{get, `mention_group_delete {"slug":"design"}`}, "Deleted @design\n"},
		{[]string{"add-member", "design", "@bob"}, []string{get, `mention_group_add_member {"slug":"design","username":"bob"}`}, "Added @bob to @design\n"},
		{[]string{"remove-member", "@design", "bob"}, []string{get, `mention_group_remove_member {"slug":"design","username":"bob"}`}, "Removed @bob from @design\n"},
	} {
		out, asked, err := run(tc.args...)
		require.NoError(t, err, tc.args)
		require.Equal(t, tc.asked, asked)
		require.Equal(t, tc.out, out)
	}
	for _, args := range [][]string{{"create"}, {"create", "@"}, {"delete", " "}, {"add-member", "design"}, {"remove-member", "design", "@"}} {
		_, asked, err := run(args...)
		require.Error(t, err, args)
		require.Empty(t, asked, args)
	}
}

func TestMentionGroupLeavesRoleHandlesAlone(t *testing.T) {
	run := setup(t, map[string]string{"mention_group_get": handle}, nil)
	for _, args := range [][]string{{"delete", "sharkfin"}, {"add-member", "sharkfin", "bob"}, {"remove-member", "sharkfin", "bob"}} {
		_, asked, err := run(args...)
		require.ErrorContains(t, err, "sharkfin handle", args)
		require.Equal(t, []string{`mention_group_get {"slug":"sharkfin"}`}, asked)
	}
}

func TestMentionGroupRefused(t *testing.T) {
	run := setup(t, map[string]string{"mention_group_get": design},
		map[string]string{"mention_group_delete": "only the group creator can delete it"})
	out, _, err := run("delete", "design")
	require.EqualError(t, err, "only the group creator can delete it")
	require.Empty(t, out)

	t.Setenv("SHARKFIN_TOKEN", "wrong")
	_, _, err = run("list")
	require.ErrorContains(t, err, "401 Unauthorized")
}
