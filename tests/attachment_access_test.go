// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/log"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/teams/teamstest"
)

const checkAccessCapability = "sharkfin:attachments:check_access"

// accessVectors are Proto's contract-tests/sharkfin_attachment_check_access.json.
type accessVectors struct {
	Requests []struct {
		ID   string          `json:"id"`
		Body json.RawMessage `json:"body"`
	} `json:"requests"`
	InvalidRequests []struct {
		ID   string          `json:"id"`
		Body json.RawMessage `json:"body"`
	} `json:"invalid_requests"`
	Callers []struct {
		ID               string   `json:"id"`
		Type             *string  `json:"type"`
		Grants           []string `json:"grants"`
		SuperAdmin       bool     `json:"super_admin"`
		AdditionalIssuer bool     `json:"additional_issuer"`
		Status           int      `json:"status"`
	} `json:"callers"`
	Fort struct {
		Issuers []struct {
			Issuer string `json:"issuer"`
			Prefix string `json:"prefix"`
		} `json:"issuers"`
		Identities []struct {
			ID           string       `json:"id"`
			Username     string       `json:"username"`
			SignIns      []accessPair `json:"sign_ins"`
			Deactivated  bool         `json:"deactivated"`
			CachedRole   string       `json:"cached_role"`
			CachedGroups []string     `json:"cached_token_groups"`
		} `json:"identities"`
		PolicyGroups map[string][]string `json:"policy_groups"`
		Teams        map[string][]string `json:"teams"`
		History      accessRule          `json:"history"`
		Channels     []struct {
			ID      string     `json:"id"`
			Kind    string     `json:"kind"`
			Members []string   `json:"members"`
			Read    accessRule `json:"read"`
		} `json:"channels"`
		Attachments []struct {
			ID       string `json:"id"`
			Status   string `json:"status"`
			Uploader string `json:"uploader"`
			Channel  string `json:"channel"`
		} `json:"attachments"`
	} `json:"fort"`
	Checks []struct {
		ID           string `json:"id"`
		Issuer       string `json:"issuer"`
		Subject      string `json:"subject"`
		AttachmentID string `json:"attachment_id"`
		Directory    string `json:"directory"`
		Allowed      bool   `json:"allowed"`
	} `json:"checks"`
}

type accessPair struct {
	Issuer  string `json:"issuer"`
	Subject string `json:"subject"`
}

type accessRule struct {
	Allow []string `json:"allow"`
	Deny  []string `json:"deny"`
}

func loadAccessVectors(t *testing.T) accessVectors {
	t.Helper()
	dir, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/Work-Fort/Proto").Output()
	require.NoError(t, err)
	raw, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(dir)), "contract-tests", "sharkfin_attachment_check_access.json"))
	require.NoError(t, err)
	var v accessVectors
	require.NoError(t, json.Unmarshal(raw, &v))
	require.NotEmpty(t, v.Checks)
	return v
}

func policyJSON(t *testing.T, doc map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(doc)
	require.NoError(t, err)
	return string(raw)
}

func accessBody(t *testing.T, issuer, subject string) string {
	t.Helper()
	raw, err := json.Marshal(accessPair{issuer, subject})
	require.NoError(t, err)
	return string(raw)
}

// checkAccess asks as c and returns the status, the body and Cache-Control.
func checkAccess(t *testing.T, c credential, id, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, "http://"+c.base+"/api/v1/attachments/"+id+"/check-access", strings.NewReader(body))
	require.NoError(t, err)
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	var out bytes.Buffer
	_, err = out.ReadFrom(resp.Body)
	require.NoError(t, err)
	require.Equal(t, "private, no-store", resp.Header.Get("Cache-Control"), "status %d", resp.StatusCode)
	return resp.StatusCode, out.String()
}

func requireAccess(t *testing.T, c credential, id, issuer, subject string, allowed bool, what string) {
	t.Helper()
	code, out := checkAccess(t, c, id, accessBody(t, issuer, subject))
	require.Equal(t, http.StatusOK, code, "%s: %s", what, out)
	want := `{}`
	if allowed {
		want = `{"allowed":true}`
	}
	require.Equal(t, want, out, what)
}

// keyOf makes an account of a type and a key for it.
func (s *twoIssuerServer) keyOf(name, kind string) credential {
	s.t.Helper()
	i, err := s.store.UpsertIdentity("key:"+name, name, name, kind, domain.RoleForIdentityType(kind))
	require.NoError(s.t, err)
	token, _, err := auth.NewSessionManager(s.store, time.Hour).CreateKey(i.ID, "api_key", nil)
	require.NoError(s.t, err)
	return s.as(token)
}

