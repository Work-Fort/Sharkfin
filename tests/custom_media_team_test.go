// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media/webptest"
	"github.com/Work-Fort/sharkfin/pkg/teams/teamstest"
)

const (
	crewID  = "tm_crew"
	otherID = "tm_other"
)

func crew(members ...string) []domain.Team {
	of := func(names ...string) (out []domain.TeamMember) {
		for _, n := range names {
			m := domain.TeamMember{Kind: "user", Principal: "key:" + n, Username: n}
			switch n {
			case "design-agent":
				m.Kind = "agent"
			case "tess":
				m.Principal = "tester:tess"
			}
			out = append(out, m)
		}
		return out
	}
	return []domain.Team{
		{ID: crewID, Slug: "crew", DisplayName: "The Crew", Members: of(members...)},
		{ID: otherID, Slug: "other", Members: of("bob")},
	}
}

// teamFixture has the team crew with ada, liz, design-agent and the outside
// tester tess, and the team other with bob. sam, a super admin, and mia, who
// manages the emojis, are in neither. All of them are in #design.
func teamFixture(t *testing.T, dsn string) (*cmFixture, *teamstest.Hive) {
	hive := teamstest.New(t)
	hive.SetTeams(crew("ada", "liz", "design-agent", "tess")...)
	f := newCMFixture(t, dsn, func(t *testing.T, _ domain.Store, cfg *pkgdaemon.ServerConfig) {
		cfg.Hive = &hive.Config
		cfg.Hive.PollInterval = 30 * time.Millisecond
	})
	f.join("liz", func() (*domain.Identity, error) {
		return f.store.UpsertIdentity("key:liz", "liz", "liz", "user", "user")
	})
	f.join("tess", func() (*domain.Identity, error) {
		return f.store.UpsertExternalIdentity("tester:tess", "tess", "tess", "user", "user")
	})
	f.eventuallyIn("ada", true)
	return f, hive
}

func (f *cmFixture) join(name string, create func() (*domain.Identity, error)) {
	f.t.Helper()
	ident, err := create()
	require.NoError(f.t, err)
	require.NoError(f.t, f.store.SetUserRole(name, "user"))
	f.ids[name] = ident.ID
	f.tokens[name], _, err = auth.NewSessionManager(f.store, time.Hour).CreateKey(ident.ID, "api_key", nil)
	require.NoError(f.t, err)
	ch, err := f.store.GetChannelByRef("design")
	require.NoError(f.t, err)
	require.NoError(f.t, f.store.AddChannelMember(ch.ID, ident.ID))
}

// eventuallyIn waits until the server knows whether who is in crew.
func (f *cmFixture) eventuallyIn(who string, in bool) {
	f.t.Helper()
	require.Eventually(f.t, func() bool {
		resp, body := f.upTo(who, crewID, "x!") // refused for its name when in the team
		return (resp.StatusCode == http.StatusBadRequest) == in && !strings.Contains(string(body), "created_at")
	}, 5*time.Second, 20*time.Millisecond)
}

// upTo uploads an animated emoji for a team.
func (f *cmFixture) upTo(who, team, name string) (*http.Response, []byte) {
	f.t.Helper()
	return f.postMedia(who, map[string]string{"scope": "CUSTOM_MEDIA_SCOPE_TEAM", "team_id": team, "kind": "CUSTOM_MEDIA_KIND_EMOJI", "name": name, "alt_text": "Alt " + name},
		webptest.Animated(f.t, 16, 16, 2))
}

func (f *cmFixture) teamEmoji(who, team, name string) string {
	f.t.Helper()
	resp, body := f.upTo(who, team, name)
	require.Equal(f.t, http.StatusCreated, resp.StatusCode, string(body))
	var a struct{ ID, Scope, TeamID string }
	require.NoError(f.t, json.Unmarshal([]byte(strings.ReplaceAll(string(body), "team_id", "TeamID")), &a))
	require.Equal(f.t, []string{"CUSTOM_MEDIA_SCOPE_TEAM", team}, []string{a.Scope, a.TeamID})
	return a.ID
}

