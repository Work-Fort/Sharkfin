// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
	"github.com/Work-Fort/sharkfin/pkg/teams"
	"github.com/Work-Fort/sharkfin/pkg/teams/teamstest"
)

// fakePresence is a listenChecker whose online hook may act mid-check.
type fakePresence struct {
	online map[string]bool
	hook   func(username string)
}

func (p *fakePresence) IsOnline(username string) bool {
	online := p.online[username]
	if p.hook != nil {
		p.hook(username)
	}
	return online
}

type teamEnv struct {
	t        *testing.T
	store    domain.Store
	hive     *teamstest.Hive
	dir      *teams.Directory
	presence *fakePresence
	svc      *handleService
	handles  *teamHandles
	groups   *teamGroups
	idents   map[string]*domain.Identity
	conn     *WSClient
	channel  int64
}

func agentMember(name string, canHold bool) domain.TeamMember {
	return domain.TeamMember{Kind: "agent", Principal: "mtls:" + name, Username: name, CanHoldHandle: canHold}
}

func coreTeam(members ...domain.TeamMember) domain.Team {
	return domain.Team{ID: "t1", Slug: "core", SharkfinHandle: "core", Members: members}
}

// newTeamEnv has agents a, b, c and d, admin root, and a #core channel. The
// post-start listening optimism has passed.
func newTeamEnv(t *testing.T, list ...domain.Team) *teamEnv {
	t.Helper()
	store, hub, _ := notifTestSetup(t)
	hub.startedAt = time.Now().Add(-time.Hour)
	e := &teamEnv{t: t, store: store, hive: teamstest.New(t), idents: map[string]*domain.Identity{}}
	var ids []string
	for _, name := range []string{"root", "a", "b", "c", "d"} {
		role := "agent"
		if name == "root" {
			role = "admin"
		}
		ident, err := store.UpsertIdentity("mtls:"+name, name, name, "agent", role)
		require.NoError(t, err)
		e.idents[name] = ident
		ids = append(ids, ident.ID)
	}
	var err error
	e.channel, err = store.CreateChannel("core", true, ids, "channel")
	require.NoError(t, err)

	e.conn = &WSClient{username: "watcher", send: make(chan []byte, 64), hub: hub}
	hub.Register(e.conn)
	t.Cleanup(func() { hub.Unregister(e.conn) })

	e.presence = &fakePresence{online: map[string]bool{}}
	e.dir, err = teams.New(store, e.hive.Config)
	require.NoError(t, err)
	e.svc = &handleService{store: store, hub: hub, presence: e.presence, teams: e.dir}
	e.handles = newTeamHandles(e.svc)
	e.groups = newTeamGroups(e.svc)
	e.poll(list...)
	return e
}

// poll publishes list in Hive, then does what the background loop does.
func (e *teamEnv) poll(list ...domain.Team) {
	e.t.Helper()
	e.hive.SetTeams(list...)
	require.NoError(e.t, e.dir.Poll(e.t.Context()))
	e.handles.run()
	e.groups.run()
}

// expire makes the directory behave as if Hive had been down for too long.
func (e *teamEnv) expire() {
	e.t.Helper()
	snap, err := e.store.GetTeamSnapshot()
	require.NoError(e.t, err)
	snap.CheckedAt = time.Now().Add(-teams.MaxAge)
	require.NoError(e.t, e.store.SaveTeamSnapshot(*snap))
	e.dir, err = teams.New(e.store, e.hive.Config)
	require.NoError(e.t, err)
	e.svc.teams = e.dir
}

func (e *teamEnv) claim(name, slug string) error {
	ident := e.idents[name]
	_, err := e.svc.Claim(auth.Identity{ID: ident.AuthID, Username: name, Type: "agent"}, ident, slug)
	return err
}

func (e *teamEnv) holder(slug string) string {
	e.t.Helper()
	v, err := e.svc.Get(slug)
	require.NoError(e.t, err)
	return v.Holder
}

