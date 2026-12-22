// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// hiddenNames exist, but tess may not see them. noName stands for a name that
// doesn't exist; every reply about a hidden name must equal the one about it.
var hiddenNames = []string{"kaz", "tim", "ops-agent"}

const noName = "nobody"

// managerPolicy also lets team t1 manage its channels, and kaz all of them.
var managerPolicy = strings.NewReplacer(
	`"write": ["team:t1", "group:agent-operations"]}`, `"write": ["team:t1", "group:agent-operations"], "manage": ["team:t1"]},
		{"channel": "t1-new*", "manage": ["team:t1"]},
		{"channel": "*", "manage": ["group:human"]}`,
).Replace(testerPolicyWith(""))

// sameReply checks that a reply about name is the one about noName.
func sameReply(t *testing.T, via, name, got, want string) {
	t.Helper()
	require.Equal(t, strings.ReplaceAll(want, noName, "X"), strings.ReplaceAll(got, name, "X"), "%s: %s must look like a free name", via, name)
}

type sentMessage struct {
	ID         int64    `json:"id"`
	Seq        int64    `json:"seq"`
	Unresolved []string `json:"unresolved_mentions"`
}

func (c credential) post(t *testing.T, path string, body any) (int, string) {
	t.Helper()
	b, err := json.Marshal(body)
	require.NoError(t, err)
	code, out, err := c.do(http.MethodPost, path, string(b))
	require.NoError(t, err)
	return code, out
}

// mentioned returns who the newest message in channel mentions, skipping the
// bot's notices about unattended handles.
func (s *signInServer) mentioned(channel string) []string {
	s.t.Helper()
	ch, err := s.store.GetChannelByName(channel)
	require.NoError(s.t, err)
	msgs, err := s.store.GetMessages(ch.ID, nil, nil, 10, nil)
	require.NoError(s.t, err)
	var newest domain.Message
	for _, m := range msgs {
		if m.From != domain.HandlesBotUsername && m.ID > newest.ID {
			newest = m
		}
	}
	require.NotZero(s.t, newest.ID)
	return newest.Mentions
}

func TestTester_ExplicitMentions(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		send := func(c credential, names ...string) sentMessage {
			code, body := c.post(t, "/api/v1/channels/t1-room/messages", map[string]any{"body": "hi", "mentions": names})
			require.Equal(t, http.StatusCreated, code, body)
			var m sentMessage
			require.NoError(t, json.Unmarshal([]byte(body), &m))
			return m
		}
		tess := s.person("tess")
		for _, name := range append([]string{noName}, append(hiddenNames, "ops-role", "ops-crew")...) {
			require.Equal(t, []string{name}, send(tess, name).Unresolved)
			require.Empty(t, s.mentioned("t1-room"), name)
		}
		require.Equal(t, []string{"kaz", noName, "tim"}, send(tess, "kaz", "t1-agent", noName, "tim").Unresolved, "in the order given")
		require.Equal(t, []string{"t1-agent"}, s.mentioned("t1-room"))
		require.Empty(t, send(tess, "t1-role").Unresolved)
		require.Equal(t, []string{"t1-agent"}, s.mentioned("t1-room"))
		require.Empty(t, send(tess, "mixed-crew").Unresolved)
		require.Equal(t, []string{"t1-agent"}, s.mentioned("t1-room"), "only the members tess can see")

		// Callers with the directory grant: unchanged.
		ops := s.byCert("ops-agent")
		require.Empty(t, send(ops, "kaz", "tim", "ops-crew", "t1-role").Unresolved)
		require.ElementsMatch(t, []string{"kaz", "tim", "ops-agent", "t1-agent"}, s.mentioned("t1-room"))
		require.Equal(t, []string{noName}, send(ops, noName).Unresolved)
	}, testerServer(""))
}

