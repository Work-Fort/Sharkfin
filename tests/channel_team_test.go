// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/teams/teamstest"
)

// adele is an admin, kaz an ordinary person, tess (team red) and tim (team
// blue) outside testers. Vera may read "locked", which no rule lets anyone manage.
const channelTeamPolicy = `{
	"groups": {"admin": ["adele"], "human": ["kaz"], "agent-build": ["vera"]},
	"channels": [
		{"channel": "secret*", "read": ["group:admin", "group:human"], "manage": ["group:admin"]},
		{"channel": "hall", "read": ["*"], "manage": ["group:admin"]},
		{"channel": "red-room", "read": ["team:red", "group:admin"], "write": ["team:red"], "manage": ["group:admin"]},
		{"channel": "old", "read": ["group:admin"], "manage": ["group:admin"]},
		{"channel": "made*", "read": ["group:admin"], "manage": ["group:admin", "group:human"]},
		{"channel": "locked", "read": ["group:admin", "vera"]}
	]
}`

type teamJSON struct{ ID, Slug, Name string }

type channelJSON struct {
	Name string    `json:"name"`
	Team *teamJSON `json:"team"`
}

var (
	red  = teamJSON{"id-red", "red", "Red Team"}
	blue = teamJSON{"id-blue", "blue", "Blue Team"}
)

func redAndBlue() []domain.Team {
	return []domain.Team{
		{ID: red.ID, Slug: red.Slug, DisplayName: red.Name, Members: []domain.TeamMember{{Kind: "user", Principal: "sub-tess", Username: "tess"}}},
		{ID: blue.ID, Slug: blue.Slug, DisplayName: blue.Name, Members: []domain.TeamMember{{Kind: "user", Principal: "sub-tim", Username: "tim"}}},
	}
}

// channelTeamServer has the channels of channelTeamPolicy, made by adele. A nil
// hive leaves teams off.
func channelTeamServer(hive **teamstest.Hive) configureServer {
	return func(t *testing.T, store domain.Store, cfg *pkgdaemon.ServerConfig) {
		ids := map[string]string{}
		for _, name := range []string{"adele", "kaz", "tess", "tim"} {
			ident, err := store.UpsertIdentity("sub-"+name, name, name, "user", "user")
			require.NoError(t, err)
			ids[name] = ident.ID
		}
		require.NoError(t, store.SetUserRole("adele", "admin"))
		for name, public := range map[string]bool{"secret": false, "hall": true, "red-room": true, "old": true, "locked": true} {
			_, err := store.CreateChannel(name, public, []string{ids["adele"]}, "channel")
			require.NoError(t, err)
		}
		secret, err := store.GetChannelByName("secret")
		require.NoError(t, err)
		_, err = store.CreateSubChannel(secret.ID, "secret-sub", "sub", false, ids["adele"], nil)
		require.NoError(t, err)
		old, err := store.GetChannelByName("old")
		require.NoError(t, err)
		_, err = store.SetChannelArchived(old.ID, true, "adele")
		require.NoError(t, err)
		_, err = store.SavePolicyRevision(channelTeamPolicy, "test", "")
		require.NoError(t, err)
		if hive != nil {
			h := teamstest.New(t)
			h.SetTeams(redAndBlue()...)
			h.Config.PollInterval = 30 * time.Millisecond
			cfg.Hive = &h.Config
			*hive = h
		}
	}
}

// teamClient is a person with one open connection per API.
type teamClient struct {
	credential
	ws   wsConn
	tool func(tool string, args map[string]any) (bool, string)
}

func (s *signInServer) teamClient(t *testing.T, name string) *teamClient {
	t.Helper()
	c := s.person(name)
	return &teamClient{credential: c, ws: c.ws(t), tool: c.mcp(t)}
}

// channelViews returns every way a client lists channels, by name.
func channelViews(t *testing.T, c *teamClient) map[string]map[string]*teamJSON {
	t.Helper()
	code, rest, err := c.do(http.MethodGet, "/api/v1/channels", "")
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, code, rest)
	ok, ws := c.ws.call("channel_list", nil)
	require.True(t, ok, ws)
	ok, mcp := c.tool("channel_list", nil)
	require.True(t, ok, mcp)
	views := map[string]map[string]*teamJSON{}
	for via, body := range map[string]string{"rest": `{"channels":` + rest + `}`, "ws": ws, "mcp": `{"channels":` + mcp + `}`} {
		var got struct{ Channels []channelJSON }
		require.NoError(t, json.Unmarshal([]byte(body), &got), body)
		views[via] = map[string]*teamJSON{}
		for _, ch := range got.Channels {
			views[via][ch.Name] = ch.Team
		}
	}
	return views
}