// storeAttachment puts an attachment with this ID in a channel.
func storeAttachment(t *testing.T, store domain.Store, id, status, uploaderID string, channelID int64) {
	t.Helper()
	now := time.Now().UTC()
	a := domain.Attachment{
		ID: id, UploaderIdentityID: uploaderID, ChannelID: channelID, Backend: "fs", ObjectKey: "media/" + id,
		Filename: "secret-plan.txt", ContentType: "text/plain", SizeBytes: 1, SHA256: "x", Status: status, CreatedAt: now,
	}
	if status == domain.AttachmentPending {
		require.NoError(t, store.CreateAttachment(&a))
		return
	}
	msg, _, err := store.SendMessage(channelID, uploaderID, "file", nil, nil, nil)
	require.NoError(t, err)
	a.MessageID, a.AttachedAt = &msg, &now
	if status == domain.AttachmentRemoved {
		a.Removal = &domain.AttachmentRemoval{At: now, Reason: domain.RemovalPrune}
	}
	require.NoError(t, store.(domain.BackupStore).ImportAttachment(a))
}

// ownStore returns the DSN of an empty store of the same kind for a subtest.
func ownStore(t *testing.T, dsn string) string {
	t.Helper()
	if strings.HasPrefix(dsn, "postgres") {
		return freshSchema(t, dsn)
	}
	return filepath.Join(t.TempDir(), "sharkfin.db")
}

// onlyMatches returns a pattern for exactly one channel name. The server creates
// the channels that a policy names, but not those of a pattern.
func onlyMatches(name string) string {
	last := len(name) - 1
	return name[:last] + "[" + name[last:] + "]"
}

// savedTeams gives the server a Hive that is down and a team list that it
// confirmed some time ago.
func savedTeams(t *testing.T, store domain.Store, cfg *pkgdaemon.ServerConfig, age time.Duration, list ...domain.Team) {
	t.Helper()
	h := teamstest.New(t)
	h.SetResponse(http.StatusInternalServerError, "")
	require.NoError(t, store.SaveTeamSnapshot(domain.TeamSnapshot{Teams: list, CheckedAt: time.Now().Add(-age).UTC()}))
	cfg.Hive = &h.Config
}

// The answers for the state that the contract describes. Sharkfin's channel
// rules only allow, so the channels with a denial have no counterpart here.
func TestCheckAttachmentAccessVectors(t *testing.T) {
	v := loadAccessVectors(t)
	forEachDSN(t, func(t *testing.T, dsn string) {
		for _, directory := range []string{"current", "stale", "missing"} {
			t.Run(directory, func(t *testing.T) { runAccessVectors(t, v, ownStore(t, dsn), directory) })
		}
	})
}

