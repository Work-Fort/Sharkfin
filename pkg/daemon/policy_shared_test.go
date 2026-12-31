// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	policyv1 "github.com/Work-Fort/Proto/gen/go/workfort/policy/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

const sharedTestPolicy = `{
	// keep me
	"groups": {"super_admin": ["owner"], "admin": ["infra"], "human": ["bob", "dbadmin", "dbsuper"], "devs": ["bob"]},
	"channels": [
		{"channel": "*", "read": ["group:admin"], "write": ["group:admin"], "manage": ["group:admin"]},
		{"channel": "general", "read": ["group:human"], "write": ["group:human"]},
		{"channel": "secret", "read": ["bob"], "write": ["bob"]}
	],
	"sharkfin_tests": [{"name": "bob reads", "principal": "bob", "resource": {"channel": "general"}, "allow": ["sharkfin:channel:read"]}]
}`

type policyEnv struct {
	t     *testing.T
	store domain.Store
	rel   *policy.Reloader
	rest  *RESTHandler
	mux   *http.ServeMux
	ids   map[string]*domain.Identity
}

// newPolicyEnv has a super admin (owner) and a delegated one (infra) from the
// policy, both kinds from the database only, and a user (bob).
func newPolicyEnv(t *testing.T, raw string) *policyEnv {
	t.Helper()
	store, hub, _ := notifTestSetup(t)
	e := &policyEnv{t: t, store: store, ids: map[string]*domain.Identity{}}
	for _, who := range [][2]string{{"infra", domain.RoleAdmin}, {"owner", domain.RoleSuperAdmin}, {"dbsuper", domain.RoleSuperAdmin}, {"dbadmin", domain.RoleAdmin}, {"bob", domain.RoleUser}} {
		ident, err := store.UpsertIdentity("uuid-"+who[0], who[0], who[0], "user", who[1]) // the first one becomes an admin
		require.NoError(t, err)
		require.Equal(t, who[1], ident.Role)
		e.ids[who[0]] = ident
	}
	for name, public := range map[string]bool{"random": true, "secret": false} {
		_, err := store.CreateChannel(name, public, []string{e.ids["owner"].ID}, "channel")
		require.NoError(t, err)
	}
	e.rel = policy.NewDynamicReloader(nil, nil)
	if raw != "" {
		pol, err := policy.Parse([]byte(raw))
		require.NoError(t, err)
		_, err = store.SavePolicyRevision(raw, "owner", "base")
		require.NoError(t, err)
		e.rel.SetPolicy(pol, []byte(raw))
	}
	hub.SetPolicy(e.rel)
	e.rest = NewRESTHandler(store, hub, nil)
	e.rest.SetPolicy(e.rel)
	e.mux = http.NewServeMux()
	for route, fn := range map[string]http.HandlerFunc{
		"GET /api/v1/policy/shared":                      e.rest.handleSharedGetPolicy,
		"PUT /api/v1/policy/shared":                      e.rest.handleSharedReplacePolicy,
		"POST /api/v1/policy/shared/validate":            e.rest.handleSharedValidatePolicy,
		"POST /api/v1/policy/shared/eval":                e.rest.handleSharedEvalPolicy,
		"GET /api/v1/policy/shared/capabilities":         e.rest.handleSharedCapabilities,
		"GET /api/v1/policy/shared/revisions":            e.rest.handleSharedListRevisions,
		"GET /api/v1/policy/shared/revisions/{revision}": e.rest.handleSharedGetRevision,
		"POST /api/v1/policy/shared/rollback":            e.rest.handleSharedRollbackPolicy,
		"GET /api/v1/admin/policy/activation":            e.rest.handleGetPolicyActivation,
		"POST /api/v1/admin/policy/activation":           e.rest.handleActivatePolicy,
		"DELETE /api/v1/admin/policy/activation":         e.rest.handleDeactivatePolicy,
		"PUT /api/v1/admin/policy":                       e.rest.handleAdminSetPolicy,
		"PUT /api/v1/admin/settings":                     e.rest.handleAdminSetSetting,
		"PUT /api/v1/admin/identities/{username}/role":   e.rest.handleAdminSetUserRole,
	} {
		e.mux.HandleFunc(route, fn)
	}
	return e
}

func (e *policyEnv) do(who, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{ID: "uuid-" + who, Username: who, Type: "user"}))
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

func (e *policyEnv) call(who, method, target string, req, res proto.Message, want int) string {
	e.t.Helper()
	body := ""
	if req != nil {
		raw, err := wire.Marshal(req)
		require.NoError(e.t, err)
		body = string(raw)
	}
	rec := e.do(who, method, target, body)
	require.Equal(e.t, want, rec.Code, rec.Body.String())
	if res != nil {
		require.NoError(e.t, wire.Unmarshal(rec.Body.Bytes(), res), rec.Body.String())
	}
	return rec.Body.String()
}

func (e *policyEnv) get(who string) *policyv1.GetPolicyResponse {
	e.t.Helper()
	var res policyv1.GetPolicyResponse
	e.call(who, "GET", "/api/v1/policy/shared", nil, &res, 200)
	return &res
}

func hujsonDraft(raw string) *policyv1.PolicyDraft {
	return &policyv1.PolicyDraft{Source: &policyv1.PolicyDraft_Hujson{Hujson: raw}}
}

func (e *policyEnv) put(who, raw string, base *int64, want int) string {
	e.t.Helper()
	return e.call(who, "PUT", "/api/v1/policy/shared", &policyv1.ReplacePolicyRequest{Draft: hujsonDraft(raw), BaseRevision: base}, nil, want)
}

func (e *policyEnv) preview() *policyActivationReport {
	e.t.Helper()
	rec := e.do("owner", "GET", "/api/v1/admin/policy/activation", "")
	require.Equal(e.t, 200, rec.Code, rec.Body.String())
	var r policyActivationReport
	require.NoError(e.t, json.Unmarshal(rec.Body.Bytes(), &r))
	return &r
}

