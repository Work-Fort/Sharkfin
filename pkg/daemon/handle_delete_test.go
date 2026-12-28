// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

func TestHandles_Delete(t *testing.T) {
	store, hub, _ := notifTestSetup(t)
	idents := map[string]*domain.Identity{}
	for _, i := range []struct{ name, typ, role string }{
		{"super", "user", domain.RoleSuperAdmin},
		{"boss", "user", domain.RoleAdmin},
		{"person", "user", domain.RoleUser},
		{"agent-lead-x", "agent", domain.RoleAgent},
	} {
		ident, err := store.UpsertIdentity("sub-"+i.name, i.name, i.name, i.typ, i.role)
		require.NoError(t, err)
		require.NoError(t, store.SetUserRole(i.name, i.role))
		ident.Role = i.role
		idents[i.name] = ident
	}
	pol, err := policy.Parse([]byte(`{
		"groups": {"super_admin": ["super"], "admin": ["boss"], "everyone": ["person", "agent-lead-x"]},
		"channels": [{"channel": "*", "read": ["group:everyone"]}],
		"handles": [{"handle": "ops", "claim": ["person"]}, {"handle": "sec-*", "claim": ["person"]}, {"handle": "*", "claim": ["agent-*"]}]
	}`))
	require.NoError(t, err)
	rest := NewRESTHandler(store, hub, nil)
	rest.SetPolicy(policy.NewDynamicReloader(pol, nil))
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/handles/{slug}", rest.handleGetHandle)
	mux.HandleFunc("DELETE /api/v1/handles/{slug}", rest.handleDeleteHandle)
	do := func(name, method, slug string) *httptest.ResponseRecorder {
		i := idents[name]
		req := httptest.NewRequest(method, "/api/v1/handles/"+slug, nil)
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{ID: i.AuthID, Username: i.Username, DisplayName: i.DisplayName, Type: i.Type}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	del := func(name, slug string, want int) {
		t.Helper()
		rec := do(name, http.MethodDelete, slug)
		require.Equal(t, want, rec.Code, rec.Body.String())
	}
	free := func(slug string) {
		t.Helper()
		_, err := store.CreateMentionGroupWithMode(slug, idents["person"].ID, domain.MentionGroupModeExclusive)
		require.NoError(t, err)
	}
	exists := func(slug string) {
		t.Helper()
		_, err := store.GetMentionGroup(slug)
		require.NoError(t, err)
	}

	free("lead")
	// Not even its creator, and the answer doesn't tell whether it exists.
	del("person", "lead", http.StatusForbidden)
	del("agent-lead-x", "lead", http.StatusForbidden)
	del("person", "missing", http.StatusForbidden)
	exists("lead")

	_, _, err = store.ClaimHandle("lead", idents["agent-lead-x"].ID)
	require.NoError(t, err)
	del("boss", "lead", http.StatusConflict)
	del("agent-lead-x", "lead", http.StatusForbidden)
	require.Equal(t, http.StatusOK, do("super", http.MethodGet, "lead").Code)

	_, err = store.ReleaseHandle("lead")
	require.NoError(t, err)
	del("boss", "@lead", http.StatusNoContent)
	require.Equal(t, http.StatusNotFound, do("super", http.MethodGet, "lead").Code)
	del("boss", "lead", http.StatusNotFound)

	_, err = store.CreateMentionGroup("team", idents["boss"].ID)
	require.NoError(t, err)
	del("super", "team", http.StatusConflict)
	exists("team")

	// A handles rule reserves its handles for super admins; "*" does not.
	for _, slug := range []string{"ops", "sec-1"} {
		free(slug)
		del("boss", slug, http.StatusForbidden)
		exists(slug)
		del("super", slug, http.StatusNoContent)
	}

	// The handle of a username can go; that is what this is for.
	free("person")
	del("boss", "person", http.StatusNoContent)
}

func TestHandles_DeleteExternal(t *testing.T) {
	e := newTeamEnv(t)
	_, err := e.store.CreateMentionGroupWithMode("lead", e.idents["root"].ID, domain.MentionGroupModeExclusive)
	require.NoError(t, err)
	root := *e.idents["root"]
	caller := auth.Identity{ID: root.AuthID, Username: "root", Type: "agent"}
	external := caller
	external.External = true
	require.ErrorIs(t, e.svc.Delete(external, &root, "lead"), errHandleDeleteDenied)
	ident := root
	ident.External = true
	require.ErrorIs(t, e.svc.Delete(caller, &ident, "lead"), errHandleDeleteDenied)
	require.NoError(t, e.svc.Delete(caller, &root, "lead"))
}

func TestHandles_DeleteTeamHandle(t *testing.T) {
	e := newTeamEnv(t, coreTeam(agentMember("a", true)))
	root := e.idents["root"]
	del := func() error {
		return e.svc.Delete(auth.Identity{ID: root.AuthID, Username: "root", Type: "agent"}, root, "core")
	}
	require.ErrorIs(t, del(), errHandleOwnedByTeam)
	require.Empty(t, e.holder("core"))

	// An outage doesn't make it deletable.
	e.expire()
	require.ErrorIs(t, del(), errHandleOwnedByTeam)
	require.Equal(t, http.StatusConflict, handleErrorStatus(errHandleOwnedByTeam))

	// Once Hive no longer has the handle, it can go, and stays away.
	e.poll()
	e.changes()
	require.NoError(t, del())
	require.Equal(t, []HandleChange{{Slug: "core", Changed: true}}, e.changes())
	e.handles.run()
	_, err := e.store.GetMentionGroup("core")
	require.Error(t, err)

	// Clients learn who held it last, as for a claim.
	require.NoError(t, e.claim("root", "core"))
	_, err = e.store.ReleaseHandle("core")
	require.NoError(t, err)
	e.changes()
	require.NoError(t, del())
	require.Equal(t, []HandleChange{{Slug: "core", PreviousHolder: "root", Changed: true}}, e.changes())
	require.ErrorIs(t, del(), domain.ErrHandleNotFound)
	require.Empty(t, e.changes())
}