func runAccessVectors(t *testing.T, v accessVectors, dsn, directory string) {
	names := map[string]string{} // by identity ID in the vectors
	for _, i := range v.Fort.Identities {
		names[i.ID] = i.Username
	}
	rules := func(list []string) []string {
		out := []string{}
		for _, entry := range list {
			out = append(out, strings.TrimPrefix(entry, "user:"))
		}
		return out
	}
	skipped := map[string]bool{}
	var channels []map[string]any
	for _, ch := range v.Fort.Channels {
		if len(ch.Read.Deny) > 0 {
			skipped[ch.ID] = true
			continue
		}
		channels = append(channels, map[string]any{"channel": onlyMatches(ch.ID), "read": rules(ch.Read.Allow)})
	}
	require.Equal(t, []string{"*"}, v.Fort.History.Allow)
	history := []string{}
	for _, i := range v.Fort.Identities {
		if !slices.Contains(v.Fort.History.Deny, "user:"+i.Username) {
			history = append(history, i.ID)
		}
	}
	pol := policyJSON(t, map[string]any{
		"groups": v.Fort.PolicyGroups, "channels": channels,
		"sharkfin": []map[string]any{
			{"id": "history", "principals": history, "capabilities": []string{"sharkfin:channel:read"}},
			{"id": "check", "principals": []string{"flow"}, "capabilities": []string{checkAccessCapability}},
		},
	})

	s := startTwoIssuerServer(t, dsn, pol, withMedia, func(t *testing.T, store domain.Store, cfg *pkgdaemon.ServerConfig) {
		require.NoError(t, store.SetSetting(domain.SettingPolicyUnified, "true"))
		_, err := store.UpsertIdentity("sub-owner", "owner", "", "user", "user") // the first one becomes admin
		require.NoError(t, err)
		cfg.ExtraOIDC[0].Namespace = &auth.Namespace{PrincipalPrefix: v.Fort.Issuers[1].Prefix, UsernamePrefix: "p-", GroupPrefix: "partner:"}
		var list []domain.Team
		for slug, members := range v.Fort.Teams {
			team := domain.Team{ID: "tm-" + slug, Slug: slug}
			for _, m := range members {
				team.Members = append(team.Members, domain.TeamMember{Kind: "user", Principal: m, Username: names[m]})
			}
			list = append(list, team)
		}
		switch directory {
		case "current":
			savedTeams(t, store, cfg, 0, list...)
		case "stale":
			savedTeams(t, store, cfg, 25*time.Hour, list...)
		}
	})
	urls := strings.NewReplacer(v.Fort.Issuers[0].Issuer, s.internal.URL, v.Fort.Issuers[1].Issuer, s.testers.URL)

	idents := map[string]*domain.Identity{}
	for _, i := range v.Fort.Identities {
		first := i.SignIns[0]
		claims := claimsOf(first.Subject, i.Username)
		if len(i.CachedGroups) > 0 {
			claims["groups"] = i.CachedGroups
		}
		var err error
		if first.Issuer == v.Fort.Issuers[1].Issuer {
			idents[i.ID], err = s.store.UpsertExternalIdentity(i.ID, "p-"+i.Username, "", "user", "user")
			require.NoError(t, err)
			for _, pair := range i.SignIns {
				require.NoError(t, s.store.RecordExternalSignIn(domain.ExternalSignIn{
					IdentityID: idents[i.ID].ID, AuthID: i.ID, Issuer: urls.Replace(pair.Issuer), Subject: pair.Subject,
				}))
			}
		} else {
			idents[i.ID], err = s.store.UpsertIdentity(i.ID, i.Username, "", "user", "user")
			require.NoError(t, err)
			if len(i.CachedGroups) > 0 {
				_, _, err := auth.NewSessionManager(s.store, time.Hour).Create(idents[i.ID].ID, "oidc", i.CachedGroups)
				require.NoError(t, err)
			}
		}
		if i.CachedRole != "" {
			require.NoError(t, s.store.SetUserRole(i.Username, i.CachedRole))
		}
	}
	ids := map[string]int64{}
	for _, ch := range v.Fort.Channels {
		var members []string
		for _, m := range ch.Members {
			members = append(members, idents[m].ID)
		}
		kind := "channel"
		if ch.Kind == "dm" {
			kind = "dm"
		}
		id, err := s.store.CreateChannel(ch.ID, ch.Kind == "public", members, kind)
		require.NoError(t, err)
		ids[ch.ID] = id
	}
	for _, i := range v.Fort.Identities {
		if i.Deactivated {
			_, err := s.store.SetIdentityDeactivated(i.Username, true)
			require.NoError(t, err)
		}
	}
	channelOf := map[string]string{}
	for _, a := range v.Fort.Attachments {
		channelOf[a.ID] = a.Channel
		if !slices.Contains([]string{domain.AttachmentPending, domain.AttachmentAttached, domain.AttachmentRemoved}, a.Status) {
			continue // the database refuses a status it doesn't know
		}
		storeAttachment(t, s.store, a.ID, a.Status, idents[a.Uploader].ID, ids[a.Channel])
	}

	flow := s.keyOf("flow", "service")
	ran := 0
	for _, c := range v.Checks {
		if c.Directory != directory || skipped[channelOf[c.AttachmentID]] {
			continue
		}
		ran++
		requireAccess(t, flow, c.AttachmentID, urls.Replace(c.Issuer), c.Subject, c.Allowed, c.ID)
	}
	require.NotZero(t, ran)

	if directory != "current" {
		return
	}
	town := v.Fort.Attachments[0].ID
	for _, r := range v.Requests {
		code, out := checkAccess(t, flow, town, string(r.Body))
		require.Equal(t, http.StatusOK, code, "%s: %s", r.ID, out)
	}
	for _, r := range v.InvalidRequests {
		code, out := checkAccess(t, flow, town, string(r.Body))
		require.Equal(t, http.StatusBadRequest, code, "%s: %s", r.ID, out)
	}
	code, _ := checkAccess(t, flow, town, `{"issuer":"x","subject":"`+"\xff"+`"}`)
	require.Equal(t, http.StatusBadRequest, code)
}