func TestTester_TextMentions(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		tess, ops := s.person("tess"), s.byCert("ops-agent")
		senders := func(c credential) map[string]func(text string) {
			ws, tool := c.ws(t), c.mcp(t)
			return map[string]func(string){
				"rest": func(text string) {
					code, body := c.post(t, "/api/v1/channels/t1-room/messages", map[string]any{"body": text})
					require.Equal(t, http.StatusCreated, code, body)
				},
				"ws": func(text string) {
					ok, body := ws.call("send_message", map[string]any{"channel": "t1-room", "body": text})
					require.True(t, ok, body)
				},
				"mcp": func(text string) {
					ok, body := tool("send_message", map[string]any{"channel": "t1-room", "message": text})
					require.True(t, ok, body)
				},
				"ask": func(text string) {
					code, body := c.post(t, "/api/v1/channels/t1-room/ask", map[string]any{
						"question": text, "options": []map[string]string{{"id": "A", "label": "yes"}, {"id": "B", "label": "no"}}})
					require.Equal(t, http.StatusCreated, code, body)
				},
			}
		}
		const text = "@kaz @tim @ops-agent @ops-role @ops-crew @t1-agent @nobody look"
		for via, send := range senders(tess) {
			send(text)
			require.Equal(t, []string{"t1-agent"}, s.mentioned("t1-room"), via)
			// No notice may say who holds a hidden role.
			ch, err := s.store.GetChannelByName("t1-room")
			require.NoError(t, err)
			msgs, err := s.store.GetMessages(ch.ID, nil, nil, 50, nil)
			require.NoError(t, err)
			for _, m := range msgs {
				require.NotContains(t, m.Body, "is held by ops-agent", via)
			}
		}
		ch, err := s.store.GetChannelByName("t1-room")
		require.NoError(t, err)
		require.NoError(t, s.store.AddChannelMember(ch.ID, s.identity("ops-agent").ID))
		for via, send := range senders(ops) {
			send("@kaz @tim @t1-agent @nobody look")
			require.ElementsMatch(t, []string{"kaz", "tim", "t1-agent"}, s.mentioned("t1-room"), via)
		}
	}, testerServer(""))
}

// A tester's answer still reaches whoever asked, but not others it names.
func TestTester_AnswerMentions(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		tess, ops := s.person("tess"), s.byCert("ops-agent")
		ask := func(c credential, extra map[string]any) string {
			req := map[string]any{"question": "ok?", "other": true,
				"options": []map[string]string{{"id": "A", "label": "yes"}, {"id": "B", "label": "no"}}}
			for k, v := range extra {
				req[k] = v
			}
			code, body := c.post(t, "/api/v1/channels/t1-room/ask", req)
			require.Equal(t, http.StatusCreated, code, body)
			var m sentMessage
			require.NoError(t, json.Unmarshal([]byte(body), &m))
			return "/api/v1/messages/" + strconv.FormatInt(m.ID, 10) + "/a2ui-respond"
		}
		answer := func(path string) {
			code, body := tess.post(t, path, map[string]any{"other_text": "ask @tim"})
			require.Less(t, code, 300, body)
		}
		// ops-agent is not in t1-room, so tess can't list it.
		answer(ask(ops, nil))
		require.Equal(t, []string{"ops-agent"}, s.mentioned("t1-room"))
		answer(ask(ops, map[string]any{"reply_to": []string{"kaz"}}))
		require.Equal(t, []string{"kaz"}, s.mentioned("t1-room"))
		// tess can't use her own question to reach kaz.
		answer(ask(tess, map[string]any{"reply_to": []string{"kaz"}}))
		require.NotContains(t, s.mentioned("t1-room"), "kaz")
	}, testerServer(""))
}

// soloPolicy adds channels that team t1 and kaz can read, but visitor, tim and
// ops-agent can't. tess sees visitor, who is in t1-room, but not the others.
var soloPolicy = strings.Replace(testerPolicyWith(""), `"channels": [`,
	`"channels": [{"channel": "solo-*", "read": ["team:t1", "group:human"], "write": ["team:t1", "group:human"]},`, 1)

