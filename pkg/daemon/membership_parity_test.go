// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// parityTransports are the ways to read a channel's history and to post to it.
// Each returns whether it worked, and the answer or the error.
var parityTransports = []struct {
	name string
	read func(e *parityEnv, who, ch string) (bool, string)
	send func(e *parityEnv, who, ch string) (bool, string)
}{
	{
		"rest",
		func(e *parityEnv, who, ch string) (bool, string) { return e.http(who, "GET", ch, "", http.StatusOK) },
		func(e *parityEnv, who, ch string) (bool, string) {
			return e.http(who, "POST", ch, `{"body":"hi"}`, http.StatusCreated)
		},
	},
	{
		"ws",
		func(e *parityEnv, who, ch string) (bool, string) {
			return e.call(e.conn(who), "history", map[string]any{"channel": ch})
		},
		func(e *parityEnv, who, ch string) (bool, string) {
			return e.call(e.conn(who), "send_message", map[string]any{"channel": ch, "body": "hi"})
		},
	},
	{
		"mcp",
		func(e *parityEnv, who, ch string) (bool, string) {
			return e.tool(who, e.mcp.handleHistory, map[string]any{"channel": ch})
		},
		func(e *parityEnv, who, ch string) (bool, string) {
			return e.tool(who, e.mcp.handleSendMessage, map[string]any{"channel": ch, "message": "hi"})
		},
	},
}

type parityEnv struct {
	*provisionEnv
	conns map[string]*websocket.Conn
}

func (e *parityEnv) conn(who string) *websocket.Conn {
	e.t.Helper()
	if e.conns[who] == nil {
		e.conns[who] = e.dial(who)
	}
	return e.conns[who]
}

func (e *parityEnv) http(who, method, ch, body string, want int) (bool, string) {
	e.t.Helper()
	req := httptest.NewRequest(method, "/api/v1/channels/"+ch+"/messages", strings.NewReader(body))
	req = req.WithContext(auth.ContextWithIdentity(req.Context(), e.identity(who)))
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	if rec.Code != want {
		require.Contains(e.t, []int{http.StatusForbidden, http.StatusConflict}, rec.Code, rec.Body.String())
	}
	return rec.Code == want, rec.Body.String()
}

// parityModes returns the policies the matrix runs under. All of them let
// person-one, person-two, stranger and root into public channels, and builder
// (who may connect, for a channel that isn't here) into none. The first three also grant every private channel and DM to all
// four, so there only membership keeps anyone out.
func parityModes(channels []string) map[string]string {
	const (
		everyone = `["person-one", "person-two", "stranger", "root"]`
		grant    = `{"channel": %q, "read": ` + everyone + `, "write": ` + everyone + `}`
		doc      = `{"groups": {"super_admin": ["root"]}, "channels": [{"channel": "elsewhere", "read": ["builder"]}, %s]%s}`
	)
	var explicit []string
	for _, ch := range channels {
		explicit = append(explicit, fmt.Sprintf(grant, ch))
	}
	return map[string]string{
		"no policy":      "",
		"wildcard rule":  fmt.Sprintf(doc, fmt.Sprintf(grant, "*"), ""),
		"explicit rules": fmt.Sprintf(doc, strings.Join(explicit, ","), ""),
		// Members need a rule of their own in private channels.
		"public_channels_always": fmt.Sprintf(doc,
			`{"channel": "*", "read": ["person-one", "person-two"], "write": ["person-one", "person-two"]}`,
			`, "public_channels_always": {"read": `+everyone+`, "write": `+everyone+`}`),
	}
}