// Who may ask, before and after the policy's rules are activated.
func TestCheckAttachmentAccessCallers(t *testing.T) {
	v := loadAccessVectors(t)
	groups := map[string][]string{"super_admin": {}, "callers": {}}
	var grants []map[string]any
	for _, c := range v.Callers {
		principal := c.ID
		if c.AdditionalIssuer {
			principal = "tester:" + c.ID
		} else {
			groups["callers"] = append(groups["callers"], c.ID)
		}
		if c.SuperAdmin {
			groups["super_admin"] = append(groups["super_admin"], c.ID)
		}
		var valid []string
		for _, g := range c.Grants {
			// A policy with these two is refused as a whole.
			if g != "sharkfin:*" && g != "sharkfin:attachments:*" {
				valid = append(valid, g)
			}
		}
		if len(valid) > 0 {
			grants = append(grants, map[string]any{"id": c.ID, "principals": []string{principal}, "capabilities": valid})
		}
	}
	pol := policyJSON(t, map[string]any{
		"groups": groups, "sharkfin": grants,
		"channels": []map[string]any{{"channel": "*", "read": []string{"*"}}},
	})
	for _, unified := range []string{"false", "true"} {
		t.Run("activated="+unified, func(t *testing.T) {
			forEachDSN(t, func(t *testing.T, dsn string) {
				s := startTwoIssuerServer(t, dsn, pol, withMedia, func(t *testing.T, store domain.Store, _ *pkgdaemon.ServerConfig) {
					require.NoError(t, store.SetSetting(domain.SettingPolicyUnified, unified))
				})
				for _, c := range v.Callers {
					var who credential
					switch {
					case c.Type == nil:
						who = s.as("")
					case c.AdditionalIssuer:
						claims := claimsOf(c.ID, "outsider")
						claims["type"] = *c.Type
						who = s.as(s.testers.sign(claims))
					case *c.Type == "service", *c.Type == "agent":
						who = s.keyOf(c.ID, *c.Type)
					default:
						claims := claimsOf("sub-"+c.ID, c.ID)
						claims["type"] = *c.Type
						who = s.as(s.internal.sign(claims))
					}
					code, out := checkAccess(t, who, "att_1", accessBody(t, s.internal.URL, "nobody"))
					require.Equal(t, c.Status, code, "%s: %s", c.ID, out)
					if c.Status == http.StatusForbidden {
						// The body and the ID aren't looked at.
						again, same := checkAccess(t, who, "att_00000000000000000000000000000001", `{`)
						require.Equal(t, code, again, c.ID)
						require.Equal(t, out, same, c.ID)
					}
				}
			})
		})
	}
}

