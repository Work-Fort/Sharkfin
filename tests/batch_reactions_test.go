// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/stretchr/testify/require"

	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const batchReactionsPath = "/api/v1/messages/reactions/batch"

// batchPolicy hides the public channel vault from everybody but ada and mia. Its
// rules don't let eve read at all.
const batchPolicy = `{
	"groups": {"super_admin": ["sam"]},
	"channels": [
		{"channel": "desig[n]", "read": ["*"], "write": ["*"]},
		{"channel": "secre[t]", "read": ["*"], "write": ["*"]},
		{"channel": "dm-*", "read": ["*"], "write": ["*"]},
		{"channel": "vaul[t]", "read": ["ada", "mia"], "write": ["ada", "mia"]}
	],
	"dms": [{"from": ["*"], "to": ["*"]}],
	"sharkfin": [{"id": "chat", "principals": ["ada", "bob", "mia"], "capabilities": ["sharkfin:channel:read", "sharkfin:message:send"]}]
}`

// batch sends a raw body. Every answer must stay out of caches.
func (f *cmFixture) batch(who, body string) (int, string) {
	f.t.Helper()
	resp, out := f.request(who, http.MethodPost, batchReactionsPath, "application/json", []byte(body), nil)
	require.Equal(f.t, "private, no-store", resp.Header.Get("Cache-Control"), "status %d", resp.StatusCode)
	return resp.StatusCode, strings.TrimSpace(string(out))
}

func idsBody(ids ...int64) string {
	raw, _ := json.Marshal(map[string][]int64{"message_ids": ids})
	return string(raw)
}

// batchOK returns the entries and the whole answer.
func (f *cmFixture) batchOK(who string, ids ...int64) ([]*sharkfinv1.ListReactionsResponse, string) {
	f.t.Helper()
	code, out := f.batch(who, idsBody(ids...))
	require.Equal(f.t, http.StatusOK, code, out)
	var res sharkfinv1.BatchListReactionsResponse
	require.NoError(f.t, wire.Unmarshal([]byte(out), &res))
	return res.GetMessages(), out
}

func answeredIDs(list []*sharkfinv1.ListReactionsResponse) []int64 {
	out := []int64{}
	for _, m := range list {
		out = append(out, m.GetMessageId())
	}
	return out
}

func (f *cmFixture) say(channel int64, who, body string) int64 {
	f.t.Helper()
	id, _, err := f.store.SendMessage(channel, f.ids[who], body, nil, nil, nil)
	require.NoError(f.t, err)
	return id
}

func (f *cmFixture) react(id int64, who, emoji string) {
	f.t.Helper()
	_, err := f.store.AddReaction(id, f.ids[who], emoji)
	require.NoError(f.t, err)
}

func TestBatchListReactions(t *testing.T) {
	forEachPolicyMode(t, func(t *testing.T, dsn, unified string) {
		f := newCMFixture(t, dsn, func(t *testing.T, store domain.Store, _ *pkgdaemon.ServerConfig) {
			_, err := store.SavePolicyRevision(batchPolicy, "test", "")
			require.NoError(t, err)
			require.NoError(t, store.SetSetting(domain.SettingPolicyUnified, unified))
		})
		design, err := f.store.GetChannelByRef("design")
		require.NoError(t, err)
		private, err := f.store.CreateChannel("secret", false, []string{f.ids["ada"]}, "channel")
		require.NoError(t, err)
		hidden, err := f.store.CreateChannel("vault", true, []string{f.ids["ada"], f.ids["bob"]}, "channel")
		require.NoError(t, err)
		dmName, _, err := f.store.OpenDM(f.ids["ada"], f.ids["mia"], "mia")
		require.NoError(t, err)
		dm, err := f.store.GetChannelByRef(dmName)
		require.NoError(t, err)

		first, second, plain := f.say(design.ID, "ada", "one"), f.say(design.ID, "ada", "two"), f.say(design.ID, "ada", "three")
		f.react(first, "ada", "👍")
		f.react(first, "bob", "👍")
		f.react(second, "bob", "🚀")
		unreadable := map[string]int64{
			"private": f.say(private, "ada", "p"),
			"hidden":  f.say(hidden, "ada", "h"),
			"dm":      f.say(dm.ID, "ada", "d"),
		}
		for _, id := range unreadable {
			f.react(id, "ada", "👀")
		}
		const missing = int64(1) << 53 // no number in a double can be mistaken for it

		// Each entry is what the route for one message answers.
		list, _ := f.batchOK("bob", second, first, second, plain, first)
		require.Equal(t, []int64{second, first, plain}, answeredIDs(list), "each once, in the order asked")
		for _, m := range list {
			var one sharkfinv1.ListReactionsResponse
			require.NoError(t, wire.Unmarshal(f.must("bob", http.MethodGet, fmt.Sprintf("/api/v1/messages/%d/reactions", m.GetMessageId()), "", http.StatusOK), &one))
			require.Equal(t, one.String(), m.String())
		}
		require.Equal(t, []string{"ada", "bob"}, list[1].GetReactions()[0].GetUsers())
		require.Empty(t, list[2].GetReactions())

		// None of the unreadable ones shows, and nothing tells them from a missing one.
		_, alone := f.batchOK("bob", first)
		_, none := f.batchOK("bob", missing)
		require.JSONEq(t, `{"messages":[]}`, none)
		for what, id := range unreadable {
			_, out := f.batchOK("bob", id)
			require.Equal(t, none, out, what)
			_, out = f.batchOK("bob", id, first, missing)
			require.Equal(t, alone, out, what)
			list, _ = f.batchOK("ada", id)
			require.Equal(t, []int64{id}, answeredIDs(list), "ada reads %s", what)
		}

		for what, body := range map[string]string{"empty list": idsBody([]int64{}...), "no list": `{}`} {
			code, out := f.batch("bob", body)
			require.Equal(t, http.StatusOK, code, what)
			require.JSONEq(t, `{"messages":[]}`, out, what)
		}
		for what, body := range map[string]string{
			"zero": idsBody(first, 0), "negative": idsBody(-1), "no JSON": `[`, "unknown field": `{"message_ids":[],"channel":"design"}`,
		} {
			code, out := f.batch("bob", body)
			require.Equal(t, http.StatusBadRequest, code, "%s: %s", what, out)
		}

		f.checkBatchVectors("bob", first, unreadable["private"], missing)

		// Without a sign-in, or without "history", also for a message in reach.
		f.tokens["nobody"] = "wrong"
		code, _ := f.batch("nobody", idsBody(first))
		require.Equal(t, http.StatusUnauthorized, code)
		if unified == "false" {
			code, out := f.batch("eve", idsBody(first))
			require.Equal(t, http.StatusOK, code, out)
		}
		eve, err := f.store.GetIdentityByUsername("eve")
		require.NoError(t, err)
		// The policy's groups set the role at sign-in.
		require.NoError(t, f.store.RevokePermission(eve.Role, "history"))
		code, out := f.batch("eve", idsBody(first))
		require.Equal(t, http.StatusForbidden, code, out)
		require.Contains(t, out, "history")
	})
}