// changes drains the handle.changed events broadcast so far.
func (e *teamEnv) changes() []HandleChange {
	e.t.Helper()
	var out []HandleChange
	for {
		select {
		case raw := <-e.conn.send:
			var env struct {
				Type string           `json:"type"`
				D    handleChangeJSON `json:"d"`
			}
			require.NoError(e.t, json.Unmarshal(raw, &env))
			if env.Type == "handle.changed" {
				out = append(out, HandleChange(env.D))
			}
		default:
			return out
		}
	}
}

func (e *teamEnv) notices() []string {
	e.t.Helper()
	msgs, err := e.store.GetMessages(e.channel, nil, nil, 200, nil)
	require.NoError(e.t, err)
	var out []string
	for _, m := range msgs {
		out = append(out, m.Body)
	}
	return out
}

func TestTeamHandles_ClaimEligibility(t *testing.T) {
	e := newTeamEnv(t, coreTeam(agentMember("a", true), agentMember("b", false),
		domain.TeamMember{Kind: "user", Principal: "mtls:c", Username: "someone", CanHoldHandle: true}))
	require.Empty(t, e.holder("core"), "created unheld")

	// Team membership replaces both the default pattern and policy rules.
	pol, err := policy.Parse([]byte(`{"handles": [{"handle": "*", "claim": ["*"]}]}`))
	require.NoError(t, err)
	e.svc.policy = policy.NewDynamicReloader(pol, nil)

	require.NoError(t, e.claim("a", "core"))
	require.ErrorIs(t, e.claim("b", "core"), errHandleClaimDenied, "member without can_hold_handle")
	require.ErrorIs(t, e.claim("d", "core"), errHandleClaimDenied, "not a member")
	require.NoError(t, e.claim("c", "core"), "users match by subject")
	require.NoError(t, e.claim("root", "core"), "admins may claim any handle")

	// An admin's claim is not undone by the next poll.
	e.presence.online["root"], e.presence.online["a"] = true, true
	e.handles.run()
	require.Equal(t, "root", e.holder("core"))

	// Other handles keep their rules.
	require.NoError(t, e.claim("d", "other"))
}

func TestTeamHandles_NameConflicts(t *testing.T) {
	e := newTeamEnv(t)
	_, err := e.store.CreateMentionGroup("everyone", e.idents["root"].ID)
	require.NoError(t, err)
	a := []domain.TeamMember{agentMember("a", true)}
	e.poll(
		domain.Team{ID: "1", Slug: "one", SharkfinHandle: "b", Members: a},
		domain.Team{ID: "2", Slug: "two", SharkfinHandle: "everyone", Members: a},
		domain.Team{ID: "3", Slug: "three", SharkfinHandle: "not valid", Members: a},
		domain.Team{ID: "4", Slug: "four", SharkfinHandle: "fine", Members: a},
	)
	_, err = e.store.GetMentionGroup("b")
	require.Error(t, err)
	_, err = e.store.GetMentionGroup("not valid")
	require.Error(t, err)
	g, err := e.store.GetMentionGroup("everyone")
	require.NoError(t, err)
	require.Equal(t, domain.MentionGroupModeBroadcast, g.Mode)
	require.Empty(t, e.holder("fine"))
	require.Len(t, e.handles.warned, 3)
}

// The first identity ever stored becomes admin, so nothing is created before
// somebody has signed in.
func TestTeamHandles_NoIdentitiesYet(t *testing.T) {
	store, hub, _ := notifTestSetup(t)
	hive := teamstest.New(t)
	hive.SetTeams(coreTeam(agentMember("a", true)))
	dir, err := teams.New(store, hive.Config)
	require.NoError(t, err)
	require.NoError(t, dir.Poll(t.Context()))
	newTeamHandles(&handleService{store: store, hub: hub, teams: dir}).run()
	idents, err := store.ListIdentities()
	require.NoError(t, err)
	require.Empty(t, idents)
}