func (e *policyEnv) activate(who string, r *policyActivationReport, accept bool) *httptest.ResponseRecorder {
	return e.do(who, "POST", "/api/v1/admin/policy/activation",
		fmt.Sprintf(`{"base_revision":%d,"report_sha256":%q,"accept_differences":%t}`, r.Revision, r.ReportSHA256, accept))
}

func (e *policyEnv) mustActivate() {
	e.t.Helper()
	rec := e.activate("owner", e.preview(), true)
	require.Equal(e.t, 200, rec.Code, rec.Body.String())
	require.True(e.t, e.rel.Unified())
}

func (e *policyEnv) latest() int64 {
	e.t.Helper()
	rev, err := e.store.GetLatestPolicyRevision()
	require.NoError(e.t, err)
	if rev == nil {
		return 0
	}
	return rev.Version
}

func TestSharedPolicyReadEditRollback(t *testing.T) {
	e := newPolicyEnv(t, sharedTestPolicy)
	require.Equal(t, 403, e.do("bob", "GET", "/api/v1/policy/shared", "").Code)

	got := e.get("infra")
	require.True(t, got.GetCanReplace())
	snap := got.GetSnapshot()
	require.EqualValues(t, 1, snap.GetRevision().GetRevision())
	require.Equal(t, policySHA([]byte(sharedTestPolicy)), snap.GetRevision().GetSha256())
	require.Equal(t, sharedTestPolicy, snap.GetHujson())

	// A structured edit by the delegated admin keeps the comment.
	p := snap.GetPolicy()
	for _, g := range p.Groups {
		if g.Name == "devs" {
			g.Members = append(g.Members, "carol")
		}
	}
	req := &policyv1.ReplacePolicyRequest{Draft: &policyv1.PolicyDraft{Source: &policyv1.PolicyDraft_Policy{Policy: p}}, BaseRevision: proto.Int64(1), Note: "carol"}
	var saved policyv1.ReplacePolicyResponse
	e.call("infra", "PUT", "/api/v1/policy/shared", req, &saved, 200)
	require.True(t, saved.GetSaved())
	require.EqualValues(t, 2, saved.GetRevision().GetRevision())
	require.Len(t, saved.GetReport().GetTests(), 1)
	require.Contains(t, string(e.rel.Raw()), "// keep me")
	require.Contains(t, e.rel.Current().Groups["devs"], "carol")

	// The same base again is stale, for both tiers.
	e.call("infra", "PUT", "/api/v1/policy/shared", req, nil, 409)
	e.call("owner", "PUT", "/api/v1/policy/shared", req, nil, 409)
	require.EqualValues(t, 2, e.latest())

	// Invalid documents and failing tests save nothing, and the last good policy stays.
	body := e.put("owner", `{"groups": {"super_admin": ["owner"]}, "sharkfin": [{"id": "x", "principals": ["bob"], "capabilities": ["nope"]}]}`, nil, 422)
	require.Contains(t, body, "unknown_permission")
	body = e.put("owner", strings.Replace(sharedTestPolicy, `"read": ["group:human"]`, `"read": []`, 1), nil, 422)
	require.Contains(t, body, `"test_name":"bob reads"`)
	e.put("owner", `{`, nil, 422)
	require.EqualValues(t, 2, e.latest())
	require.Contains(t, e.rel.Current().Groups["devs"], "carol")

	// Rollback runs the tests too.
	back := &policyv1.RollbackPolicyRequest{Revision: 1, BaseRevision: proto.Int64(2)}
	e.call("bob", "POST", "/api/v1/policy/shared/rollback", back, nil, 403)
	var rolled policyv1.RollbackPolicyResponse
	e.call("infra", "POST", "/api/v1/policy/shared/rollback", back, &rolled, 200)
	require.EqualValues(t, 3, rolled.GetRevision().GetRevision())
	require.EqualValues(t, 1, rolled.GetRevision().GetRolledBackFrom())
	require.Equal(t, sharedTestPolicy, string(e.rel.Raw()))
	e.call("owner", "POST", "/api/v1/policy/shared/rollback", back, nil, 409)
	bad := strings.Replace(sharedTestPolicy, `"read": ["group:human"]`, `"read": []`, 1)
	_, err := e.store.SavePolicyRevision(bad, "x", "written around the check")
	require.NoError(t, err)
	_, err = e.store.SavePolicyRevision(sharedTestPolicy, "x", "")
	require.NoError(t, err)
	e.call("owner", "POST", "/api/v1/policy/shared/rollback", &policyv1.RollbackPolicyRequest{Revision: 4}, nil, 422)
	e.call("owner", "POST", "/api/v1/policy/shared/rollback", &policyv1.RollbackPolicyRequest{Revision: 99}, nil, 404)

	var page policyv1.ListPolicyRevisionsResponse
	e.call("infra", "GET", "/api/v1/policy/shared/revisions?limit=2", nil, &page, 200)
	require.Len(t, page.GetRevisions(), 2)
	require.EqualValues(t, 5, page.GetRevisions()[0].GetRevision())
	require.EqualValues(t, 4, page.GetNextBefore())
	var rest policyv1.ListPolicyRevisionsResponse
	e.call("infra", "GET", "/api/v1/policy/shared/revisions?before=4", nil, &rest, 200)
	require.Len(t, rest.GetRevisions(), 3)
	require.Nil(t, rest.NextBefore)
	require.NotEmpty(t, rest.GetRevisions()[0].GetSha256())
	for i := 0; i < 200; i++ {
		_, err = e.store.SavePolicyRevision(sharedTestPolicy, "x", "")
		require.NoError(t, err)
	}
	var full policyv1.ListPolicyRevisionsResponse
	e.call("infra", "GET", "/api/v1/policy/shared/revisions?limit=500", nil, &full, 200)
	require.Len(t, full.GetRevisions(), 200)
	require.EqualValues(t, 6, full.GetNextBefore())
	var one policyv1.GetPolicyRevisionResponse
	e.call("infra", "GET", "/api/v1/policy/shared/revisions/1", nil, &one, 200)
	require.Equal(t, sharedTestPolicy, one.GetSnapshot().GetHujson())
	require.Equal(t, 404, e.do("infra", "GET", "/api/v1/policy/shared/revisions/999", "").Code)
}