// checkBatchVectors runs the vectors of Proto's contract-tests. Their readable
// messages are readable here, their unreadable ones hidden, others missing.
func (f *cmFixture) checkBatchVectors(who string, readable, hidden, missing int64) {
	f.t.Helper()
	dir, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/Work-Fort/Proto").Output()
	require.NoError(f.t, err)
	raw, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(dir)), "contract-tests", "sharkfin_batch_list_reactions.json"))
	require.NoError(f.t, err)
	var v struct {
		Requests []struct {
			ID   string
			Body json.RawMessage
		}
		IDCounts []struct {
			ID     string
			Count  int
			Same   bool
			Status int
		} `json:"id_counts"`
		InvalidRequests []struct {
			ID   string
			Body json.RawMessage
		} `json:"invalid_requests"`
		Reads []struct {
			ID         string
			MessageIDs []string `json:"message_ids"`
			Messages   map[string]bool
			Answered   []string
		}
	}
	require.NoError(f.t, json.Unmarshal(raw, &v))
	require.NotEmpty(f.t, v.Requests)
	require.NotEmpty(f.t, v.IDCounts)
	require.NotEmpty(f.t, v.InvalidRequests)
	require.NotEmpty(f.t, v.Reads)
	for _, r := range v.Requests {
		code, out := f.batch(who, string(r.Body))
		require.Equal(f.t, http.StatusOK, code, "%s: %s", r.ID, out)
	}
	for _, c := range v.IDCounts {
		ids := make([]int64, c.Count)
		for i := range ids {
			ids[i] = readable
			if !c.Same {
				ids[i] = missing + int64(i)
			}
		}
		code, out := f.batch(who, idsBody(ids...))
		require.Equal(f.t, c.Status, code, "%s: %s", c.ID, out)
	}
	for _, r := range v.InvalidRequests {
		code, out := f.batch(who, string(r.Body))
		require.Equal(f.t, http.StatusBadRequest, code, "%s: %s", r.ID, out)
	}
	for _, r := range v.Reads {
		// Readable messages of a vector are made here, so that each is its own.
		real := map[string]int64{}
		for _, id := range r.MessageIDs {
			can, exists := r.Messages[id]
			switch {
			case real[id] != 0:
			case can:
				ch, err := f.store.GetChannelByRef("design")
				require.NoError(f.t, err)
				real[id] = f.say(ch.ID, "ada", "vector "+id)
			case exists:
				real[id] = hidden
			default:
				n, err := strconv.ParseInt(id, 10, 64)
				require.NoError(f.t, err)
				real[id] = missing + n
			}
		}
		of := func(ids []string) []int64 {
			out := []int64{}
			for _, id := range ids {
				out = append(out, real[id])
			}
			return out
		}
		list, _ := f.batchOK(who, of(r.MessageIDs)...)
		got, want := answeredIDs(list), of(r.Answered)
		slices.Sort(got)
		slices.Sort(want)
		require.Equal(f.t, want, got, r.ID)
	}
}

// A batch shows the name of a team's emoji only to the team, and no name
// without emoji:use.
func TestBatchListReactionsHidesCustomEmojis(t *testing.T) {
	forEachDSN(t, func(t *testing.T, dsn string) {
		f, _ := teamFixture(t, dsn)
		id := f.teamEmoji("ada", crewID, "hush")
		f.post("ada", `{"body":"Ready"}`)
		f.syms["cm_hush"] = id
		f.reaction("ada", "cm_hush")
		msgID, err := strconv.ParseInt(f.syms["m41"], 10, 64)
		require.NoError(t, err)
		_, out := f.batchOK("liz", msgID)
		require.Contains(t, out, ":hush:")
		require.Contains(t, out, id)
		for _, who := range []string{"bob", "sam", "eve"} {
			_, out := f.batchOK(who, msgID)
			require.Contains(t, out, `"emoji":":emoji:"`, who)
			require.NotContains(t, out, "hush", who)
			require.NotContains(t, out, id, who)
		}
	})
}