// The note about mentions that can't read the channel must not tell that a
// hidden person exists, nor that a group has hidden members.
func TestTester_UnreadableMentions(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		// kaz can read tess's channel but isn't in it, so tess can't see kaz.
		for channel, member := range map[string]string{"solo-tess": "tess", "solo-kaz": "kaz"} {
			_, err := s.store.CreateChannel(channel, true, []string{s.identity(member).ID}, "channel")
			require.NoError(t, err)
		}
		crew, err := s.store.CreateMentionGroup("solo-crew", s.identity("ops-agent").ID)
		require.NoError(t, err)
		for _, name := range []string{"visitor", "kaz"} {
			require.NoError(t, s.store.AddMentionGroupMember(crew, s.identity(name).ID))
		}
		unreadable := func(body string) []string {
			var m struct {
				Names []string `json:"unreadable_mentions"`
			}
			require.NoError(t, json.Unmarshal([]byte(body), &m), body)
			return m.Names
		}
		senders := func(c credential, channel string) map[string]func(name string) []string {
			ws, tool := c.ws(t), c.mcp(t)
			rest := func(req map[string]any) []string {
				code, body := c.post(t, "/api/v1/channels/"+channel+"/messages", req)
				require.Equal(t, http.StatusCreated, code, body)
				return unreadable(body)
			}
			return map[string]func(string) []string{
				"rest":      func(name string) []string { return rest(map[string]any{"body": "@" + name + " look"}) },
				"rest list": func(name string) []string { return rest(map[string]any{"body": "look", "mentions": []string{name}}) },
				"ws": func(name string) []string {
					ok, body := ws.call("send_message", map[string]any{"channel": channel, "body": "@" + name + " look"})
					require.True(t, ok, body)
					return unreadable(body)
				},
				"mcp": func(name string) []string {
					ok, body := tool("send_message", map[string]any{"channel": channel, "message": "@" + name + " look"})
					require.True(t, ok, body)
					_, list, found := strings.Cut(body, "\nunreadable_mentions: ")
					if !found {
						return nil
					}
					list, _, _ = strings.Cut(list, " (")
					return strings.Split(list, ", ")
				},
			}
		}

		for via, send := range senders(s.person("kaz"), "solo-kaz") {
			require.Equal(t, []string{"tim"}, send("tim"), via)
			require.Empty(t, send("solo-crew"), "%s: kaz can read it", via)
		}
		for via, send := range senders(s.person("tess"), "solo-tess") {
			want := send(noName)
			for _, name := range append([]string{"ops-role", "ops-crew"}, hiddenNames...) {
				require.Equal(t, want, send(name), "%s: %s must look like a free name", via, name)
			}
			require.Equal(t, []string{"visitor"}, send("visitor"), via)
			require.Equal(t, []string{"solo-crew"}, send("solo-crew"), "%s: only the member tess can see counts", via)
		}
	}, teamsServer(soloPolicy))
}

func TestTester_MentionGroupCreate(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		creators := func(c credential) map[string]func(slug string) (bool, string) {
			ws, tool := c.ws(t), c.mcp(t)
			return map[string]func(string) (bool, string){
				"ws": func(slug string) (bool, string) {
					return ws.call("mention_group_create", map[string]string{"slug": slug})
				},
				"mcp": func(slug string) (bool, string) { return tool("mention_group_create", map[string]any{"slug": slug}) },
			}
		}
		for via, create := range creators(s.person("tess")) {
			ok, want := create(noName)
			require.False(t, ok, "%s: tess must not take a free name", via)
			require.Contains(t, want, "permission denied", via)
			for _, name := range append([]string{"t1-agent", "ops-crew"}, hiddenNames...) {
				ok, got := create(name)
				require.False(t, ok, "%s: %s", via, name)
				sameReply(t, via, name, got, want)
			}
		}
		_, err := s.store.GetMentionGroup(noName)
		require.Error(t, err, "no group was made")

		for via, create := range creators(s.byCert("ops-agent")) {
			ok, body := create("release-" + via)
			require.True(t, ok, "%s: %s", via, body)
			ok, body = create("tim")
			require.False(t, ok, via)
			require.Contains(t, body, "slug conflicts with existing username", via)
		}
	}, testerServer(""))
}