// An admin who isn't a super admin saves everything but a change to who is one,
// on every route that saves, and validate says so beforehand.
func TestSharedPolicyAdminBoundary(t *testing.T) {
	draft := func(old, new string) string {
		require.Contains(t, sharedTestPolicy, old)
		return strings.Replace(sharedTestPolicy, old, new, 1)
	}
	section := func(json string) string { return draft(`"sharkfin_tests"`, json+`, "sharkfin_tests"`) }
	rule := func(perm string) string {
		return section(`"sharkfin": [{"id": "read", "principals": ["*"], "capabilities": ["sharkfin:channel:read"]}, {"id": "x", "principals": ["service-flow"], "capabilities": ["` + perm + `"]}]`)
	}
	routes := map[string]func(e *policyEnv, raw string) *httptest.ResponseRecorder{
		"shared": func(e *policyEnv, raw string) *httptest.ResponseRecorder {
			body, err := wire.Marshal(&policyv1.ReplacePolicyRequest{Draft: hujsonDraft(raw)})
			require.NoError(t, err)
			return e.do("infra", "PUT", "/api/v1/policy/shared", string(body))
		},
		"admin": func(e *policyEnv, raw string) *httptest.ResponseRecorder {
			body, err := json.Marshal(map[string]string{"policy": raw})
			require.NoError(t, err)
			return e.do("infra", "PUT", "/api/v1/admin/policy", string(body))
		},
	}
	allowed := map[string]string{
		"check_access":           rule("sharkfin:attachments:check_access"),
		"live design access":     rule("sharkfin:live_designs:check_access"),
		"provisioning":           rule("sharkfin:provisioning:delegate"),
		"settings":               rule("sharkfin:settings:admin"),
		"legacy manage_roles":    rule("manage_roles"),
		"policy:delegate":        rule("sharkfin:policy:delegate"),
		"new admin":              draft(`"admin": ["infra"]`, `"admin": ["infra", "bob"]`),
		"admin into a group":     draft(`"human": ["bob"`, `"human": ["infra", "bob"`),
		"share":                  draft(`{"channel": "general"`, `{"channel": "random", "share": ["carol"]}, {"channel": "general"`),
		"handle":                 section(`"handles": [{"handle": "held", "claim": ["carol"]}, {"handle": "x-*", "claim": ["*"]}]`),
		"dms":                    section(`"dms": [{"from": ["*"], "to": ["group:admin"]}], "strict_senders": ["bob"]`),
		"autocomplete":           section(`"autocomplete": {"hide_handle_holders": true}`),
		"public_channels_always": section(`"public_channels_always": {"read": ["carol"]}`),
		"wake":                   section(`"wake": {"subscribers": ["service-flow"], "callers": ["carol"]}`),
		"removed test":           draft(`{"name": "bob reads", "principal": "bob", "resource": {"channel": "general"}, "allow": ["sharkfin:channel:read"]}`, ``),
	}
	refused := map[string]string{
		"new super admin":     draft(`"super_admin": ["owner"]`, `"super_admin": ["owner", "infra"]`),
		"removed super admin": draft(`"super_admin": ["owner"]`, `"super_admin": ["dbsuper"]`),
	}
	for _, perm := range []string{"sharkfin:policy:admin", "*", "sharkfin:*", "sharkfin:policy:*", "*:policy:admin", "sharkfin:*:admin"} {
		refused["grant "+perm] = rule(perm)
	}
	for route, save := range routes {
		for name, raw := range allowed {
			t.Run(route+" allows "+name, func(t *testing.T) {
				e := newPolicyEnv(t, sharedTestPolicy)
				rec := save(e, raw)
				require.Equal(t, 200, rec.Code, rec.Body.String())
				require.Equal(t, raw, string(e.rel.Raw()))
				// The way back is a rollback.
				e.call("infra", "POST", "/api/v1/policy/shared/rollback", &policyv1.RollbackPolicyRequest{Revision: 1}, nil, 200)
				require.Equal(t, sharedTestPolicy, string(e.rel.Raw()))
			})
		}
		for name, raw := range refused {
			t.Run(route+" refuses "+name, func(t *testing.T) {
				e := newPolicyEnv(t, sharedTestPolicy)
				var v policyv1.ValidatePolicyResponse
				e.call("infra", "POST", "/api/v1/policy/shared/validate", &policyv1.ValidatePolicyRequest{Draft: hujsonDraft(raw)}, &v, 200)
				require.False(t, v.GetReport().GetValid())
				require.Contains(t, v.String(), "policy_admin_required")
				rec := save(e, raw)
				require.Equal(t, 403, rec.Code, rec.Body.String())
				require.Contains(t, rec.Body.String(), "only super_admin")
				require.EqualValues(t, 1, e.latest())
				require.Equal(t, sharedTestPolicy, string(e.rel.Raw()))
			})
		}
	}
}

// Rolling back is a change like any other: an admin may not undo or redo what a
// super admin changed about super admins.
func TestSharedPolicyAdminRollsBackExceptSuperAdmins(t *testing.T) {
	const superRule = `"sharkfin": [{"id": "read", "principals": ["*"], "capabilities": ["sharkfin:channel:read"]}, {"id": "root", "principals": ["group:devs"], "capabilities": ["sharkfin:policy:admin"]}], "sharkfin_tests"`
	for name, changed := range map[string]string{
		"group": strings.Replace(sharedTestPolicy, `["owner"]`, `["owner", "dbsuper"]`, 1),
		"rule":  strings.Replace(sharedTestPolicy, `"sharkfin_tests"`, superRule, 1),
	} {
		t.Run(name, func(t *testing.T) {
			e := newPolicyEnv(t, sharedTestPolicy)
			e.put("owner", changed, nil, 200)
			back := &policyv1.RollbackPolicyRequest{Revision: 1}
			require.Contains(t, e.call("infra", "POST", "/api/v1/policy/shared/rollback", back, nil, 403), "only super_admin")
			require.EqualValues(t, 2, e.latest())
			e.put("infra", strings.Replace(changed, `{"channel": "general"`, `{"channel": "random", "share": ["bob"]}, {"channel": "general"`, 1), nil, 200)
			e.call("infra", "POST", "/api/v1/policy/shared/rollback", &policyv1.RollbackPolicyRequest{Revision: 2}, nil, 200)
			if name == "rule" { // the group that the rule names is locked with it
				require.Contains(t, e.put("infra", strings.Replace(changed, `"devs": ["bob"]`, `"devs": ["bob", "infra"]`, 1), nil, 403), "groups.devs")
			}
			e.call("owner", "POST", "/api/v1/policy/shared/rollback", back, nil, 200)
		})
	}
}