func (f *cmFixture) catalog(who, query string) []string {
	f.t.Helper()
	var page struct{ Assets []struct{ ID string } }
	require.NoError(f.t, json.Unmarshal(f.must(who, http.MethodGet, "/api/v1/custom-media"+query, "", http.StatusOK), &page))
	out := []string{}
	for _, a := range page.Assets {
		out = append(out, a.ID)
	}
	return out
}

// In a channel or DM that a team shares with others, only the team gets its
// emojis and stickers, on any way out.
func TestTeamMediaIsForTheTeamOnly(t *testing.T) {
	forEachDSN(t, func(t *testing.T, dsn string) {
		f, hive := teamFixture(t, dsn)
		hooks := make(chan string, 8)
		hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			hooks <- string(b)
		}))
		t.Cleanup(hook.Close)
		ch, err := f.store.GetChannelByRef("design")
		require.NoError(t, err)
		relay, err := f.store.UpsertIdentity("key:relay", "relay", "relay", "service", "user")
		require.NoError(t, err)
		require.NoError(t, f.store.AddChannelMember(ch.ID, relay.ID))
		_, err = f.store.RegisterWebhook(relay.ID, hook.URL, domain.WebhookFormatLegacy)
		require.NoError(t, err)
		outsiders := []string{"bob", "tess", "sam", "mia"}
		for _, who := range append([]string{"liz"}, outsiders...) {
			f.ws[who] = f.dial(who, "/ws")
			require.NoError(t, f.store.SetChannelNotifyLevel(ch.ID, f.ids[who], domain.NotifyAll))
		}

		id := f.teamEmoji("ada", crewID, "hush")
		resp, body := f.postMedia("ada", map[string]string{"scope": "CUSTOM_MEDIA_SCOPE_TEAM", "team_id": crewID, "kind": "CUSTOM_MEDIA_KIND_STICKER", "name": "quiet", "alt_text": "Alt quiet"}, webptest.Static(t, 32, 32))
		require.Equal(t, http.StatusCreated, resp.StatusCode, string(body))
		var sticker struct{ ID string }
		require.NoError(t, json.Unmarshal(body, &sticker))
		f.post("ada", fmt.Sprintf(`{"body":"Hi :hush: all @bob @tess @sam @mia","custom_emoji_spans":[{"start":3,"end":9,"asset_id":%q}]}`, id))
		first, firstID := f.syms["s7"], f.syms["m41"]
		reactions := "/api/v1/channels/design/messages/" + first + "/reactions"
		f.must("ada", http.MethodPut, reactions+"/custom/"+id, "", http.StatusOK)
		f.post("ada", fmt.Sprintf(`{"body":":quiet:","sticker_id":%q}`, sticker.ID))

		secrets := []string{"hush", "quiet", id, sticker.ID, crewID, "The Crew", "custom-media/"}
		hidden := func(where, got, want string) {
			t.Helper()
			require.Contains(t, got, want, where)
			for _, s := range secrets {
				require.NotContains(t, got, s, where)
			}
		}
		of := func(typ string) func(wsFrame) bool { return func(fr wsFrame) bool { return fr.Type == typ } }
		for _, who := range outsiders {
			noEvent := func(typ string) func(wsFrame) bool {
				return func(fr wsFrame) bool {
					require.NotEqual(t, "custom_media.updated", fr.Type, who)
					return fr.Type == typ
				}
			}
			hidden(who+" socket", string(f.next(f.ws[who], "message", noEvent("message.new")).D), "Hi :emoji: all")
			hidden(who+" reaction", string(f.next(f.ws[who], "reaction", noEvent("reaction.added")).D), `"redacted":true`)
			hidden(who+" sticker", string(f.next(f.ws[who], "sticker", noEvent("message.new")).D), `"body":":sticker:"`)
			hidden(who+" history", string(f.must(who, http.MethodGet, "/api/v1/channels/design/messages", "", http.StatusOK)), "Hi :emoji: all")
			hidden(who+" reactions", string(f.must(who, http.MethodGet, reactions, "", http.StatusOK)), ":emoji:")
			ok, out := f.byToken(f.tokens[who]).mcp(t)("history", map[string]any{"channel": "design"})
			require.True(t, ok, out)
			hidden(who+" mcp history", out, "Hi :emoji: all")
			hidden(who+" notification", string(f.next(f.dial(who, "/notifications/subscribe?since=0"), "notification",
				func(fr wsFrame) bool { return strings.Contains(string(fr.D), "Hi ") }).D), "Hi :emoji: all")
			hidden(who+" missed", string(f.must(who, http.MethodGet, "/api/v1/me/notifications?since=0", "", http.StatusOK)), "Hi :emoji: all")
			for _, file := range []string{"/content", "/still"} {
				guess, a := f.request(who, http.MethodGet, "/api/v1/custom-media/"+id+file, "", nil, nil)
				none, b := f.request(who, http.MethodGet, "/api/v1/custom-media/cm_none"+file, "", nil, nil)
				require.GreaterOrEqual(t, guess.StatusCode, 400, who)
				require.Equal(t, []any{none.StatusCode, string(b)}, []any{guess.StatusCode, string(a)}, "%s learns that it exists", who)
				f.checkCache(guess)
			}
			for _, target := range []string{"/custom/" + id, "/custom/cm_none"} {
				resp, _ := f.request(who, http.MethodPut, reactions+target, "", nil, nil)
				require.Equal(t, map[bool]int{true: http.StatusForbidden, false: http.StatusNotFound}[who == "tess"], resp.StatusCode, who)
			}
			resp, _ := f.request(who, http.MethodPost, "/api/v1/channels/design/messages", "application/json",
				[]byte(fmt.Sprintf(`{"body":":hush:","custom_emoji_spans":[{"end":6,"asset_id":%q}]}`, id)), nil)
			require.GreaterOrEqual(t, resp.StatusCode, 400, who)
		}
		select {
		case got := <-hooks:
			hidden("webhook", got, ":emoji:")
		case <-time.After(5 * time.Second):
			require.Fail(t, "no webhook")
		}
		for _, q := range []string{"", "?scope=CUSTOM_MEDIA_SCOPE_TEAM", "?team_id=" + crewID, "?team_id=tm_none", "?include_retired=true&q=hush"} {
			require.Empty(t, f.catalog("bob", q), q)
			require.Empty(t, f.catalog("sam", q), q)
		}
		f.must("tess", http.MethodGet, "/api/v1/custom-media", "", http.StatusForbidden)
		require.NotContains(t, fmt.Sprint(f.capabilities("tess")), "emoji:")

		// The team sees all of it.
		require.Equal(t, "created", f.action(f.next(f.ws["liz"], "event", of("custom_media.updated"))))
		require.Contains(t, string(f.next(f.ws["liz"], "message", of("message.new")).D), "Hi :hush: all")
		require.Contains(t, string(f.next(f.ws["liz"], "reaction", of("reaction.added")).D), id)
		require.Contains(t, string(f.must("design-agent", http.MethodGet, "/api/v1/channels/design/messages", "", http.StatusOK)), "Hi :hush: all")
		require.Equal(t, []string{sticker.ID, id}, f.catalog("liz", ""))
		for _, file := range []string{"/content", "/still"} {
			resp, _ := f.request("liz", http.MethodGet, "/api/v1/custom-media/"+id+file, "", nil, nil)
			require.Equal(t, http.StatusOK, resp.StatusCode)
			f.checkCache(resp)
		}

		// A DM between a member and someone else.
		dm, _, err := f.store.OpenDM(f.ids["ada"], f.ids["bob"], "bob")
		require.NoError(t, err)
		f.must("ada", http.MethodPost, "/api/v1/channels/"+dm+"/messages", fmt.Sprintf(`{"body":"DM :hush:","custom_emoji_spans":[{"start":3,"end":9,"asset_id":%q}]}`, id), http.StatusCreated)
		hidden("dm", string(f.next(f.ws["bob"], "dm", func(fr wsFrame) bool { return strings.Contains(string(fr.D), "DM ") }).D), "DM :emoji:")
		hidden("dm history", string(f.must("bob", http.MethodGet, "/api/v1/channels/"+dm+"/messages", "", http.StatusOK)), "DM :emoji:")
		require.Contains(t, string(f.must("ada", http.MethodGet, "/api/v1/channels/"+dm+"/messages", "", http.StatusOK)), "DM :hush:")

		// Someone taken off the team loses it at once, their own upload included,
		// but can still take back their reaction.
		etag, _ := f.request("ada", http.MethodGet, "/api/v1/custom-media/"+id+"/content", "", nil, nil)
		hive.SetTeams(crew("liz")...)
		f.eventuallyIn("ada", false)
		hidden("former member", string(f.must("ada", http.MethodGet, "/api/v1/channels/design/messages", "", http.StatusOK)), "Hi :emoji: all")
		require.Empty(t, f.catalog("ada", ""))
		require.Empty(t, f.catalog("ada", "?mine=true"))
		again, _ := f.request("ada", http.MethodGet, "/api/v1/custom-media/"+id+"/content", "", nil, map[string]string{"If-None-Match": etag.Header.Get("ETag")})
		require.Equal(t, http.StatusNotFound, again.StatusCode, "no 304")
		f.must("ada", http.MethodPatch, "/api/v1/custom-media/"+id, `{"name":"mine"}`, http.StatusForbidden)
		f.must("ada", http.MethodDelete, "/api/v1/custom-media/"+id, "", http.StatusForbidden)
		hidden("take back", string(f.must("ada", http.MethodDelete, "/api/v1/messages/"+firstID+"/reactions/custom/"+id, "", http.StatusOK)), `"changed":true`)
	})
}