// access records what the person can do with each channel, over every API.
func access(t *testing.T, c *teamClient) map[string]string {
	t.Helper()
	out := map[string]string{}
	for via, chans := range channelViews(t, c) {
		for name := range chans {
			out["list "+via+" "+name] = "yes"
		}
	}
	for _, name := range []string{"secret", "secret-sub", "hall", "red-room", "old", "locked"} {
		for _, path := range []string{"", "/messages"} {
			code, _, err := c.do(http.MethodGet, "/api/v1/channels/"+name+path, "")
			require.NoError(t, err)
			out["rest "+name+path] = fmt.Sprint(code)
		}
		ok, _ := c.ws.call("history", map[string]string{"channel": name})
		out["ws history "+name] = fmt.Sprint(ok)
		ok, _ = c.tool("history", map[string]any{"channel": name})
		out["mcp history "+name] = fmt.Sprint(ok)
	}
	return out
}

func patchChannel(t *testing.T, c *teamClient, channel, body string) (int, string) {
	t.Helper()
	code, out, err := c.do(http.MethodPatch, "/api/v1/channels/"+channel, body)
	require.NoError(t, err)
	return code, out
}

func setTeam(t *testing.T, c *teamClient, channel, slug string) {
	t.Helper()
	code, body := patchChannel(t, c, channel, `{"team":"`+slug+`"}`)
	require.Equal(t, http.StatusOK, code, body)
}

func TestChannelTeam_NeverChangesAccess(t *testing.T) {
	var hive *teamstest.Hive
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		adele, tess, tim := s.teamClient(t, "adele"), s.teamClient(t, "tess"), s.teamClient(t, "tim")
		setters := map[string]func(ch, slug string) (bool, string){
			"rest": func(ch, slug string) (bool, string) {
				code, body := patchChannel(t, adele, ch, `{"team":"`+slug+`"}`)
				return code == http.StatusOK, body
			},
			"ws": func(ch, slug string) (bool, string) {
				return adele.ws.call("channel_set_team", map[string]string{"channel": ch, "team": slug})
			},
			"mcp": func(ch, slug string) (bool, string) {
				return adele.tool("channel_set_team", map[string]any{"channel": ch, "team": slug})
			},
		}
		people := map[string]*teamClient{"tess": tess, "tim": tim}
		before := map[string]map[string]string{}
		for name, c := range people {
			before[name] = access(t, c)
		}
		require.Equal(t, "403", before["tess"]["rest secret"], "tess starts without access")
		require.Equal(t, "200", before["tess"]["rest red-room"], "tess starts with the policy's team access")
		for via, set := range setters {
			for ch, slug := range map[string]string{"secret": "red", "red-room": "blue"} {
				ok, body := set(ch, slug)
				require.True(t, ok, "%s: %s", via, body)
			}
			require.Equal(t, &red, channelViews(t, adele)[via]["secret"], via)
			for name, c := range people {
				require.Equal(t, before[name], access(t, c), "%s after setting over %s", name, via)
			}
			for _, ch := range []string{"secret", "red-room"} {
				ok, body := set(ch, "")
				require.True(t, ok, "%s: %s", via, body)
			}
			require.Nil(t, channelViews(t, adele)[via]["secret"], via)
			for name, c := range people {
				require.Equal(t, before[name], access(t, c), "%s after clearing over %s", name, via)
			}
		}
	}, channelTeamServer(&hive))
}