// A delegated admin manages the rules of every channel, for any group, on every
// route that saves. Who is a super admin stays with super admins, and others may
// save nothing.
func TestDelegatedAdminManagesChannelRules(t *testing.T) {
	const anchor = `{"channel": "general"`
	base := strings.Replace(sharedTestPolicy, `"devs": ["bob"]`, `"devs": ["bob"], "agent-operations": ["infra", "bob"]`, 1)
	hujson := func(who string, e *policyEnv, raw string) *httptest.ResponseRecorder {
		body, err := json.Marshal(map[string]string{"policy": raw})
		require.NoError(t, err)
		return e.do(who, "PUT", "/api/v1/admin/policy", string(body))
	}
	shared := func(who string, e *policyEnv, raw string) *httptest.ResponseRecorder {
		body, err := wire.Marshal(&policyv1.ReplacePolicyRequest{Draft: hujsonDraft(raw)})
		require.NoError(t, err)
		return e.do(who, "PUT", "/api/v1/policy/shared", string(body))
	}
	// What the CLI and the admin UI send.
	structured := func(who string, e *policyEnv, raw string) *httptest.ResponseRecorder {
		pol, err := policy.Parse([]byte(raw))
		require.NoError(t, err)
		draft, err := pol.Shared()
		require.NoError(t, err)
		body, err := wire.Marshal(&policyv1.ReplacePolicyRequest{Draft: &policyv1.PolicyDraft{Source: &policyv1.PolicyDraft_Policy{Policy: draft}}})
		require.NoError(t, err)
		return e.do(who, "PUT", "/api/v1/policy/shared", string(body))
	}
	for route, save := range map[string]func(string, *policyEnv, string) *httptest.ResponseRecorder{"admin": hujson, "shared": shared, "structured": structured} {
		for _, activated := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s activated=%t", route, activated), func(t *testing.T) {
				start := base
				if activated {
					start = strings.Replace(base, `"sharkfin_tests"`, `"sharkfin": [{"id": "admins", "principals": ["group:admin"], "capabilities": ["sharkfin:policy:delegate"]}, {"id": "users", "principals": ["type:user", "type:agent"], "capabilities": ["sharkfin:channel:read"]}], "sharkfin_tests"`, 1)
				}
				e := newPolicyEnv(t, start)
				if activated {
					e.mustActivate()
				}
				ops := policy.Person{Subject: e.ids["bob"].AuthID, Username: "bob"}
				for _, channel := range []string{"trellis", "trellis-*", "random", "vault"} {
					name := strings.Replace(channel, "*", "x", 1)
					with := strings.Replace(start, anchor, `{"channel": "`+channel+`", "read": ["group:agent-operations"], "write": ["group:agent-operations"]}, `+anchor, 1)
					changed := strings.Replace(with, `"write": ["group:agent-operations"]`, `"manage": ["group:agent-operations"]`, 1)

					before := e.latest()
					for _, who := range []string{"bob", "nobody"} {
						require.Equal(t, 403, save(who, e, with).Code, "%s %s", who, channel)
					}
					require.Equal(t, before, e.latest())

					rec := save("infra", e, with)
					require.Equal(t, 200, rec.Code, rec.Body.String())
					require.True(t, e.rel.Current().CanChannel(ops, name, "write"), channel)
					rec = save("infra", e, changed)
					require.Equal(t, 200, rec.Code, rec.Body.String())
					require.False(t, e.rel.Current().CanChannel(ops, name, "write"), channel)
					require.True(t, e.rel.Current().CanChannel(ops, name, "manage"), channel)
					rec = save("infra", e, start)
					require.Equal(t, 200, rec.Code, rec.Body.String())
					require.False(t, e.rel.Current().CanChannel(ops, name, "manage"), channel)
					require.Equal(t, before+3, e.latest())
				}

				// A channel rule in the same draft doesn't carry anything else through.
				with := strings.Replace(start, anchor, `{"channel": "trellis-*", "read": ["group:agent-operations"]}, `+anchor, 1)
				before := e.latest()
				for name, change := range map[string][2]string{
					"new super admin":     {`"super_admin": ["owner"]`, `"super_admin": ["owner", "infra"]`},
					"removed super admin": {`"super_admin": ["owner"]`, `"super_admin": ["dbsuper"]`},
				} {
					raw := strings.Replace(with, change[0], change[1], 1)
					require.NotEqual(t, with, raw, name)
					rec := save("infra", e, raw)
					require.Equal(t, 403, rec.Code, "%s: %s", name, rec.Body.String())
					require.Contains(t, rec.Body.String(), "only super_admin", name)
				}
				require.Equal(t, before, e.latest())
			})
		}
	}
}

// Managing a public channel is a routine grant, so it must not bring the
// protected right to share files outside the install.
func TestSharedPolicyDelegatedManageGivesNoShare(t *testing.T) {
	e := newPolicyEnv(t, sharedTestPolicy)
	raw := strings.Replace(sharedTestPolicy, `{"channel": "general"`, `{"channel": "random", "read": ["bob"], "manage": ["bob"]}, {"channel": "general"`, 1)
	e.put("infra", raw, proto.Int64(1), 200)

	check := func() {
		t.Helper()
		bob := policy.Person{Subject: e.ids["bob"].AuthID, Username: "bob"}
		require.True(t, e.rel.Current().CanChannel(bob, "random", "manage"))
		require.False(t, e.rel.Current().CanChannel(bob, "random", "share"))
		for capability, want := range map[string]bool{policy.CapChannelManage: true, policy.CapChannelShare: false} {
			for _, req := range []*policyv1.EvalPolicyRequest{
				{Principal: proto.String("bob"), Permission: capability, Resource: map[string]string{"channel": "random"}},
				{Principal: proto.String("bob"), Permission: capability, Anywhere: true},
			} {
				var res policyv1.EvalPolicyResponse
				e.call("infra", "POST", "/api/v1/policy/shared/eval", req, &res, 200)
				require.Equal(t, want, res.GetDecisions()[0].GetAllowed(), req.String())
			}
		}
	}
	check()
	e.mustActivate()
	check()
	perms, err := authorizer{e.store, e.rel}.Permissions("bob")
	require.NoError(t, err)
	require.NotContains(t, perms, permShareMedia)
}