func (f *cmFixture) capabilities(who string) []string {
	f.t.Helper()
	p := f.dial(who, "/ws")
	require.NoError(f.t, p.conn.WriteJSON(map[string]any{"type": "capabilities", "ref": "caps"}))
	var d struct{ Permissions []string }
	require.NoError(f.t, json.Unmarshal(f.next(p, "capabilities", func(fr wsFrame) bool { return fr.Ref == "caps" }).D, &d))
	return d.Permissions
}

func (f *cmFixture) action(fr wsFrame) string {
	var d struct{ Action string }
	require.NoError(f.t, json.Unmarshal(fr.D, &d))
	return d.Action
}

func TestTeamMediaPermissions(t *testing.T) {
	forEachDSN(t, func(t *testing.T, dsn string) {
		f, _ := teamFixture(t, dsn)
		require.Contains(t, f.capabilities("ada"), "emoji:upload")
		require.NotContains(t, f.capabilities("eve"), "emoji:upload")

		// The fort and both teams may each have a :wave:.
		f.upload("cm_wave1", "EMOJI", "wave", "Waving hand")
		fort, mine, bobs := f.syms["cm_wave1"], f.teamEmoji("ada", crewID, "wave"), f.teamEmoji("bob", otherID, "wave")
		resp, body := f.upTo("liz", crewID, "wave")
		require.Equal(t, http.StatusConflict, resp.StatusCode, string(body))
		require.Equal(t, []string{mine, fort}, f.catalog("ada", "?q=wave"))
		require.Equal(t, []string{bobs, fort}, f.catalog("bob", ""))
		require.Equal(t, []string{fort}, f.catalog("ada", "?scope=CUSTOM_MEDIA_SCOPE_FORT"))
		require.Equal(t, []string{mine}, f.catalog("ada", "?scope=CUSTOM_MEDIA_SCOPE_TEAM"))
		require.Equal(t, []string{mine}, f.catalog("liz", "?team_id="+crewID))
		require.Equal(t, []string{mine}, f.catalog("ada", "?mine=true"))
		require.Empty(t, f.catalog("liz", "?mine=true"))
		for _, q := range []string{"?scope=x", "?mine=x", "?scope=CUSTOM_MEDIA_SCOPE_FORT&team_id=" + crewID} {
			f.must("ada", http.MethodGet, "/api/v1/custom-media"+q, "", http.StatusBadRequest)
		}
		// A message keeps the one that was sent.
		f.post("ada", fmt.Sprintf(`{"body":":wave: :wave:","custom_emoji_spans":[{"end":6,"asset_id":%q},{"start":7,"end":13,"asset_id":%q}]}`, fort, mine))
		one := func(who string) string {
			n, err := strconv.Atoi(f.syms["s7"])
			require.NoError(t, err)
			return string(f.must(who, http.MethodGet, fmt.Sprintf("/api/v1/channels/design/messages?before_seq=%d&limit=1", n+1), "", http.StatusOK))
		}
		require.Contains(t, one("liz"), `:wave: :wave:`)
		require.Contains(t, one("bob"), `:wave: :emoji:`)
		require.NotContains(t, one("bob"), mine)

		up := func(who, scope, team string, status int, code string) {
			t.Helper()
			fields := map[string]string{"kind": "CUSTOM_MEDIA_KIND_EMOJI", "name": "other-" + who, "alt_text": "x", "scope": "CUSTOM_MEDIA_SCOPE_" + scope}
			if team != "" {
				fields["team_id"] = team
			}
			resp, body := f.postMedia(who, fields, webptest.Static(t, 16, 16))
			require.Equal(t, status, resp.StatusCode, "%s %s %s: %s", who, scope, team, body)
			require.Contains(t, string(body), code)
		}
		up("ada", "FORT", "", http.StatusForbidden, "PERMISSION_DENIED")
		up("ada", "TEAM", otherID, http.StatusForbidden, "PERMISSION_DENIED")
		up("ada", "TEAM", "tm_none", http.StatusForbidden, "PERMISSION_DENIED")
		up("ada", "TEAM", "", http.StatusBadRequest, "INVALID_SCOPE")
		up("mia", "FORT", crewID, http.StatusBadRequest, "INVALID_SCOPE")
		up("mia", "TEAM", "", http.StatusBadRequest, "INVALID_SCOPE")
		up("mia", "TEAM", "tm_none", http.StatusBadRequest, "INVALID_SCOPE")
		up("tess", "TEAM", crewID, http.StatusForbidden, "PERMISSION_DENIED")
		up("eve", "TEAM", crewID, http.StatusForbidden, "PERMISSION_DENIED")
		up("mia", "TEAM", crewID, http.StatusCreated, crewID)

		// Only the uploader and who manages the emojis change one.
		path := "/api/v1/custom-media/"
		for _, who := range []string{"liz", "bob", "tess", "eve"} {
			for _, id := range []string{mine, fort, "cm_none"} {
				f.must(who, http.MethodPatch, path+id, `{"name":"taken-over"}`, http.StatusForbidden)
				f.must(who, http.MethodDelete, path+id, "", http.StatusForbidden)
			}
		}
		f.must("ada", http.MethodPatch, path+fort, `{"name":"nope"}`, http.StatusForbidden)
		require.Contains(t, string(f.must("ada", http.MethodPatch, path+mine, `{"name":"waves"}`, http.StatusOK)), `"waves"`)
		managed := string(f.must("mia", http.MethodPatch, path+mine, `{"alt_text":"New"}`, http.StatusOK))
		require.NotContains(t, managed, "_url", "mia can't open the picture")
		f.must("ada", http.MethodDelete, path+mine, "", http.StatusOK)
		f.must("mia", http.MethodDelete, path+bobs, "", http.StatusOK)

		for _, who := range []string{"ada", "liz", "bob", "tess"} {
			f.must(who, http.MethodGet, "/api/v1/admin/custom-media/audit", "", http.StatusForbidden)
			f.must(who, http.MethodGet, "/api/v1/admin/custom-media/limits", "", http.StatusForbidden)
		}
		var audit struct {
			Records []struct {
				Asset     struct{ ID, TeamID string }
				CreatedBy string
				RetiredBy string
			}
		}
		raw := strings.NewReplacer("team_id", "TeamID", "created_by", "CreatedBy", "retired_by", "RetiredBy").
			Replace(string(f.must("mia", http.MethodGet, "/api/v1/admin/custom-media/audit", "", http.StatusOK)))
		require.NoError(t, json.Unmarshal([]byte(raw), &audit))
		got := map[string][]string{}
		for _, r := range audit.Records {
			got[r.Asset.ID] = []string{r.Asset.TeamID, r.CreatedBy, r.RetiredBy}
		}
		require.Equal(t, []string{crewID, "ada", "ada"}, got[mine])
		require.Equal(t, []string{otherID, "bob", "mia"}, got[bobs])
		require.Equal(t, []string{"", "mia", ""}, got[fort])
	})
}

