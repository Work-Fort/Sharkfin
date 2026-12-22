// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func TestIdentityDeactivationHidesRosterAndBlocksAuthPreservingHistory(t *testing.T) {
	store, hub, _ := notifTestSetup(t)

	owner, err := store.UpsertIdentity("sub-owner", "owner", "Owner", "user", domain.RoleSuperAdmin)
	require.NoError(t, err)
	require.NoError(t, store.SetUserRole("owner", domain.RoleSuperAdmin))
	adminIdent, err := store.UpsertIdentity("sub-admin", "adminuser", "Admin", "user", domain.RoleAdmin)
	require.NoError(t, err)
	claudeIdent, err := store.UpsertIdentity("sub-claude", "agent-infra-claude", "Infra Claude", "agent", domain.RoleAgent)
	require.NoError(t, err)

	chID, err := store.CreateChannel("ops", true, []string{owner.ID, adminIdent.ID, claudeIdent.ID}, "channel")
	require.NoError(t, err)
	msgID, _, err := store.SendMessage(chID, claudeIdent.ID, "historical message", nil, nil, nil)
	require.NoError(t, err)
	require.Positive(t, msgID)

	mgr := auth.NewSessionManager(store, time.Hour)
	claudeKey, _, err := mgr.CreateKey(claudeIdent.ID, "api_key", nil)
	require.NoError(t, err)

	boot := auth.ParseBootstrapSuperAdmins("owner")

	rest := NewRESTHandler(store, hub, nil)
	rest.SetBootstrapSuperAdmins(boot)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/admin/identities", rest.handleAdminListIdentities)
	mux.HandleFunc("POST /api/v1/admin/identities/{username}/deactivate", rest.handleAdminDeactivateIdentity)
	mux.HandleFunc("POST /api/v1/admin/identities/{username}/reactivate", rest.handleAdminReactivateIdentity)

	doReq := func(method, target string, actor auth.Identity) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, nil)
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), actor))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	ownerAuth := auth.Identity{ID: "sub-owner", Username: "owner", Type: "user"}
	adminAuth := auth.Identity{ID: "sub-admin", Username: "adminuser", Type: "user"}

	// Admin cannot deactivate bootstrap super_admin.
	rec := doReq(http.MethodPost, "/api/v1/admin/identities/owner/deactivate", adminAuth)
	require.Equal(t, http.StatusForbidden, rec.Code)

	// Admin deactivates retired agent-infra-claude.
	rec = doReq(http.MethodPost, "/api/v1/admin/identities/agent-infra-claude/deactivate", adminAuth)
	require.Equal(t, http.StatusOK, rec.Code)

	// Previously issued session/API key is immediately invalid.
	_, _, err = mgr.Validate(claudeKey)
	require.ErrorIs(t, err, auth.ErrInvalidSession)

	// provisionCaller blocks login/connect from deactivated identity.
	ctx := auth.ContextWithIdentity(t.Context(), auth.Identity{
		ID:       "sub-claude",
		Username: "agent-infra-claude",
		Type:     "agent",
	})
	_, _, err = provisionCaller(ctx, store, nil, boot)
	require.ErrorIs(t, err, errForbidden)

	// WS user_list omits deactivated identity while owner remains visible.
	ws := NewWSHandler(store, hub, NewPresenceHandler(0), 0, "test")
	sendCh := make(chan []byte, 4)
	ws.handleWSUserList(sendCh, "u1", auth.Identity{}, "")
	var listReply struct {
		OK bool `json:"ok"`
		D  struct {
			Users []struct {
				Username string `json:"username"`
			} `json:"users"`
		} `json:"d"`
	}
	require.NoError(t, json.Unmarshal(<-sendCh, &listReply))
	require.True(t, listReply.OK)
	var usernames []string
	for _, u := range listReply.D.Users {
		usernames = append(usernames, u.Username)
	}
	require.Contains(t, usernames, "owner")
	require.NotContains(t, usernames, "agent-infra-claude")

	// @all and @agent-infra-claude skip deactivated account cleanly.
	ids, mentions := resolveMentions(store, chID, owner.ID, "Hello @all and @agent-infra-claude and @adminuser")
	require.NotContains(t, ids, claudeIdent.ID)
	require.NotContains(t, mentions, "agent-infra-claude")
	require.Contains(t, mentions, "adminuser")

	// Historical messages retain author attribution intact.
	msgs, err := store.GetMessages(chID, nil, nil, 10, nil)
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	require.Equal(t, "agent-infra-claude", msgs[0].From)

	// Admin identity listing includes deactivated state.
	adminListRec := doReq(http.MethodGet, "/api/v1/admin/identities", ownerAuth)
	require.Equal(t, http.StatusOK, adminListRec.Code)
	require.Contains(t, adminListRec.Body.String(), `"deactivated":true`)

	// Reactivating restores identity to user_list and provisionCaller.
	rec = doReq(http.MethodPost, "/api/v1/admin/identities/agent-infra-claude/reactivate", adminAuth)
	require.Equal(t, http.StatusOK, rec.Code)

	ws.handleWSUserList(sendCh, "u2", auth.Identity{}, "")
	require.NoError(t, json.Unmarshal(<-sendCh, &listReply))
	usernames = nil
	for _, u := range listReply.D.Users {
		usernames = append(usernames, u.Username)
	}
	require.Contains(t, usernames, "agent-infra-claude")
}