func TestSharedPolicyBuiltInRolesOnlyBeforeTheFirstSave(t *testing.T) {
	e := newPolicyEnv(t, "")
	got := e.get("owner")
	require.EqualValues(t, 0, got.GetSnapshot().GetRevision().GetRevision())
	require.True(t, got.GetCanReplace())
	require.Contains(t, got.GetSnapshot().GetHujson(), "role-user")
	require.True(t, e.get("infra").GetCanReplace())
	e.put("infra", `{"groups": {"super_admin": ["infra"]}}`, proto.Int64(0), 403)
	require.Equal(t, 409, e.do("owner", "GET", "/api/v1/admin/policy/activation", "").Code)
	e.put("infra", `{"groups": {"admin": ["infra"], "devs": ["bob"]}}`, proto.Int64(0), 200)

	// A saved policy that doesn't parse is an error, never the built-in roles.
	_, err := e.store.SavePolicyRevision(`{"groups": 3}`, "x", "")
	require.NoError(t, err)
	rec := e.do("owner", "GET", "/api/v1/policy/shared", "")
	require.Equal(t, 500, rec.Code)
	require.NotContains(t, rec.Body.String(), "role-user")
	e.put("owner", `{"groups": {"super_admin": ["owner"]}}`, nil, 500)
}

func TestSharedPolicyFileModeIsReadOnly(t *testing.T) {
	e := newPolicyEnv(t, "")
	path := filepath.Join(t.TempDir(), "policy.hujson")
	require.NoError(t, os.WriteFile(path, []byte(sharedTestPolicy), 0o600))
	rel, err := policy.NewReloader(t.Context(), path, 0)
	require.NoError(t, err)
	defer rel.Close()
	e.rest.SetPolicy(rel)
	require.False(t, e.get("owner").GetCanReplace())
	require.Equal(t, sharedTestPolicy, e.get("owner").GetSnapshot().GetHujson())
	e.put("owner", sharedTestPolicy, nil, 403)
	r := e.preview()
	require.False(t, r.CanActivate)
	require.Equal(t, 409, e.activate("owner", r, true).Code)

	// Once active, a file without rules doesn't replace the last good one.
	rel.SetUnified(true)
	require.NoError(t, os.WriteFile(path, []byte(`{"groups": {}}`), 0o600))
	require.ErrorIs(t, rel.Reload(), policy.ErrNoRules)
	require.Equal(t, sharedTestPolicy, string(rel.Raw()))
}

func TestSharedPolicyEvalAndCapabilities(t *testing.T) {
	e := newPolicyEnv(t, sharedTestPolicy)
	var caps policyv1.ListCapabilitiesResponse
	body := e.call("infra", "GET", "/api/v1/policy/shared/capabilities", nil, &caps, 200)
	require.Contains(t, body, `"bundles_supported":false`)
	privileged := map[string]bool{}
	aliases := map[string]bool{}
	for _, c := range caps.GetCapabilities() {
		privileged[c.GetName()] = c.GetPrivileged()
		for _, a := range c.GetAliases() {
			aliases[a] = true
		}
	}
	for name, locked := range privileged {
		require.Equal(t, name == policy.CapPolicyAdmin, locked, name)
	}
	perms, err := e.store.GetRolePermissions(domain.RoleSuperAdmin)
	require.NoError(t, err)
	for _, p := range perms {
		require.True(t, aliases[p], "the database permission %s has no capability", p)
	}

	eval := func(req *policyv1.EvalPolicyRequest, want int) *policyv1.EvalPolicyResponse {
		t.Helper()
		var res policyv1.EvalPolicyResponse
		if want != 200 {
			e.call("infra", "POST", "/api/v1/policy/shared/eval", req, nil, want)
			return nil
		}
		e.call("infra", "POST", "/api/v1/policy/shared/eval", req, &res, want)
		return &res
	}
	on := func(ch string) map[string]string { return map[string]string{"channel": ch} }
	eval(&policyv1.EvalPolicyRequest{}, 400)
	eval(&policyv1.EvalPolicyRequest{Permission: "nope"}, 400)
	eval(&policyv1.EvalPolicyRequest{Permission: "history", Anywhere: true, Resource: on("general")}, 400)

	res := eval(&policyv1.EvalPolicyRequest{Principal: proto.String("bob"), Permission: "history", Resource: on("general")}, 200)
	require.Equal(t, policy.CapChannelRead, res.GetPermission())
	require.True(t, res.GetDecisions()[0].GetAllowed())
	require.Equal(t, "channels/general/read", res.GetDecisions()[0].GetSources()[0].GetRule())

	// A rule for a private channel doesn't replace membership. Being an admin
	// or a super admin does for reading, not for writing.
	d := eval(&policyv1.EvalPolicyRequest{Principal: proto.String("bob"), Permission: "sharkfin:channel:read", Resource: on("secret")}, 200).GetDecisions()[0]
	require.False(t, d.GetAllowed())
	require.Equal(t, "not_channel_member", d.GetDeniedReason())
	d = eval(&policyv1.EvalPolicyRequest{Principal: proto.String("dbsuper"), Permission: "sharkfin:channel:read", Resource: on("secret")}, 200).GetDecisions()[0]
	require.True(t, d.GetAllowed())
	require.Equal(t, "super_admin", d.GetSources()[0].GetKind())
	d = eval(&policyv1.EvalPolicyRequest{Principal: proto.String("dbsuper"), Permission: "sharkfin:channel:write", Resource: on("secret")}, 200).GetDecisions()[0]
	require.False(t, d.GetAllowed())
	require.Equal(t, "not_channel_member", d.GetDeniedReason())
	d = eval(&policyv1.EvalPolicyRequest{Principal: proto.String("infra"), Permission: "sharkfin:channel:read", Resource: on("secret")}, 200).GetDecisions()[0]
	require.True(t, d.GetAllowed())
	require.Equal(t, "admin", d.GetSources()[0].GetKind())
	d = eval(&policyv1.EvalPolicyRequest{Principal: proto.String("owner"), Permission: "sharkfin:channel:read", Resource: on("secret")}, 200).GetDecisions()[0]
	require.True(t, d.GetAllowed())
	require.Equal(t, "super_admin", d.GetSources()[0].GetKind())
	require.False(t, eval(&policyv1.EvalPolicyRequest{Principal: proto.String("owner"), Permission: "sharkfin:wake:trigger"}, 200).GetDecisions()[0].GetAllowed(), "explicit only")

	all := eval(&policyv1.EvalPolicyRequest{Principal: proto.String("bob"), Anywhere: true}, 200)
	require.Len(t, all.GetDecisions(), len(policy.Capabilities))

	first := eval(&policyv1.EvalPolicyRequest{Permission: "sharkfin:message:send", Limit: proto.Uint32(2)}, 200)
	require.Len(t, first.GetDecisions(), 2)
	require.EqualValues(t, 5, first.GetTotal())
	next := &policyv1.EvalPolicyRequest{Permission: "sharkfin:message:send", Limit: proto.Uint32(2), PageToken: first.NextPageToken}
	second := eval(next, 200)
	require.Greater(t, second.GetDecisions()[0].GetPrincipal(), first.GetDecisions()[1].GetPrincipal())
	require.EqualValues(t, 1, eval(&policyv1.EvalPolicyRequest{Permission: "sharkfin:message:send", PrincipalQuery: proto.String("BOB")}, 200).GetTotal())
	e.put("infra", strings.Replace(sharedTestPolicy, `"devs": ["bob"]`, `"devs": ["bob", "carol"]`, 1), nil, 200)
	eval(next, 409)
}