// Without a team list to rely on, nobody is in a team.
func TestTeamMediaNeedsACurrentTeamList(t *testing.T) {
	stale := func(t *testing.T, store domain.Store, cfg *pkgdaemon.ServerConfig) {
		require.NoError(t, store.SaveTeamSnapshot(domain.TeamSnapshot{ETag: "x", Teams: crew("ada"), CheckedAt: time.Now().Add(-25 * time.Hour)}))
		hive := teamstest.New(t)
		hive.SetResponse(http.StatusInternalServerError, "")
		cfg.Hive = &hive.Config
	}
	for name, configure := range map[string][]configureServer{"unconfigured": nil, "stale": {stale}} {
		t.Run(name, func(t *testing.T) {
			forEachDSN(t, func(t *testing.T, dsn string) {
				f := newCMFixture(t, dsn, slices.Clone(configure)...)
				m := &domain.CustomMedia{ID: domain.NewCustomMediaID(), Kind: domain.CustomMediaEmoji, Scope: domain.CustomMediaScopeTeam, TeamID: crewID,
					Name: "hush", AltText: "Hush", Width: 1, Height: 1, Bytes: 1, SHA256: "x", ObjectKey: "custom-media/x", CreatedByID: f.ids["ada"]}
				require.NoError(t, f.store.CreateCustomMedia(m))
				ch, err := f.store.GetChannelByRef("design")
				require.NoError(t, err)
				_, err = f.store.SendMessageOnce(domain.NewMessage{ChannelID: ch.ID, IdentityID: f.ids["ada"], Body: ":hush:",
					EmojiSpans: []domain.CustomEmojiSpan{{End: 6, AssetID: m.ID}}})
				require.NoError(t, err)

				require.NotContains(t, string(f.must("ada", http.MethodGet, "/api/v1/channels/design/messages", "", http.StatusOK)), "hush")
				require.Empty(t, f.catalog("ada", ""))
				require.Empty(t, f.catalog("ada", "?team_id="+crewID))
				f.must("ada", http.MethodGet, "/api/v1/custom-media/"+m.ID+"/content", "", http.StatusNotFound)
				f.must("ada", http.MethodPatch, "/api/v1/custom-media/"+m.ID, `{"name":"mine"}`, http.StatusForbidden)
				resp, body := f.upTo("ada", crewID, "new")
				require.Equal(t, http.StatusForbidden, resp.StatusCode, string(body))
				resp, body = f.upTo("mia", crewID, "new")
				require.Equal(t, http.StatusBadRequest, resp.StatusCode, string(body))
			})
		})
	}
}