func newParityEnv(t *testing.T, e *provisionEnv, mode string) (*parityEnv, map[string]*domain.Channel) {
	t.Helper()
	channels := map[string]*domain.Channel{}
	add := func(name string, public bool, access *domain.ChannelAccess, members ...string) {
		var ids []string
		for _, who := range members {
			ids = append(ids, e.ids[who])
		}
		id, err := e.store.CreateChannel(name, public, ids, "channel")
		require.NoError(t, err)
		if access != nil {
			require.NoError(t, e.store.SetChannelProvisioning(id, *access, ""))
		}
		channels[name] = nil
	}
	add("open", true, nil, "person-one")
	// stranger is a member, but not in the team.
	add("team", false, &domain.ChannelAccess{Audience: domain.AudienceTeam, TeamID: "team-a"}, "person-one", "stranger")
	add("named", false, &domain.ChannelAccess{Audience: domain.AudienceMembers}, "person-one")
	add("private", false, nil, "person-one")
	add("private-root", false, nil, "person-one", "root")
	add("archived", false, nil, "person-one")
	dm, _, err := e.store.OpenDM(e.ids["person-one"], e.ids["person-two"], "person-two")
	require.NoError(t, err)

	names := []string{dm}
	for name := range channels {
		names = append(names, name)
	}
	for _, name := range names {
		ch, err := e.store.GetChannelByName(name)
		require.NoError(t, err)
		_, _, err = e.store.SendMessage(ch.ID, e.ids["person-one"], "whisper", nil, nil, nil)
		require.NoError(t, err)
		if name == dm {
			name = "dm"
		}
		channels[name] = ch
	}
	_, err = e.store.SetChannelArchived(channels["archived"].ID, true, "person-one")
	require.NoError(t, err)

	raw, ok := parityModes(names)[mode]
	require.True(t, ok, mode)
	if raw == "" {
		e.rel.SetPolicy(nil, nil)
	} else {
		pol, err := policy.Parse([]byte(raw))
		require.NoError(t, err)
		e.rel.SetPolicy(pol, []byte(raw))
	}
	return &parityEnv{provisionEnv: e, conns: map[string]*websocket.Conn{}}, channels
}

// REST, WebSocket and MCP must agree on who may read a channel and post to it.
func TestMembershipParity(t *testing.T) {
	participant := errJoinNotParticipant.Error()
	cases := []struct {
		name, channel, who string
		read, send         bool
		// why is in the refusals, unless the policy refuses first.
		why        string
		needPolicy bool
	}{
		{name: "open, granted non-member", channel: "open", who: "stranger", read: true, send: true},
		{name: "open, denied non-member", channel: "open", who: "builder", why: "by policy", needPolicy: true},
		{name: "open, member", channel: "open", who: "person-one", read: true, send: true},

		{name: "team, teammate who hasn't joined", channel: "team", who: "person-two", read: true, send: true},
		{name: "team, teammate and member", channel: "team", who: "person-one", read: true, send: true},
		{name: "team, member outside the team", channel: "team", who: "stranger", why: "by policy"},
		{name: "team, super admin outside the team", channel: "team", who: "root", read: true, why: "by policy"},

		{name: "named members, non-member", channel: "named", who: "stranger", why: participant},
		{name: "named members, member", channel: "named", who: "person-one", read: true, send: true},

		{name: "private, non-member", channel: "private", who: "stranger", why: participant},
		{name: "private, member", channel: "private", who: "person-one", read: true, send: true},
		{name: "private, super admin non-member", channel: "private", who: "root", read: true, why: participant},
		{name: "private, super admin member", channel: "private-root", who: "root", read: true, send: true},

		{name: "archived private, non-member", channel: "archived", who: "stranger", why: participant},
		{name: "archived private, member", channel: "archived", who: "person-one", read: true, why: domain.ErrChannelArchived.Error()},

		{name: "dm, non-participant", channel: "dm", who: "stranger", why: participant},
		{name: "dm, super admin non-participant", channel: "dm", who: "root", why: participant},
		{name: "dm, participant", channel: "dm", who: "person-two", read: true, send: true},
	}
	for mode := range parityModes(nil) {
		t.Run(mode, func(t *testing.T) {
			eachProvisionStore(t, func(t *testing.T, pe *provisionEnv) {
				e, channels := newParityEnv(t, pe, mode)
				for _, c := range cases {
					if c.needPolicy && mode == "no policy" {
						continue
					}
					ch := channels[c.channel]
					count := func() int {
						msgs, err := e.store.GetMessages(ch.ID, nil, nil, 200, nil)
						require.NoError(t, err)
						return len(msgs)
					}
					for _, tr := range parityTransports {
						t.Run(c.name+"/"+tr.name, func(t *testing.T) {
							refused := func(answer string) {
								t.Helper()
								require.NotContains(t, answer, "whisper")
								if mode == "public_channels_always" && !strings.Contains(answer, c.why) {
									require.Contains(t, answer, "by policy")
									return
								}
								require.Contains(t, answer, c.why)
							}

							ok, answer := tr.read(e, c.who, ch.Name)
							require.Equal(t, c.read, ok, "read: %s", answer)
							if ok {
								require.Contains(t, answer, "whisper")
							} else {
								refused(answer)
							}

							before := count()
							ok, answer = tr.send(e, c.who, ch.Name)
							require.Equal(t, c.send, ok, "send: %s", answer)
							if ok {
								require.Equal(t, before+1, count())
							} else {
								refused(answer)
								require.Equal(t, before, count(), "a refused message is not stored")
							}
						})
					}
				}
			})
		})
	}
}