func TestTeamHandles_ExistingHandleBecomesTeamHandle(t *testing.T) {
	for _, eligible := range []bool{true, false} {
		e := newTeamEnv(t)
		_, _, err := e.store.ClaimHandle("core", e.idents["a"].ID)
		require.NoError(t, err)
		e.presence.online["a"] = true
		e.poll(coreTeam(agentMember("a", eligible)))
		if eligible {
			require.Equal(t, "a", e.holder("core"))
		} else {
			require.Empty(t, e.holder("core"))
		}
	}
}

func TestTeamHandles_LostEligibility(t *testing.T) {
	a, b := agentMember("a", true), agentMember("b", true)
	for name, lose := range map[string]func(e *teamEnv){
		"removed":      func(e *teamEnv) { e.poll(coreTeam(b)) },
		"flag cleared": func(e *teamEnv) { e.poll(coreTeam(agentMember("a", false), b)) },
		"deactivated": func(e *teamEnv) {
			_, err := e.store.SetIdentityDeactivated("a", true)
			require.NoError(e.t, err)
			e.handles.run()
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Somebody else is connected: released and failed over at once.
			e := newTeamEnv(t, coreTeam(a, b))
			require.NoError(t, e.claim("a", "core"))
			e.presence.online["a"], e.presence.online["b"] = true, true
			e.changes()
			lose(e)
			require.Equal(t, "b", e.holder("core"))
			require.Equal(t, []HandleChange{{Slug: "core", Holder: "b", PreviousHolder: "a", Changed: true}}, e.changes())
			require.Contains(t, e.notices(), "**b** took over `@core` (previously a, no longer eligible).")

			// Nobody connected: released, and handed over once somebody is.
			e = newTeamEnv(t, coreTeam(a, b))
			require.NoError(t, e.claim("a", "core"))
			e.changes()
			lose(e)
			require.Empty(t, e.holder("core"))
			require.Equal(t, []HandleChange{{Slug: "core", PreviousHolder: "a", Changed: true}}, e.changes())
			e.handles.run()
			require.Empty(t, e.changes())
			e.presence.online["b"] = true
			e.handles.run()
			require.Equal(t, "b", e.holder("core"))
		})
	}
}

func TestTeamHandles_Failover(t *testing.T) {
	team := coreTeam(agentMember("d", true), agentMember("c", true), agentMember("b", false), agentMember("a", true))
	e := newTeamEnv(t, team)
	require.NoError(t, e.claim("a", "core"))
	hub := e.svc.hub
	untrack := hub.TrackWatcher("a")
	for _, name := range []string{"b", "c", "d"} {
		e.presence.online[name] = true
	}
	e.handles.run()
	require.Equal(t, "a", e.holder("core"), "holder is listening")
	untrack()
	e.handles.run()
	require.Equal(t, "a", e.holder("core"), "within the grace")

	goneLongAgo := func(name string) {
		hub.mu.Lock()
		hub.lastWatcher[name] = time.Now().Add(-2 * handleListenGrace)
		hub.mu.Unlock()
	}
	goneLongAgo("a")

	// Recently connected is not enough to receive the handle.
	e.presence.online = map[string]bool{"b": true}
	hub.TrackWatcher("c")()
	e.changes()
	before := len(e.notices())
	e.handles.run()
	require.Equal(t, "a", e.holder("core"), "nobody eligible is connected")
	require.Empty(t, e.changes())
	e.svc.WarnUnattended(&domain.Channel{ID: e.channel, Name: "core", Public: true, Type: "channel"}, nil, "d", []string{"core"})
	require.Len(t, e.notices(), before, "a mention of a holder who isn't listening gets no notice")

	// The first eligible connected username wins, whatever Hive's order.
	e.presence.online = map[string]bool{"b": true, "c": true, "d": true}
	e.changes()
	e.handles.run()
	require.Equal(t, "c", e.holder("core"))
	require.Equal(t, []HandleChange{{Slug: "core", Holder: "c", PreviousHolder: "a", Changed: true}}, e.changes())
	require.Contains(t, e.notices(), "**c** took over `@core` (previously a, not listening).")

	// No automatic move back.
	e.presence.online["a"] = true
	e.handles.run()
	require.Equal(t, "c", e.holder("core"))
}