func TestTester_ChannelInvite(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		inviters := func(c credential) map[string]func(name string) (bool, string) {
			ws, tool := c.ws(t), c.mcp(t)
			return map[string]func(string) (bool, string){
				"ws": func(name string) (bool, string) {
					return ws.call("channel_invite", map[string]string{"channel": "t1-new", "username": name})
				},
				"mcp": func(name string) (bool, string) {
					return tool("channel_invite", map[string]any{"channel": "t1-new", "username": name})
				},
			}
		}
		tess := s.person("tess")
		id, err := s.store.CreateChannel("t1-new", false, []string{s.identity("tess").ID, s.identity("kaz").ID}, "channel")
		require.NoError(t, err)
		// kaz is in the channel, so tess sees kaz but still not the others.
		hidden := []string{"tim", "ops-agent"}
		isMember := func(name string) bool {
			ok, err := s.store.IsChannelMember(id, s.identity(name).ID)
			require.NoError(t, err)
			return ok
		}
		for via, invite := range inviters(tess) {
			ok, want := invite(noName)
			require.False(t, ok, via)
			require.Contains(t, want, "user not found", via)
			for _, name := range hidden {
				ok, got := invite(name)
				require.False(t, ok, "%s: tess must not add %s", via, name)
				sameReply(t, via, name, got, want)
				require.False(t, isMember(name), "%s: %s", via, name)
			}
			ok, body := invite(map[string]string{"ws": "t1-agent", "mcp": "visitor"}[via])
			require.True(t, ok, "%s: %s", via, body)
		}

		// People and agents with the directory grant can add anyone.
		for via, invite := range inviters(s.person("kaz")) {
			name := map[string]string{"ws": "tim", "mcp": "t2-agent"}[via]
			ok, body := invite(name)
			require.True(t, ok, "%s: %s", via, body)
			require.True(t, isMember(name), via)
		}
	}, teamsServer(managerPolicy))
}

func TestTester_ChannelCreateMembers(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		require.NoError(t, s.store.SetUserRole("tess", "admin"))
		create := func(c credential, channel string, members ...string) (int, string) {
			return c.post(t, "/api/v1/channels", map[string]any{"name": channel, "public": true, "members": members})
		}
		tess := s.person("tess")
		ws, tool := tess.ws(t), tess.mcp(t)
		// Same answer with and without the right to make the channel.
		for _, channel := range []string{"t1-new", "elsewhere"} {
			code, want := create(tess, channel, noName)
			require.Equal(t, http.StatusBadRequest, code, want)
			require.Contains(t, want, "user not found")
			_, wantWS := ws.call("channel_create", map[string]any{"name": channel, "members": []string{noName}})
			_, wantMCP := tool("channel_create", map[string]any{"name": channel, "members": []string{noName}})
			for _, name := range hiddenNames {
				gotCode, got := create(tess, channel, "t1-agent", name)
				require.Equal(t, code, gotCode, "%s in %s: %s", name, channel, got)
				sameReply(t, "rest", name, got, want)
				_, got = ws.call("channel_create", map[string]any{"name": channel, "members": []string{name}})
				sameReply(t, "ws", name, got, wantWS)
				_, got = tool("channel_create", map[string]any{"name": channel, "members": []string{name}})
				sameReply(t, "mcp", name, got, wantMCP)
			}
			_, err := s.store.GetChannelByName(channel)
			require.Error(t, err, "%s was not made", channel)
		}
		code, body := create(tess, "t1-new", "t1-agent")
		require.Equal(t, http.StatusCreated, code, body)

		code, body = create(s.person("kaz"), "all-hands", "tim", "ops-agent", "tess")
		require.Equal(t, http.StatusCreated, code, body)
	}, teamsServer(managerPolicy))
}

// Who may act on a card is checked by name too.
func TestTester_CardFor(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		card := `[{"version":"1.0","createSurface":{"surfaceId":"s","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Text","text":"hi"}]}}]`
		send := func(c credential, name string) (int, string) {
			return c.post(t, "/api/v1/channels/t1-room/messages", map[string]any{"body": "hi", "a2ui": json.RawMessage(card), "for": []string{name}})
		}
		tess := s.person("tess")
		wantCode, want := send(tess, noName)
		require.Equal(t, http.StatusBadRequest, wantCode, want)
		require.Contains(t, want, "unknown user")
		for _, name := range hiddenNames {
			code, got := send(tess, name)
			require.Equal(t, wantCode, code, "%s: %s", name, got)
			sameReply(t, "rest", name, got, want)
		}
		code, body := send(tess, "t1-agent")
		require.Equal(t, http.StatusCreated, code, body)
		code, body = send(s.byCert("ops-agent"), "tim")
		require.Equal(t, http.StatusCreated, code, body)
	}, testerServer(""))
}