func hasDifference(r *policyActivationReport, who, right string) bool {
	for _, d := range r.Differences {
		if d.Username == who {
			for _, l := range append(d.Lost, d.Gained...) {
				if strings.HasPrefix(l, right) {
					return true
				}
			}
		}
	}
	return false
}

// An upgrade changes nothing until a super admin activates, and the preview
// lists each difference and whoever is an administrator only in the database.
func TestPolicyActivation(t *testing.T) {
	e := newPolicyEnv(t, sharedTestPolicy)
	az := authorizer{e.store, e.rel}
	has := func(who, perm string) bool {
		t.Helper()
		ok, err := az.Has(who, perm)
		require.NoError(t, err)
		return ok
	}
	require.True(t, has("dbadmin", "manage_roles"), "the database roles decide")
	require.True(t, has("dbsuper", policy.CapSettingsAdmin))

	r := e.preview()
	require.True(t, r.CanActivate)
	require.False(t, r.Active)
	require.Equal(t, 5, r.Compared)
	only := map[string][]string{}
	for _, d := range r.DatabaseOnly {
		only[d.Username] = d.Rights
	}
	require.Len(t, only, 2)
	require.Contains(t, only["dbsuper"], domain.RoleSuperAdmin)
	require.Contains(t, only["dbsuper"], policy.CapSettingsAdmin)
	require.Contains(t, only["dbsuper"], policy.CapPolicyDelegate)
	require.Contains(t, only["dbadmin"], domain.RoleAdmin)
	require.Contains(t, only["dbadmin"], policy.CapPolicyDelegate)
	require.True(t, hasDifference(r, "dbsuper", policy.CapKeyAdmin))
	require.True(t, hasDifference(r, "dbsuper", "sharkfin:channel:manage on general"))
	require.True(t, hasDifference(r, "dbadmin", policy.CapPolicyDelegate+" (manage_roles)"))
	require.False(t, hasDifference(r, "owner", ""), "%+v", r.Differences)
	require.False(t, hasDifference(r, "bob", ""), "the rules never let bob read or post to secret without joining: %+v", r.Differences)
	require.False(t, hasDifference(r, "infra", ""), "%+v", r.Differences)
	require.Len(t, r.Differences, 2)

	// Who may activate, and with what.
	require.Equal(t, 403, e.activate("bob", r, true).Code)
	rec := e.activate("infra", r, true)
	require.Equal(t, 403, rec.Code, "dbsuper would stop being a super admin")
	require.Contains(t, rec.Body.String(), "dbsuper")
	require.Equal(t, 403, e.activate("dbadmin", r, true).Code, "nor may an admin of the database only")
	require.Equal(t, 409, e.activate("owner", r, false).Code, "differences must be accepted")
	stale := *r
	stale.ReportSHA256 = "0"
	require.Equal(t, 409, e.activate("owner", &stale, true).Code)
	require.Equal(t, 409, e.activate("dbsuper", r, true).Code, "the actor would lose policy:admin")
	require.Equal(t, 400, e.do("owner", "POST", "/api/v1/admin/policy/activation", `{}`).Code)
	require.False(t, e.rel.Unified())
	require.EqualValues(t, 1, e.latest())
	require.NoError(t, e.store.SetUserRole("bob", domain.RoleAdmin))
	require.Equal(t, 409, e.activate("owner", r, true).Code, "rights changed after the preview")
	require.NoError(t, e.store.SetUserRole("bob", domain.RoleUser))
	require.Equal(t, 400, e.do("owner", "PUT", "/api/v1/admin/settings", `{"key":"policy_unified","value":"true"}`).Code, "only activation may switch")

	e.mustActivate()
	v, err := e.store.GetSetting(domain.SettingPolicyUnified)
	require.NoError(t, err)
	require.Equal(t, "true", v)
	require.EqualValues(t, 2, e.latest(), "the rules of the roles are saved")
	require.Contains(t, string(e.rel.Raw()), "// keep me")

	require.False(t, has("dbadmin", "manage_roles"))
	require.False(t, has("dbsuper", policy.CapSettingsAdmin))
	require.True(t, has("infra", "manage_roles"))
	require.True(t, has("owner", policy.CapPolicyAdmin))
	require.True(t, has("bob", "send_message"))
	require.False(t, has("bob", "manage_roles"))
	perms, err := az.Permissions("bob")
	require.NoError(t, err)
	was, err := e.store.GetRolePermissions(domain.RoleUser)
	require.NoError(t, err)
	for _, p := range was {
		if p != "share_media" {
			require.Contains(t, perms, p)
		}
	}
	for name, role := range map[string]string{"owner": domain.RoleSuperAdmin, "infra": domain.RoleAdmin, "dbadmin": domain.RoleUser, "dbsuper": domain.RoleUser} {
		ident, err := e.store.GetIdentityByUsername(name)
		require.NoError(t, err)
		require.Equal(t, role, ident.Role, name)
	}

	// The database roles are read-only now.
	require.Equal(t, 409, e.do("owner", "PUT", "/api/v1/admin/identities/bob/role", `{"role":"admin"}`).Code)

	// No save may leave everyone without rules, or the super admin out.
	e.put("owner", sharedTestPolicy, nil, 422)
	require.Contains(t, e.put("owner", strings.Replace(string(e.rel.Raw()), `"super_admin": ["owner"]`, `"super_admin": ["bob"]`, 1), nil, 422), "lockout")
	// Someone removed from admin stops being one right away.
	e.put("owner", strings.Replace(string(e.rel.Raw()), `["infra"]`, `["bob"]`, 1), nil, 200)
	require.False(t, has("infra", "manage_roles"))
	ident, err := e.store.GetIdentityByUsername("infra")
	require.NoError(t, err)
	require.Equal(t, domain.RoleUser, ident.Role)

	require.Equal(t, 200, e.do("owner", "DELETE", "/api/v1/admin/policy/activation", "").Code)
	require.False(t, e.rel.Unified())
	require.True(t, has("owner", policy.CapPolicyAdmin))
}