// lockedBuffer collects the log of a running server.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// While the database roles decide, for super admins, and for token groups that
// would make somebody an agent.
func TestCheckAttachmentAccessPeople(t *testing.T) {
	const (
		private = "att_00000000000000000000000000000001"
		public  = "att_00000000000000000000000000000002"
		team    = "att_00000000000000000000000000000003"
		denied  = "att_00000000000000000000000000000004"
	)
	const pol = `{
		"groups": {"super_admin": ["root"], "human": ["root", "nia", "bot-like"], "agent-build": ["bot-like"], "services": ["flow"]},
		"channels": [{"channel": "denie[d]", "read": ["root"]}, {"channel": "vaul[t]", "read": ["root", "nia", "boot"]}],
		"sharkfin": [
			{"id": "check", "principals": ["flow"], "capabilities": ["sharkfin:attachments:check_access"]},
			{"id": "history", "principals": ["type:user"], "capabilities": ["sharkfin:channel:read"]},
			{"id": "history-nia", "principals": ["nia"], "capabilities": ["sharkfin:channel:read"]}
		]
	}`
	logs := &lockedBuffer{}
	log.SetOutput(logs)
	defer log.SetOutput(os.Stderr)
	forEachDSN(t, func(t *testing.T, dsn string) {
		for _, unified := range []string{"false", "true"} {
			t.Run("activated="+unified, func(t *testing.T) {
				s := startTwoIssuerServer(t, ownStore(t, dsn), pol, withMedia, func(t *testing.T, store domain.Store, cfg *pkgdaemon.ServerConfig) {
					require.NoError(t, store.SetSetting(domain.SettingPolicyUnified, unified))
					cfg.BootstrapSuperAdmins = auth.ParseBootstrapSuperAdmins("sub:sub-boot")
					savedTeams(t, store, cfg, 0, domain.Team{ID: "tm-red", Slug: "red", Members: []domain.TeamMember{{Kind: "user", Principal: "sub-nia", Username: "nia"}}})
				})
				who := map[string]string{}
				tokens := map[string]string{}
				for _, name := range []string{"root", "nia", "bot-like", "boot"} {
					tokens[name] = s.internal.sign(claimsOf("sub-"+name, name))
					s.session(http.MethodGet, tokens[name], http.StatusOK)
					ident, err := s.store.GetIdentityByUsername(name)
					require.NoError(t, err)
					who[name] = ident.ID
				}
				// Only a group in the token lets this one in, also when it was here before.
				claims := claimsOf("sub-guest", "guest")
				claims["groups"] = []string{"human"}
				tokens["guest"] = s.internal.sign(claims)
				s.session(http.MethodGet, tokens["guest"], http.StatusOK)

				for _, c := range []struct {
					name, id string
					public   bool
					members  []string
				}{
					{"vault", private, false, []string{who["nia"]}}, {"town", public, true, nil},
					{"red", team, false, nil}, {"denied", denied, true, []string{who["nia"]}},
				} {
					ch, err := s.store.CreateChannel(c.name, c.public, c.members, "channel")
					require.NoError(t, err)
					if c.id == team {
						require.NoError(t, s.store.(domain.BackupStore).SetChannelProvisioning(ch, domain.ChannelAccess{Audience: domain.AudienceTeam, TeamID: "tm-red"}, ""))
					}
					storeAttachment(t, s.store, c.id, domain.AttachmentAttached, who["nia"], ch)
				}
				flow := s.keyOf("flow", "service")
				check := func(name, id string, viaGet int, allowed bool) {
					t.Helper()
					code, out, err := s.as(tokens[name]).do(http.MethodGet, "/api/v1/attachments/"+id, "")
					require.NoError(t, err)
					require.Equal(t, viaGet, code, "%s %s: %s", name, id, out)
					requireAccess(t, flow, id, s.internal.URL, "sub-"+name, allowed, name+" "+id)
				}
				check("nia", private, 200, true)
				check("nia", public, 200, true)
				check("nia", team, 200, true)
				check("nia", denied, 404, false)
				// Super admins read what they aren't a member of, but not for a copy.
				for _, name := range []string{"root", "boot"} {
					check(name, private, 200, false)
					check(name, team, 200, false)
					check(name, public, 200, true)
				}
				check("root", denied, 200, true)
				check("guest", public, 200, false)
				// The policy makes this one an agent, whom only the roles give history.
				if unified == "true" {
					check("bot-like", public, 403, false)
				} else {
					check("bot-like", public, 200, true)
				}

				// A name rule is certain. "type:user" isn't: a token group could
				// make this one an agent.
				_, err := s.store.UpsertIdentity("sub-ann", "ann", "", "user", "user")
				require.NoError(t, err)
				revised := strings.Replace(pol, `"root", "nia", "bot-like"]`, `"root", "nia", "bot-like", "ann"]`, 1)
				require.NotEqual(t, pol, revised)
				code, out, err := s.as(tokens["root"]).do(http.MethodPut, "/api/v1/admin/policy", policyJSON(t, map[string]any{"policy": revised}))
				require.NoError(t, err)
				require.Equal(t, http.StatusOK, code, out)
				requireAccess(t, flow, public, s.internal.URL, "sub-ann", unified == "false", "ann")

				// Not even an admin's mistake makes an agent's account a person.
				require.NoError(t, s.store.SetUserType("nia", "agent"))
				requireAccess(t, flow, public, s.internal.URL, "sub-nia", false, "agent")
			})
		}
	})
	var audit []string
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, "audit: attachment access check") {
			audit = append(audit, line)
		}
	}
	require.NotEmpty(t, audit)
	for _, want := range []string{"service=flow", "issuer=http", "subject=sub-nia", "attachment_id=" + private, "allowed=true"} {
		require.Contains(t, audit[0], want)
	}
	for _, leak := range []string{"secret-plan", "vault"} {
		require.NotContains(t, strings.Join(audit, "\n"), leak)
	}
}

// Without a policy the stored roles decide, and nobody holds the capability.
func TestCheckAttachmentAccessWithoutPolicy(t *testing.T) {
	forEachDSN(t, func(t *testing.T, dsn string) {
		s := startTwoIssuerServer(t, dsn, "", withMedia)
		for _, kind := range []string{"service", "user"} {
			c := s.keyOf("some-"+kind, kind)
			require.NoError(t, s.store.SetUserRole("some-"+kind, "super_admin"))
			code, _ := checkAccess(t, c, "att_1", accessBody(t, s.internal.URL, "sub-1"))
			require.Equal(t, http.StatusForbidden, code, kind)
		}
	})
}