func TestChannelTeam_Refusals(t *testing.T) {
	var hive *teamstest.Hive
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		// vera isn't an admin, but has the permission by role.
		require.NoError(t, s.store.GrantPermission("agent", "set_channel_team"))
		adele, kaz, vera := s.teamClient(t, "adele"), s.teamClient(t, "kaz"), s.teamClient(t, "vera")
		dm, _, err := s.store.OpenDM(s.identity("adele").ID, s.identity("kaz").ID, "kaz")
		require.NoError(t, err)
		for _, tc := range []struct {
			name, channel, body, contains string
			who                           *teamClient
			code                          int
		}{
			{"role without the permission", "secret", `{"team":"red"}`, "set_channel_team", kaz, 403},
			{"policy without manage", "locked", `{"team":"red"}`, "denied by policy", vera, 403},
			{"sub-channel", "secret-sub", `{"team":"red"}`, "sub-channel", adele, 400},
			{"clearing a sub-channel", "secret-sub", `{"team":""}`, "sub-channel", adele, 400},
			{"direct message", dm, `{"team":"red"}`, "direct message", adele, 400},
			{"archived", "old", `{"team":"red"}`, "archived", adele, 409},
			{"unknown team", "secret", `{"team":"green"}`, "unknown team", adele, 400},
			{"unknown channel", "nope", `{"team":"red"}`, "not found", adele, 404},
			{"two changes", "secret", `{"team":"red","public":true}`, "separate requests", adele, 400},
			{"not a string", "secret", `{"team":1}`, "invalid", adele, 400},
		} {
			code, body := patchChannel(t, tc.who, tc.channel, tc.body)
			require.Equal(t, tc.code, code, "%s: %s", tc.name, body)
			require.Contains(t, body, tc.contains, tc.name)
		}
		code, body := patchChannel(t, adele, "locked", `{"team":"red"}`)
		require.Equal(t, 200, code, "an admin manages every channel: %s", body)
		for via, set := range map[string]func() (bool, string){
			"ws": func() (bool, string) {
				return kaz.ws.call("channel_set_team", map[string]string{"channel": "secret", "team": "red"})
			},
			"mcp": func() (bool, string) {
				return kaz.tool("channel_set_team", map[string]any{"channel": "secret", "team": "red"})
			},
		} {
			ok, body := set()
			require.False(t, ok, via)
			require.Contains(t, body, "set_channel_team", via)
		}
		ok, body := adele.ws.call("channel_set_team", map[string]string{"channel": "secret"})
		require.False(t, ok)
		require.Contains(t, body, "team is required")
		require.Nil(t, channelViews(t, adele)["rest"]["secret"], "refused requests change nothing")

		create := func(c *teamClient, body string) (int, string) {
			code, out, err := c.do(http.MethodPost, "/api/v1/channels", body)
			require.NoError(t, err)
			return code, out
		}
		// kaz may create channels by policy, but not give them a team.
		code, body = create(kaz, `{"name":"made-a","team":"red"}`)
		require.Equal(t, 403, code, body)
		code, body = create(adele, `{"name":"made-b","team":"green"}`)
		require.Equal(t, 400, code, body)
		code, body = create(adele, `{"name":"secret-c","parent":"secret","team":"red"}`)
		require.Equal(t, 400, code, body)
		for _, name := range []string{"made-a", "made-b", "secret-c"} {
			_, err := s.store.GetChannelByName(name)
			require.ErrorIs(t, err, domain.ErrChannelNotFound, "refused before it is made")
		}
		code, body = create(adele, `{"name":"made-d","public":true,"team":"red"}`)
		require.Equal(t, 201, code, body)
		require.Contains(t, body, `"slug":"red"`)
		ok, body = adele.tool("channel_create", map[string]any{"name": "made-e", "public": true, "team": "blue"})
		require.True(t, ok, body)
		ok, body = adele.ws.call("channel_create", map[string]any{"name": "made-f", "public": true, "team": "red"})
		require.True(t, ok, body)
		got := channelViews(t, adele)["rest"]
		require.Equal(t, []*teamJSON{&red, &blue, &red}, []*teamJSON{got["made-d"], got["made-e"], got["made-f"]})
	}, channelTeamServer(&hive))
}

func TestChannelTeam_SubChannelsRenamesAndOutages(t *testing.T) {
	var hive *teamstest.Hive
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		adele := s.teamClient(t, "adele")
		setTeam(t, adele, "secret", "red")
		for via, chans := range channelViews(t, adele) {
			require.Equal(t, &red, chans["secret"], via)
			require.Equal(t, &red, chans["secret-sub"], "%s: a sub-channel has its parent's team", via)
		}
		setTeam(t, adele, "secret", "blue")
		require.Equal(t, &blue, channelViews(t, adele)["ws"]["secret-sub"])

		count := len(channelViews(t, adele)["rest"])
		shows := func(want *teamJSON) {
			t.Helper()
			require.Eventually(t, func() bool {
				_, body, err := adele.do(http.MethodGet, "/api/v1/channels/secret-sub", "")
				var ch channelJSON
				return err == nil && json.Unmarshal([]byte(body), &ch) == nil &&
					(want == nil) == (ch.Team == nil) && (want == nil || *want == *ch.Team)
			}, 5*time.Second, 20*time.Millisecond)
			for via, chans := range channelViews(t, adele) {
				require.Len(t, chans, count, "%s: every channel stays listed", via)
				require.Equal(t, want, chans["secret"], via)
			}
		}
		list := redAndBlue()
		list[1].Slug, list[1].DisplayName = "navy", "Navy Team"
		hive.SetTeams(list...)
		shows(&teamJSON{blue.ID, "navy", "Navy Team"})

		hive.SetResponse(http.StatusInternalServerError, "down")
		time.Sleep(100 * time.Millisecond)
		shows(&teamJSON{blue.ID, "navy", "Navy Team"})

		hive.SetTeams(list[0])
		shows(nil)
		setTeam(t, adele, "secret", "")
		hive.SetTeams(list...)
		time.Sleep(100 * time.Millisecond)
		shows(nil)
	}, channelTeamServer(&hive))
}