// Closing one's own question in somebody's name must not tell whether they exist.
func TestTester_ResolvedBy(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		tess := s.person("tess")
		code, body := tess.post(t, "/api/v1/channels/t1-room/ask", map[string]any{"question": "ok?",
			"options": []map[string]string{{"id": "A", "label": "yes"}, {"id": "B", "label": "no"}}})
		require.Equal(t, http.StatusCreated, code, body)
		var m sentMessage
		require.NoError(t, json.Unmarshal([]byte(body), &m))
		resolve := func(name string) (int, string) {
			return tess.post(t, "/api/v1/messages/"+strconv.FormatInt(m.ID, 10)+"/a2ui-resolve",
				map[string]any{"summary": "done", "resolved_by": name, "silent": false})
		}
		wantCode, want := resolve(noName)
		require.Equal(t, http.StatusBadRequest, wantCode, want)
		require.Contains(t, want, "unknown user")
		for _, name := range hiddenNames {
			code, got := resolve(name)
			require.Equal(t, wantCode, code, "%s: %s", name, got)
			sameReply(t, "rest", name, got, want)
		}
		code, body = resolve("t1-agent")
		require.Less(t, code, 300, body)
	}, testerServer(""))
}

// groupCallers returns ways to call a mention group operation. args holds slug
// and, for member changes, username.
func (c credential) groupCallers(t *testing.T) map[string]func(op string, args map[string]any) (bool, string) {
	ws, tool := c.ws(t), c.mcp(t)
	return map[string]func(string, map[string]any) (bool, string){
		"ws":  func(op string, args map[string]any) (bool, string) { return ws.call(op, args) },
		"mcp": tool,
	}
}

func TestTester_MentionGroupManage(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		members := func(slug string) []string {
			g, err := s.store.GetMentionGroup(slug)
			require.NoError(t, err)
			return g.Members
		}
		ops := []string{"mention_group_delete", "mention_group_add_member", "mention_group_remove_member"}
		for via, call := range s.person("tess").groupCallers(t) {
			for _, op := range ops {
				ok, want := call(op, map[string]any{"slug": noName, "username": "t1-agent"})
				require.False(t, ok, "%s %s", via, op)
				require.Contains(t, want, "mention group not found", "%s %s", via, op)
				for _, slug := range append([]string{"ops-crew", "ops-role"}, hiddenNames...) {
					ok, got := call(op, map[string]any{"slug": slug, "username": "t1-agent"})
					require.False(t, ok, "%s %s: %s", via, op, slug)
					sameReply(t, via+" "+op, slug, got, want)
				}
				// Groups tess can see still say why.
				ok, got := call(op, map[string]any{"slug": "mixed-crew", "username": "t1-agent"})
				require.False(t, ok, "%s %s", via, op)
				require.Contains(t, got, "only the group creator", "%s %s", via, op)
			}

			// In a group of tess's own, hidden people don't exist, member or not.
			slug := "tess-crew-" + via
			id, err := s.store.CreateMentionGroup(slug, s.identity("tess").ID)
			require.NoError(t, err)
			for _, name := range []string{"kaz", "t1-agent"} {
				require.NoError(t, s.store.AddMentionGroupMember(id, s.identity(name).ID))
			}
			for _, op := range ops[1:] {
				ok, want := call(op, map[string]any{"slug": slug, "username": noName})
				require.False(t, ok, "%s %s", via, op)
				require.Contains(t, want, "user not found", "%s %s", via, op)
				for _, name := range hiddenNames {
					ok, got := call(op, map[string]any{"slug": slug, "username": name})
					require.False(t, ok, "%s %s: %s", via, op, name)
					sameReply(t, via+" "+op, name, got, want)
				}
			}
			require.ElementsMatch(t, []string{"kaz", "t1-agent"}, members(slug), via)
			ok, body := call("mention_group_add_member", map[string]any{"slug": slug, "username": "visitor"})
			require.True(t, ok, "%s: %s", via, body)
			ok, body = call("mention_group_remove_member", map[string]any{"slug": slug, "username": "t1-agent"})
			require.True(t, ok, "%s: %s", via, body)
			require.ElementsMatch(t, []string{"kaz", "visitor"}, members(slug), via)
			ok, body = call("mention_group_delete", map[string]any{"slug": slug})
			require.True(t, ok, "%s: %s", via, body)
		}

		// Callers with the directory grant: unchanged.
		for via, call := range s.person("kaz").groupCallers(t) {
			for _, op := range ops {
				ok, body := call(op, map[string]any{"slug": "ops-crew", "username": "tim"})
				require.False(t, ok, "%s %s", via, op)
				require.Contains(t, body, "only the group creator", "%s %s", via, op)
			}
		}
		for via, call := range s.byCert("ops-agent").groupCallers(t) {
			for _, op := range ops[1:] {
				ok, body := call(op, map[string]any{"slug": "ops-crew", "username": "tim"})
				require.True(t, ok, "%s %s: %s", via, op, body)
			}
			ok, body := call("mention_group_add_member", map[string]any{"slug": "ops-role", "username": "tim"})
			require.False(t, ok, via)
			require.Contains(t, body, "exclusive handle", via)
		}
	}, testerServer(""))
}

