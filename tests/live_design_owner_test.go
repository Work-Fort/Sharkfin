// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// ownerPolicy lets bob only read studio. Only a login token, a key or a team
// gives access to claims, scoped and crew, and lets anybody write to notes and
// crewnotes.
const ownerPolicy = `{
	"groups": {"super_admin": ["boss"], "human": ["ann", "bob", "eve", "max"], "agent-build": ["cad-dev", "other-dev"], "services": ["pylon", "nosy", "modeler"]},
	"channels": [
		{"channel": "studi[o]", "read": ["*"], "write": ["ann", "max", "eve", "cad-dev", "worker-1", "modeler", "sub-ephemeral"]},
		{"channel": "claim[s]", "read": ["group:designers"], "write": ["group:designers"]},
		{"channel": "scope[d]", "read": ["group:designers"], "write": ["group:designers"]},
		{"channel": "cre[w]", "read": ["team:crew"], "write": ["team:crew"]},
		{"channel": "note[s]", "read": ["*"], "write": ["group:designers"]},
		{"channel": "crewnote[s]", "read": ["*"], "write": ["team:crew"]}
	],
	"sharkfin": [
		{"id": "chat", "principals": ["*"], "capabilities": ["sharkfin:channel:read", "sharkfin:message:send"]},
		{"id": "previews", "principals": ["pylon", "ann", "cad-dev"], "capabilities": ["sharkfin:live_designs:check_access"]}
	]
}`

func withOwnerPolicy(unified string) configureServer {
	return func(t *testing.T, store domain.Store, _ *pkgdaemon.ServerConfig) {
		_, err := store.SavePolicyRevision(ownerPolicy, "test", "")
		require.NoError(t, err)
		require.NoError(t, store.SetSetting(domain.SettingPolicyUnified, unified))
	}
}

// forEachPolicyMode runs fn while the database roles decide, and while the
// policy's rules do.
func forEachPolicyMode(t *testing.T, fn func(t *testing.T, dsn, unified string)) {
	forEachDSN(t, func(t *testing.T, dsn string) {
		for _, unified := range []string{"false", "true"} {
			t.Run("unified="+unified, func(t *testing.T) { fn(t, ownStore(t, dsn), unified) })
		}
	})
}

// signIn registers a caller under name.
func (s *liveDesignServer) signIn(name, token string) {
	s.t.Helper()
	s.who[name] = s.as(token)
	s.ids[name] = s.identityOf(token).ID
}

// worker is an agent that signs in with a certificate.
func (s *liveDesignServer) worker(name string) {
	s.t.Helper()
	i, err := s.store.UpsertIdentity("mtls:"+name, name, name, "agent", domain.RoleAgent)
	require.NoError(s.t, err)
	token, _, err := auth.NewSessionManager(s.store, time.Hour).CreateKey(i.ID, "mtls", nil)
	require.NoError(s.t, err)
	s.who[name], s.ids[name] = s.as(token), i.ID
}

func (s *liveDesignServer) channel(name string, members ...string) *domain.Channel {
	s.t.Helper()
	var ids []string
	for _, m := range members {
		ids = append(ids, s.ids[m])
	}
	id, err := s.store.CreateChannel(name, false, ids, "channel")
	require.NoError(s.t, err)
	ch, err := s.store.GetChannelByID(id)
	require.NoError(s.t, err)
	return ch
}

// stored puts a design in the store, as if its owner could start it once.
func (s *liveDesignServer) stored(owner string, ch *domain.Channel, ref string) *domain.LiveDesign {
	s.t.Helper()
	d, _, err := s.store.StartLiveDesign(
		domain.LiveDesign{ID: "ld_" + ref, Title: "T", Kind: domain.LiveDesignWebPreview, PreviewRef: ref, StartedAt: time.Now().UTC()},
		domain.NewMessage{ChannelID: ch.ID, IdentityID: s.ids[owner], Body: "T"})
	require.NoError(s.t, err)
	return d
}