// The admin role's rule names groups.admin, which must then list its members.
func TestPolicyPreviewRefusesAdminPrefix(t *testing.T) {
	e := newPolicyEnv(t, `{"groups": {"super_admin": ["owner"], "admin": ["infra", "ops-*"]}}`)
	rec := e.do("owner", "GET", "/api/v1/admin/policy/activation", "")
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "ops-*")
}

// A role permission changed in the database shows up for each one it concerns.
func TestPolicyPreviewComparesEveryPermission(t *testing.T) {
	raw := strings.Replace(sharedTestPolicy, `"sharkfin_tests"`, `"sharkfin": [
		{"id": "admins", "principals": ["group:admin"], "capabilities": ["manage_roles"]},
		{"id": "users", "principals": ["type:user"], "capabilities": ["send_message", "history", {"permission": "create_channel"}, {"permission": "rename_channel", "scope": {"channel": "dev-*"}}]}
	], "sharkfin_tests"`, 1)
	e := newPolicyEnv(t, raw)
	require.NoError(t, e.store.GrantPermission(domain.RoleUser, "rename_channel"))
	r := e.preview()
	require.Empty(t, r.ProposedRules)
	was, err := e.store.GetRolePermissions(domain.RoleUser)
	require.NoError(t, err)
	for _, p := range was {
		c := policy.FindCapability(p)
		require.NotNil(t, c, p)
		switch {
		case c.Default: // no rule names it, so everyone keeps it
			require.False(t, hasDifference(r, "bob", c.Name+" ("), p)
		case policy.InOtherSection(c.Name), c.Name == policy.CapMessageSend, c.Name == policy.CapChannelRead, c.Name == policy.CapChannelCreate:
			require.False(t, hasDifference(r, "bob", c.Name+" ("), p)
		case c.Name == policy.CapChannelRename:
			require.True(t, hasDifference(r, "bob", c.Name+" (rename_channel) outside channels dev-*"), "%+v", r.Differences)
		default:
			require.True(t, hasDifference(r, "bob", c.Name+" ("+p+")"), p)
		}
	}
}

// An admin may switch as long as that leaves the same super admins.
func TestPolicyActivationByAdmin(t *testing.T) {
	e := newPolicyEnv(t, sharedTestPolicy)
	require.NoError(t, e.store.SetUserRole("dbsuper", domain.RoleUser))
	require.Equal(t, 409, e.activate("dbadmin", e.preview(), true).Code, "the actor would lose policy:delegate")
	off := func(who string) *httptest.ResponseRecorder {
		return e.do(who, "DELETE", "/api/v1/admin/policy/activation", "")
	}
	rec := e.activate("infra", e.preview(), true)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.True(t, e.rel.Unified())
	require.Equal(t, 403, off("bob").Code)
	require.Equal(t, 200, off("infra").Code)
	require.False(t, e.rel.Unified())

	// Such a rule only counts while the policy is active, so switching would
	// make bob, and later the unknown zoe, super admins or take it away.
	for _, who := range []string{"bob", "zoe"} {
		raw := strings.Replace(string(e.rel.Raw()), `"sharkfin": [`, `"sharkfin": [{"id": "root", "principals": ["`+who+`"], "capabilities": ["sharkfin:policy:admin"]}, `, 1)
		e.put("owner", raw, nil, 200)
		rec = e.activate("infra", e.preview(), true)
		require.Equal(t, 403, rec.Code, rec.Body.String())
		require.Contains(t, rec.Body.String(), who)
		e.mustActivate()
		require.Equal(t, 403, off("infra").Code)
		require.True(t, e.rel.Unified())
		require.Equal(t, 200, off("owner").Code)
		e.put("owner", strings.Replace(raw, `{"id": "root", "principals": ["`+who+`"], "capabilities": ["sharkfin:policy:admin"]}, `, ``, 1), nil, 200)
	}
}