// Runners release on shutdown and re-claim on boot: the handle waits for them
// during the grace and fails over afterwards.
func TestTeamHandles_VoluntaryRelease(t *testing.T) {
	e := newTeamEnv(t, coreTeam(agentMember("a", true), agentMember("b", true)))
	require.NoError(t, e.claim("a", "core"))
	e.svc.hub.TrackWatcher("a")()
	e.presence.online["b"] = true
	ident := e.idents["a"]
	_, err := e.svc.Release(auth.Identity{ID: ident.AuthID, Username: "a"}, ident, "core")
	require.NoError(t, err)
	e.handles.run()
	require.Empty(t, e.holder("core"))

	e.svc.hub.mu.Lock()
	e.svc.hub.lastWatcher["a"] = time.Now().Add(-2 * handleListenGrace)
	e.svc.hub.mu.Unlock()
	e.handles.run()
	require.Equal(t, "b", e.holder("core"))
}

// A claim made after failover looked at the holder must win, including the old
// holder coming back and re-claiming.
func TestTeamHandles_FailoverLosesToConcurrentClaim(t *testing.T) {
	for _, claimer := range []string{"a", "c"} {
		e := newTeamEnv(t, coreTeam(agentMember("a", true), agentMember("b", true), agentMember("c", true)))
		require.NoError(t, e.claim("a", "core"))
		e.presence.online["b"] = true
		claimed := false
		e.presence.hook = func(username string) {
			if username == "b" && !claimed {
				claimed = true
				require.NoError(t, e.claim(claimer, "core"))
				e.changes()
			}
		}
		e.handles.run()
		require.True(t, claimed)
		require.Equal(t, claimer, e.holder("core"))
		require.Empty(t, e.changes(), "a lost failover is not broadcast")
	}
}

func TestTeamHandles_ExpiredSnapshot(t *testing.T) {
	e := newTeamEnv(t, coreTeam(agentMember("a", true), agentMember("b", true)))
	require.NoError(t, e.claim("a", "core"))
	e.presence.online["b"] = true
	e.expire()

	e.handles.run()
	require.Equal(t, "a", e.holder("core"), "no failover, no eviction")
	err := e.claim("b", "core")
	require.ErrorIs(t, err, errHandleClaimDenied)
	require.ErrorIs(t, err, teams.ErrExpired)
	require.Equal(t, http.StatusForbidden, handleErrorStatus(err))
	require.NoError(t, e.claim("a", "core"), "re-claim by the holder")
	require.NoError(t, e.claim("root", "core"))
}

// Handles without a Hive team never fail over.
func TestTeamHandles_OtherHandlesUntouched(t *testing.T) {
	e := newTeamEnv(t, coreTeam(agentMember("a", true), agentMember("b", true)))
	_, _, err := e.store.ClaimHandle("plain", e.idents["a"].ID)
	require.NoError(t, err)
	e.presence.online["b"] = true
	e.handles.run()
	require.Equal(t, "a", e.holder("plain"))
	require.ErrorIs(t, e.claim("b", "plain"), errHandleClaimDenied)
}