func (s *liveDesignServer) ownerCheck(who, body string) (int, string) {
	s.t.Helper()
	req, err := http.NewRequest("POST", "http://"+s.addr+"/api/v1/live-designs/owner-check", strings.NewReader(body))
	require.NoError(s.t, err)
	if who != "" {
		req.Header.Set("Authorization", "Bearer "+s.who[who].token)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(s.t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(s.t, err)
	require.Equal(s.t, "private, no-store", resp.Header.Get("Cache-Control"), "status %d", resp.StatusCode)
	return resp.StatusCode, string(raw)
}

// writable is the outcome "live" with can_write. "live" alone is without it.
const writable = "live, can_write"

func (s *liveDesignServer) requireOwner(outcome, id, channelID, ref, what string) {
	s.t.Helper()
	s.requireExpectedOwner(outcome, id, channelID, ref, "", what)
}

// requireExpectedOwner also says which auth ID the owner should have.
func (s *liveDesignServer) requireExpectedOwner(outcome, id, channelID, ref, authID, what string) {
	s.t.Helper()
	body, err := json.Marshal(map[string]string{"session_id": id, "channel_id": channelID, "preview_ref": ref, "expected_owner_auth_id": authID})
	require.NoError(s.t, err)
	code, out := s.ownerCheck("pylon", string(body))
	require.Equal(s.t, 200, code, "%s: %s", what, out)
	want := fmt.Sprintf(`{"outcome":%q}`, outcome)
	switch outcome {
	case "live":
		want = fmt.Sprintf(`{"outcome":"live","status":"live","session_id":%q}`, id)
	case writable:
		want = fmt.Sprintf(`{"outcome":"live","status":"live","session_id":%q,"can_write":true}`, id)
	}
	require.JSONEq(s.t, want, out, what)
}

func TestLiveDesignCanWriteCallerScoped(t *testing.T) {
	forEachPolicyMode(t, func(t *testing.T, dsn, unified string) {
		s := startLiveDesignServer(t, dsn, withOwnerPolicy(unified))
		s.signIn("ephemeral", s.internalToken("ephemeral", "agent"))
		require.NoError(t, s.store.AddChannelMember(s.ch.ID, s.ids["ephemeral"]))
		ann := s.socket("ann")
		d := s.startPreview("ephemeral", "pvw_1")
		path := "/api/v1/live-designs/" + d.Id
		const list = "/api/v1/channels/studio/live-designs"
		require.False(t, d.CanWrite, "the answer to a start")
		require.NoError(t, s.reactTo(d.MessageId, "🛗"))

		canWrite := func(who string) bool {
			t.Helper()
			return s.design(who, "GET", path, "", 200).CanWrite
		}
		for who, want := range map[string]bool{
			"ephemeral": true, // the owner
			"cad-dev":   true,
			"ann":       true,
			"bob":       false, // may only read
			"boss":      false, // reads every channel, but isn't in this one
		} {
			require.Equal(t, want, canWrite(who), who)
		}
		require.NotContains(t, s.call("bob", "GET", path, "", 200), "can_write")
		s.call("eve", "GET", path, "", 404) // not in the private channel

		// Nothing that reaches several people says it.
		require.False(t, ann.changed().CanWrite)
		require.NotContains(t, s.call("ephemeral", "PATCH", path, `{"title":"New"}`, 200), "can_write")
		require.False(t, ann.changed().CanWrite)
		require.NotContains(t, s.call("ann", "GET", list, "", 200), "can_write")
		require.Equal(t, []string{"🛗"}, s.reactionsOf(d.MessageId), "reactions stay as they are")

		// Without send_message nobody may write.
		if unified == "false" {
			require.NoError(t, s.store.RevokePermission("user", "send_message"))
			require.False(t, canWrite("ann"))
			require.True(t, canWrite("cad-dev"))
			require.NoError(t, s.store.GrantPermission("user", "send_message"))
			require.True(t, canWrite("ann"))
		}

		s.call("boss", "POST", "/api/v1/channels/studio/archive", "", 200)
		require.Equal(t, "live", s.design("ann", "GET", path, "", 200).Status)
		require.False(t, canWrite("ann"), "archived")
		require.False(t, canWrite("ephemeral"), "archived")
		s.call("boss", "POST", "/api/v1/channels/studio/unarchive", "", 200)
		require.True(t, canWrite("ann"))

		require.NotContains(t, s.call("ephemeral", "POST", path+"/end", "", 200), "can_write")
		require.False(t, ann.changed().CanWrite)
		require.False(t, canWrite("ann"), "ended")
		require.False(t, canWrite("ephemeral"), "ended")
		require.Equal(t, []string{"🛗"}, s.reactionsOf(d.MessageId))
	})
}

func (s *liveDesignServer) reactTo(messageID int64, emoji string) error {
	_, err := s.store.AddReaction(messageID, s.ids["ann"], emoji)
	return err
}

func (s *liveDesignServer) reactionsOf(messageID int64) []string {
	s.t.Helper()
	msg, err := s.store.GetMessageByID(messageID)
	require.NoError(s.t, err)
	var out []string
	for _, r := range msg.Reactions {
		out = append(out, r.Emoji)
	}
	return out
}

func TestLiveDesignOwnerSessionCheck(t *testing.T) {
	forEachPolicyMode(t, func(t *testing.T, dsn, unified string) {
		s := startLiveDesignServer(t, dsn, withOwnerPolicy(unified))
		s.signIn("ephemeral", s.internalToken("ephemeral", "agent"))
		s.worker("worker-1")
		s.who["modeler"] = s.keyOf("modeler", "service")
		modeler, err := s.store.GetIdentityByUsername("modeler")
		require.NoError(t, err)
		s.ids["modeler"] = modeler.ID
		for _, who := range []string{"ephemeral", "worker-1", "modeler"} {
			require.NoError(t, s.store.AddChannelMember(s.ch.ID, s.ids[who]))
		}

		// Owners of every kind.
		owned := map[string]*sharkfinv1.LiveDesignSession{}
		for who, kind := range map[string]string{"cad-dev": "agent", "ephemeral": "agent", "worker-1": "agent", "modeler": "service", "ann": "user"} {
			d := s.startPreview(who, "pvw_"+who)
			require.Equal(t, kind, d.OwnerType)
			owned[who] = d
			s.requireOwner(writable, d.Id, s.ch.UUID, "pvw_"+who, who)
			s.requireOwner(writable, d.Id, s.ch.UUID, "", who+" without a preview")
		}

		// The expected owner has to be exactly the one that is stored.
		authIDs := map[string]string{"cad-dev": "key:cad-dev", "ephemeral": "sub-ephemeral", "worker-1": "mtls:worker-1", "modeler": "key:modeler", "ann": "sub-ann"}
		for who, d := range owned {
			for other, authID := range authIDs {
				want := "inactive"
				if who == other {
					want = writable
				}
				s.requireExpectedOwner(want, d.Id, s.ch.UUID, "pvw_"+who, authID, who+" expected to be "+authID)
			}
			for _, authID := range []string{who, s.ids[who], authIDs[who] + " ", strings.ToUpper(authIDs[who])} {
				s.requireExpectedOwner("inactive", d.Id, s.ch.UUID, "", authID, who+" expected to be "+authID)
			}
		}

		// Only a service with the grant may ask. The others get the same answer to anything.
		d := owned["cad-dev"]
		valid := fmt.Sprintf(`{"session_id":%q,"channel_id":%q}`, d.Id, s.ch.UUID)
		for who, want := range map[string]int{"": 401, "nosy": 403, "ann": 403, "cad-dev": 403, "boss": 403} {
			code, out := s.ownerCheck(who, valid)
			require.Equal(t, want, code, "%s: %s", who, out)
			again, same := s.ownerCheck(who, `{`)
			require.Equal(t, []any{code, out}, []any{again, same}, who)
		}
		for _, body := range []string{
			`{`, `{}`, fmt.Sprintf(`{"session_id":%q}`, d.Id), fmt.Sprintf(`{"channel_id":%q}`, s.ch.UUID),
			strings.Replace(valid, d.Id, `ld_\u0000`, 1), strings.Replace(valid, "{", `{"preview_ref":"a\nb",`, 1), strings.Replace(valid, "{", `{"owner":"x",`, 1),
			strings.Replace(valid, "{", `{"expected_owner_auth_id":"mtls:a\nb",`, 1),
		} {
			code, out := s.ownerCheck("pylon", body)
			require.Equal(t, 400, code, "%s: %s", body, out)
		}

		other := s.channel("other", "cad-dev")
		s.requireOwner("inactive", "ld_none", s.ch.UUID, "", "missing")
		s.requireOwner("inactive", d.Id, other.UUID, "", "another channel")
		s.requireOwner("inactive", d.Id, "studio", "", "the name of the channel")
		s.requireOwner("inactive", d.Id, s.ch.UUID, "pvw_ann", "another preview")
		s.call("cad-dev", "PATCH", "/api/v1/live-designs/"+d.Id, `{"preview_ref":"pvw_next"}`, 200)
		s.requireOwner("inactive", d.Id, s.ch.UUID, "pvw_cad-dev", "a replaced preview")
		s.requireOwner(writable, d.Id, s.ch.UUID, "pvw_next", "the new preview")

		// The check for viewers is still about people only.
		viewer := func(subject string) string {
			t.Helper()
			code, out := s.checkLiveDesign("pylon", fmt.Sprintf(`{"issuer":%q,"subject":%q,"preview_ref":"pvw_next"}`, s.internal.URL, subject))
			require.Equal(t, 200, code, out)
			return out
		}
		require.JSONEq(t, fmt.Sprintf(`{"allowed":true,"status":"live","session_id":%q}`, d.Id), viewer("sub-ann"))
		require.Equal(t, `{}`, viewer("key:cad-dev"))
		require.Equal(t, `{}`, viewer("sub-ephemeral"))

		s.call("boss", "POST", "/api/v1/channels/studio/archive", "", 200)
		s.requireOwner("live", d.Id, s.ch.UUID, "", "archived, but still readable")
		s.call("boss", "POST", "/api/v1/channels/studio/unarchive", "", 200)
		s.requireOwner(writable, d.Id, s.ch.UUID, "", "no longer archived")
		s.requireOwner("live", s.stored("bob", s.ch, "bob").ID, s.ch.UUID, "", "bob may only read")

		if unified == "false" {
			// A token could make ephemeral a user, but not an agent with a key.
			ed, cd := owned["ephemeral"].Id, d.Id
			s.requireOwner(writable, ed, s.ch.UUID, "", "every role may send")
			require.NoError(t, s.store.RevokePermission("user", "send_message"))
			s.requireOwner("live", ed, s.ch.UUID, "", "one possible role may not send")
			s.requireOwner(writable, cd, s.ch.UUID, "", "the only role may send")
			require.NoError(t, s.store.GrantPermission("user", "send_message"))
			require.NoError(t, s.store.RevokePermission("agent", "send_message"))
			s.requireOwner("live", cd, s.ch.UUID, "", "without send_message")
			require.NoError(t, s.store.GrantPermission("agent", "send_message"))
		}

		// Owners out of the channel, deactivated, or whose design ended.
		for _, who := range []string{"ephemeral", "worker-1", "ann"} {
			s.removeMember(who)
			s.requireOwner("inactive", owned[who].Id, s.ch.UUID, "", who+" left the channel")
		}
		_, err = s.store.SetIdentityDeactivated("modeler", true)
		require.NoError(t, err)
		s.requireOwner("inactive", owned["modeler"].Id, s.ch.UUID, "", "deactivated")
		_, err = s.store.SetIdentityDeactivated("modeler", false)
		require.NoError(t, err)
		s.requireOwner(writable, owned["modeler"].Id, s.ch.UUID, "", "active again")
		if unified == "false" {
			require.NoError(t, s.store.RevokePermission("agent", "history"))
			s.requireOwner("inactive", d.Id, s.ch.UUID, "", "without history")
			require.NoError(t, s.store.GrantPermission("agent", "history"))
		}
		s.requireOwner(writable, d.Id, s.ch.UUID, "", "still")
		s.call("cad-dev", "POST", "/api/v1/live-designs/"+d.Id+"/end", "", 200)
		s.requireOwner("inactive", d.Id, s.ch.UUID, "pvw_next", "ended")

		// Only the token of ephemeral can tell whether it is a designer. A key or a
		// certificate has no token.
		claims := s.channel("claims", "ephemeral", "cad-dev", "worker-1")
		s.signIn("ephemeral", s.internal.sign(map[string]any{
			"sub": "sub-ephemeral", "preferred_username": "ephemeral", "type": "agent", "groups": []string{"designers"},
		}))
		claimed := s.design("ephemeral", "POST", "/api/v1/live-designs", `{"channel":"claims","title":"T","kind":"cad_live","preview_ref":"pvw_claims"}`, 201)
		s.requireOwner("indeterminate", claimed.Id, claims.UUID, "pvw_claims", "token groups")
		s.requireExpectedOwner("indeterminate", claimed.Id, claims.UUID, "", "sub-ephemeral", "token groups of the expected owner")
		s.requireExpectedOwner("inactive", claimed.Id, claims.UUID, "", "mtls:ephemeral", "token groups of another owner")
		notes := s.channel("notes", "ephemeral")
		noted := s.design("ephemeral", "POST", "/api/v1/live-designs", `{"channel":"notes","title":"T","kind":"cad_live","preview_ref":"pvw_notes"}`, 201)
		s.requireOwner("live", noted.Id, notes.UUID, "pvw_notes", "only token groups may write")
		for _, who := range []string{"cad-dev", "worker-1"} {
			s.requireOwner("inactive", s.stored(who, claims, "claims_"+who).ID, claims.UUID, "", who+" isn't allowed by the policy")
		}
		// Whatever the token says, it puts nobody in a private channel.
		s.requireOwner("inactive", s.stored("eve", claims, "claims_eve").ID, claims.UUID, "", "not in the channel")

		// The scopes of a key count while it is valid.
		scoped := s.channel("scoped", "cad-dev")
		sd := s.stored("cad-dev", scoped, "scoped")
		s.requireOwner("inactive", sd.ID, scoped.UUID, "", "no scope")
		_, key, err := auth.NewAPIKey(s.ids["cad-dev"], "old", []string{"designers"}, time.Now().Add(-time.Hour))
		require.NoError(t, err)
		require.NoError(t, s.store.CreateAPIKey(key))
		s.requireOwner("inactive", sd.ID, scoped.UUID, "", "an expired scope")
		_, key, err = auth.NewAPIKey(s.ids["cad-dev"], "new", []string{"designers"}, time.Now().Add(time.Hour))
		require.NoError(t, err)
		require.NoError(t, s.store.CreateAPIKey(key))
		s.requireOwner(writable, sd.ID, scoped.UUID, "", "a scope")
	})
}

// A team list that is too old says nothing, so it must not end a design.
func TestLiveDesignOwnerSessionCheckTeams(t *testing.T) {
	crew := func(names ...string) domain.Team {
		team := domain.Team{ID: "tm-crew", Slug: "crew"}
		for _, name := range names {
			team.Members = append(team.Members, domain.TeamMember{Kind: domain.TeamMemberAgent, Principal: name, Username: name})
		}
		return team
	}
	forEachDSN(t, func(t *testing.T, dsn string) {
		for name, tc := range map[string]struct {
			team domain.Team
			age  time.Duration
			want string
			// notes is for a channel that everybody may read and only the team may write to.
			notes string
		}{
			"member":              {crew("cad-dev"), time.Minute, writable, writable},
			"left":                {crew("other-dev"), time.Minute, "inactive", "live"},
			"out of date":         {crew("other-dev"), 25 * time.Hour, "indeterminate", "live"},
			"member, out of date": {crew("cad-dev"), 25 * time.Hour, "indeterminate", "live"},
		} {
			t.Run(name, func(t *testing.T) {
				s := startLiveDesignServer(t, ownStore(t, dsn), withOwnerPolicy("true"), func(t *testing.T, store domain.Store, cfg *pkgdaemon.ServerConfig) {
					savedTeams(t, store, cfg, tc.age, tc.team)
				})
				ch := s.channel("crew", "cad-dev")
				s.requireOwner(tc.want, s.stored("cad-dev", ch, "crew").ID, ch.UUID, "", "a rule for the team")
				notes := s.channel("crewnotes", "cad-dev")
				s.requireOwner(tc.notes, s.stored("cad-dev", notes, "notes").ID, notes.UUID, "", "a rule that lets the team write")

				// A channel of the team itself has no members of its own.
				own := s.channel("workshop")
				require.NoError(t, s.store.(domain.BackupStore).SetChannelProvisioning(own.ID, domain.ChannelAccess{Audience: domain.AudienceTeam, TeamID: "tm-crew"}, ""))
				s.requireOwner(tc.want, s.stored("cad-dev", own, "own").ID, own.UUID, "", "the channel of the team")
			})
		}
	})
}