func TestChannelTeam_WithoutHive(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		adele := s.teamClient(t, "adele")
		require.Contains(t, channelViews(t, adele)["rest"], "secret")
		code, body := patchChannel(t, adele, "secret", `{"team":"red"}`)
		require.Equal(t, http.StatusServiceUnavailable, code, body)

		// Left over from when Hive was set up: not shown, and can be cleared.
		ch, err := s.store.GetChannelByName("secret")
		require.NoError(t, err)
		require.NoError(t, s.store.SetChannelTeam(ch.ID, red.ID))
		for via, chans := range channelViews(t, adele) {
			require.Contains(t, chans, "secret", via)
			require.Nil(t, chans["secret"], via)
		}
		setTeam(t, adele, "secret", "")
		ch, err = s.store.GetChannelByName("secret")
		require.NoError(t, err)
		require.Empty(t, ch.TeamID)
		ok, caps := adele.ws.call("capabilities", nil)
		require.True(t, ok)
		require.Contains(t, caps, "set_channel_team")
	}, channelTeamServer(nil))
}

// Outside testers learn the name of their own team only.
func TestChannelTeam_TestersSeeOnlyTheirTeam(t *testing.T) {
	var hive *teamstest.Hive
	forEachBackend(t, func(t *testing.T, s *signInServer) {
		adele, tess, tim := s.teamClient(t, "adele"), s.teamClient(t, "tess"), s.teamClient(t, "tim")
		own := func(c *teamClient) []teamJSON {
			t.Helper()
			ok, body := c.ws.call("capabilities", nil)
			require.True(t, ok, body)
			var d struct {
				Permissions []string   `json:"permissions"`
				Teams       []teamJSON `json:"teams"`
			}
			require.NoError(t, json.Unmarshal([]byte(body), &d))
			require.NotEmpty(t, d.Permissions)
			return d.Teams
		}
		require.Equal(t, []teamJSON{red}, own(tess))
		require.Equal(t, []teamJSON{blue}, own(tim))
		require.Empty(t, own(adele), "an admin sees every channel's team but is in none")

		// updates returns the channel.updated events up to the next ping reply.
		updates := func(w wsConn) string {
			t.Helper()
			require.NoError(t, w.conn.WriteJSON(map[string]any{"type": "ping", "ref": "end"}))
			require.NoError(t, w.conn.SetReadDeadline(time.Now().Add(5*time.Second)))
			var seen strings.Builder
			for {
				var env struct {
					Type, Ref string
					D         json.RawMessage
				}
				require.NoError(t, w.conn.ReadJSON(&env))
				if env.Ref == "end" {
					return seen.String()
				}
				if env.Type == "channel.updated" {
					seen.Write(env.D)
				}
			}
		}
		adeleWS, tessWS, timWS := adele.ws, tess.ws, tim.ws
		for _, w := range []wsConn{adeleWS, tessWS, timWS} {
			updates(w)
		}

		setTeam(t, adele, "hall", "blue")
		require.Contains(t, updates(adeleWS), blue.Name)
		require.Contains(t, updates(timWS), blue.Name)
		got := updates(tessWS)
		require.Contains(t, got, `"hall"`, "tess can read the channel, so hears of the change")
		require.NotContains(t, strings.ToLower(got), "blue", "but not which team it is")

		// A sub-channel changes with its parent, also for people who only read
		// the sub-channel. Nobody else hears of either.
		setTeam(t, adele, "secret", "red")
		got = updates(adeleWS)
		require.Contains(t, got, `"secret"`)
		require.Contains(t, got, `"secret-sub"`)
		require.Empty(t, updates(tessWS), "tess cannot read the channel, although it is red's")
		require.Empty(t, updates(timWS))

		code, body := patchChannel(t, adele, "red-room", `{"team":"red"}`)
		require.Equal(t, http.StatusOK, code, body)
		require.Contains(t, body, red.Name)
		require.Contains(t, updates(tessWS), red.Name)

		for via, chans := range channelViews(t, tess) {
			require.Contains(t, chans, "hall", via)
			require.Nil(t, chans["hall"], via)
			require.Equal(t, &red, chans["red-room"], via)
		}
		require.Equal(t, &blue, channelViews(t, tim)["rest"]["hall"])
		_, body, err := tess.do(http.MethodGet, "/api/v1/channels/hall", "")
		require.NoError(t, err)
		require.NotContains(t, strings.ToLower(body), "blue")
		code, _ = patchChannel(t, adele, "hall", `{"public":false}`)
		require.Equal(t, http.StatusOK, code)
		require.NotContains(t, strings.ToLower(updates(tessWS)), "blue", "visibility changes do not tell either")
	}, channelTeamServer(&hive))
}