func TestTeamPolicy_SaveAndLoad(t *testing.T) {
	e := newTeamEnv(t, coreTeam(agentMember("a", true)))
	rest := NewRESTHandler(e.store, e.svc.hub, nil)
	// Delegated admins may only name existing public channels, so root is a super admin.
	const base = `{"groups": {"super_admin": ["root"]}, "channels": []}`
	basePol, err := policy.Parse([]byte(base))
	require.NoError(t, err)
	rel := policy.NewDynamicReloader(basePol, []byte(base))
	rel.SetTeams(e.dir)
	rest.SetPolicy(rel)
	rest.SetTeams(e.dir)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /validate", rest.handleAdminValidatePolicy)
	mux.HandleFunc("PUT /policy", rest.handleAdminSetPolicy)
	mux.HandleFunc("POST /import", rest.handleAdminImportPolicy)
	do := func(method, path, pol string, extra ...string) *httptest.ResponseRecorder {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"policy": pol})
		raw := strings.TrimSuffix(string(body), "}") + strings.Join(extra, "") + "}"
		req := httptest.NewRequest(method, path, strings.NewReader(raw))
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{ID: "mtls:root", Username: "root", Type: "agent"}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	withTeam := func(slug string) string {
		return `{"groups": {"super_admin": ["root"]}, "channels": [{"channel": "core", "read": ["team:` + slug + `"]}]}`
	}
	endpoints := [][2]string{{"POST", "/validate"}, {"PUT", "/policy"}, {"POST", "/import"}}

	for _, ep := range endpoints {
		rec := do(ep[0], ep[1], withTeam("nope"))
		require.Equal(t, http.StatusBadRequest, rec.Code, ep)
		require.Contains(t, rec.Body.String(), "unknown teams: team:nope")
		require.Equal(t, http.StatusBadRequest, do(ep[0], ep[1], `{"groups": {"super_admin": ["root", "team:core"]}}`).Code, ep)
	}
	rec := do("POST", "/validate", withTeam("core"), `,"tests":[
		{"name":"member","username":"a","channel":"core","action":"read","expect":"allow"},
		{"name":"token group","username":"b","groups":["core","team:core"],"channel":"core","action":"read","expect":"deny"}]`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, http.StatusOK, do("PUT", "/policy", withTeam("core")).Code)
	require.True(t, rel.Current().CanChannel(policy.Person{Username: "a"}, "core", "read"))

	// Without a usable snapshot, existing references may stay but none added.
	e.expire()
	rel.SetTeams(e.dir)
	rest.SetTeams(e.dir)
	require.False(t, rel.Current().CanChannel(policy.Person{Username: "a"}, "core", "read"), "expired: team grants stop")
	require.True(t, rel.Current().CanChannel(policy.Person{Username: "x", Granted: []string{"super_admin"}}, "core", "read"))
	require.False(t, rel.Current().CanChannel(policy.Person{Username: "x", TokenGroups: []string{"super_admin"}}, "core", "read"))
	for _, ep := range endpoints {
		rec := do(ep[0], ep[1], withTeam("fresh"))
		require.Equal(t, http.StatusBadRequest, rec.Code, ep)
		require.Contains(t, rec.Body.String(), "out of date")
		require.Less(t, do(ep[0], ep[1], withTeam("core")).Code, 300, ep)
	}
	rest.SetTeams(nil)
	require.Contains(t, do("PUT", "/policy", withTeam("fresh")).Body.String(), "not configured")

	// A saved policy whose team is gone still loads.
	_, err = e.store.SavePolicyRevision(withTeam("deleted"), "test", "")
	require.NoError(t, err)
	srv, err := NewServerWithConfig(t.Context(), ServerConfig{
		Store: e.store, PongTimeout: time.Second, Hive: &e.hive.Config,
		MTLS: nil, PassportURL: "", OIDC: &auth.OIDCConfig{Issuer: "http://127.0.0.1:1", JWKSURL: "http://127.0.0.1:1/jwks", Audiences: []string{"x"}, CacheFile: t.TempDir() + "/jwks.json"},
	})
	require.NoError(t, err)
	require.Equal(t, []string{"deleted"}, srv.PolicyReloader().Current().TeamRefs())
	for _, c := range srv.closers {
		c.Close()
	}
}