// handleCallers returns ways to claim or release a handle. The REST reply
// includes the status code.
func (c credential) handleCallers(t *testing.T) map[string]func(op, slug string) (bool, string) {
	ws, tool := c.ws(t), c.mcp(t)
	return map[string]func(string, string) (bool, string){
		"rest": func(op, slug string) (bool, string) {
			code, body := c.post(t, "/api/v1/handles/"+slug+"/"+op, nil)
			return code == http.StatusOK, strconv.Itoa(code) + " " + body
		},
		"ws":  func(op, slug string) (bool, string) { return ws.call("handle_"+op, map[string]any{"handle": slug}) },
		"mcp": func(op, slug string) (bool, string) { return tool("handle_"+op, map[string]any{"handle": slug}) },
	}
}

func TestTester_HandleClaimRelease(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		// Names tess may claim, but which hidden people already use.
		_, err := s.store.UpsertIdentity("sub-own-user", "own-user", "own-user", "user", "user")
		require.NoError(t, err)
		_, err = s.store.CreateMentionGroup("own-crew", s.identity("kaz").ID)
		require.NoError(t, err)

		for via, call := range s.person("tess").handleCallers(t) {
			for op, reason := range map[string]string{"claim": "not allowed to claim", "release": "mention group not found"} {
				ok, want := call(op, noName)
				require.False(t, ok, "%s %s", via, op)
				require.Contains(t, want, reason, "%s %s", via, op)
				for _, name := range append([]string{"ops-role", "ops-crew"}, hiddenNames...) {
					ok, got := call(op, name)
					require.False(t, ok, "%s %s: %s", via, op, name)
					sameReply(t, via+" "+op, name, got, want)
				}
			}
			_, denied := call("claim", noName)
			for _, name := range []string{"own-user", "own-crew"} {
				ok, got := call("claim", name)
				require.False(t, ok, "%s: %s", via, name)
				sameReply(t, via, name, got, denied)
			}
			// A handle that tess may claim looks free when a hidden person has it.
			held, free := "own-held-"+via, "own-free-"+via
			id, err := s.store.CreateMentionGroupWithMode(held, s.identity("kaz").ID, domain.MentionGroupModeExclusive)
			require.NoError(t, err)
			require.NoError(t, s.store.AddMentionGroupMember(id, s.identity("kaz").ID))
			ok, want := call("claim", free)
			require.True(t, ok, "%s: %s", via, want)
			ok, got := call("claim", held)
			require.True(t, ok, "%s: %s", via, got)
			require.Equal(t, strings.ReplaceAll(want, free, "X"), strings.ReplaceAll(got, held, "X"), via)
			ok, body := call("release", free)
			require.True(t, ok, "%s: %s", via, body)

			// Handles tess can see still say why.
			ok, got = call("release", "t1-role")
			require.False(t, ok, via)
			require.Contains(t, got, "only the current holder", via)
		}

		// Callers with the directory grant: unchanged.
		for via, call := range s.person("kaz").handleCallers(t) {
			for _, want := range []struct{ op, slug, reason string }{
				{"claim", "tim", "conflicts with existing username"},
				{"claim", "ops-crew", domain.ErrMentionGroupNotExclusive.Error()},
				{"claim", "ops-role", "not allowed to claim"},
				{"release", "ops-crew", domain.ErrMentionGroupNotExclusive.Error()},
				{"release", "ops-role", "only the current holder"},
				{"release", "tim", "mention group not found"},
			} {
				ok, body := call(want.op, want.slug)
				require.False(t, ok, "%s %s %s", via, want.op, want.slug)
				require.Contains(t, body, want.reason, "%s %s %s", via, want.op, want.slug)
			}
		}
	}, testerServer(`, "handles": [{"handle": "own-*", "claim": ["tess"]}]`))
}