// Changing whom a private channel is for needs an admin once active, however
// much the rules give to others.
func TestPrivateChannelChangesNeedAdmin(t *testing.T) {
	raw := strings.Replace(sharedTestPolicy, `"read": ["bob"], "write": ["bob"]}`, `"read": ["bob"], "write": ["bob"], "manage": ["bob"]}, {"channel": "random", "manage": ["bob"]}`, 1)
	raw = strings.Replace(raw, `"sharkfin_tests"`, `"sharkfin": [
		{"id": "admins", "principals": ["group:admin"], "capabilities": ["manage_roles"]},
		{"id": "users", "principals": ["type:user"], "capabilities": ["change_channel_visibility", "set_channel_team", "set_default_channel", "history"]}
	], "sharkfin_tests"`, 1)
	e := newPolicyEnv(t, raw)
	e.mustActivate()
	az := authorizer{e.store, e.rel}
	for _, perm := range []string{permChangeChannelVisibility, permSetChannelTeam, permSetDefaultChannel} {
		for who, want := range map[string]map[string]bool{"bob": {"random": true, "secret": false}, "infra": {"random": true, "secret": true}, "owner": {"random": true, "secret": true}} {
			for name, ok := range want {
				ch, err := e.store.GetChannelByRef(name)
				require.NoError(t, err)
				got, err := az.HasOn(who, perm, ch)
				require.NoError(t, err)
				require.Equal(t, ok, got, "%s %s %s", who, perm, name)
			}
		}
	}
	secret, err := e.store.GetChannelByRef("secret")
	require.NoError(t, err)
	for who, ok := range map[string]bool{"bob": false, "infra": true, "owner": true} {
		caller := auth.Identity{ID: "uuid-" + who, Username: who, Type: "user"}
		require.Equal(t, ok, canReadChannel(e.store, e.rel, caller, secret, e.ids[who].ID), who)
	}
}

// A restart keeps the activation, and refuses to start with a policy that
// can't decide instead of going back to the database roles.
func TestServerStartWithActivatedPolicy(t *testing.T) {
	start := func(e *policyEnv) (*Server, error) {
		srv, err := NewServerWithConfig(t.Context(), ServerConfig{
			Addr: "127.0.0.1:0", Store: e.store, PongTimeout: 20 * time.Second, Version: "test",
			OIDC: &auth.OIDCConfig{Issuer: "https://issuer.example.com", ClientID: "test", CacheFile: filepath.Join(t.TempDir(), "oidc-cache.json")},
		})
		if err == nil {
			t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
		}
		return srv, err
	}
	e := newPolicyEnv(t, sharedTestPolicy)
	srv, err := start(e)
	require.NoError(t, err)
	require.False(t, srv.PolicyReloader().Unified(), "an upgrade doesn't activate")
	e.mustActivate()
	srv, err = start(e)
	require.NoError(t, err)
	require.True(t, srv.PolicyReloader().Unified())

	_, err = e.store.SavePolicyRevision(sharedTestPolicy, "x", "without rules")
	require.NoError(t, err)
	_, err = start(e)
	require.ErrorIs(t, err, policy.ErrNoRules)
	_, err = e.store.SavePolicyRevision(`{"groups": 3}`, "x", "broken")
	require.NoError(t, err)
	_, err = start(e)
	require.ErrorContains(t, err, "parse DB policy revision")
}

func TestMCPRoleToolsRefusedWhenPolicyActive(t *testing.T) {
	e := newPolicyEnv(t, sharedTestPolicy)
	srv := &SharkfinMCP{store: e.store, policy: e.rel}
	tools := map[string]func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error){
		"set_role": srv.handleSetRole, "create_role": srv.handleCreateRole, "delete_role": srv.handleDeleteRole,
		"grant_permission": srv.handleGrantPermission, "revoke_permission": srv.handleRevokePermission,
	}
	e.mustActivate()
	for name, tool := range tools {
		res, err := tool(t.Context(), mcp.CallToolRequest{})
		require.NoError(t, err)
		require.True(t, res.IsError, name)
		raw, err := json.Marshal(res.Content)
		require.NoError(t, err)
		require.Contains(t, string(raw), "managed by the policy", name)
	}
}

// knownPeople answers a policy's questions from fixed values.
type knownPeople struct {
	member func(channel, name string) bool
}

func (knownPeople) Subject(name string) policy.Subject {
	s := policy.Subject{Person: policy.Person{Subject: "uuid-" + name, Username: name}}
	if name == "bob" {
		s.Kind = "user" // administrators and unknown names have none
	}
	return s
}

func (knownPeople) Channel(ref string) (policy.ChannelInfo, bool) {
	return policy.ChannelInfo{Name: ref, Public: ref != "secret"}, true
}

func (k knownPeople) IsMember(ch policy.ChannelInfo, name string) bool {
	return k.member(ch.Name, name)
}

// The API only translates what the evaluator decides on its own.
func TestSharedPolicyEvalMatchesPureEvaluator(t *testing.T) {
	e := newPolicyEnv(t, sharedTestPolicy)
	e.mustActivate()
	pol, err := policy.Parse([]byte(e.get("owner").GetSnapshot().GetHujson()))
	require.NoError(t, err)
	people := knownPeople{func(channel, name string) bool { return channel == "secret" && name == "owner" }}

	allowed, refused := 0, 0
	for _, who := range []string{"owner", "infra", "bob", "nobody"} {
		for _, ch := range []string{"general", "random", "secret"} {
			resource := map[string]string{"channel": ch}
			var res policyv1.EvalPolicyResponse
			e.call("owner", "POST", "/api/v1/policy/shared/eval", &policyv1.EvalPolicyRequest{Principal: proto.String(who), Resource: resource}, &res, 200)
			require.Len(t, res.GetDecisions(), len(policy.Capabilities))
			for i, got := range res.GetDecisions() {
				want := pol.Decide(people.Subject(who), &policy.Capabilities[i], resource, false, people)
				require.True(t, proto.Equal(want.Proto(), got), "%s on %s: want %v, got %v", who, ch, want, got)
				require.Equal(t, want.Allowed, got.GetAllowed())
				if want.Allowed {
					allowed++
				} else {
					refused++
				}
			}
		}
	}
	require.Positive(t, allowed)
	require.Positive(t, refused)
}
