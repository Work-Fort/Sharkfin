// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

func TestChannelArchiveLifecycleAndGuards(t *testing.T) {
	store, hub, _ := notifTestSetup(t)

	adminIdent, err := store.UpsertIdentity("sub-admin", "adminuser", "Admin", "user", domain.RoleAdmin)
	require.NoError(t, err)
	bobIdent, err := store.UpsertIdentity("sub-bob", "bob", "Bob", "user", domain.RoleUser)
	require.NoError(t, err)

	opsID, err := store.CreateChannel("ops-legacy", true, []string{adminIdent.ID, bobIdent.ID}, "channel")
	require.NoError(t, err)

	// Post an unread message from adminuser to ops-legacy so bob has an unread count.
	_, _, err = store.SendMessage(opsID, adminIdent.ID, "before archive", nil, nil, nil)
	require.NoError(t, err)
	counts, err := store.GetUnreadCounts(bobIdent.ID)
	require.NoError(t, err)
	require.Len(t, counts, 1)
	require.Equal(t, "ops-legacy", counts[0].Channel)

	rest := NewRESTHandler(store, hub, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/channels", rest.handleListChannels)
	mux.HandleFunc("POST /api/v1/channels/{channel}/archive", rest.handleArchiveChannel)
	mux.HandleFunc("POST /api/v1/channels/{channel}/unarchive", rest.handleUnarchiveChannel)
	mux.HandleFunc("PATCH /api/v1/channels/{channel}", rest.handleUpdateChannel)
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages", rest.handleSendMessage)
	mux.HandleFunc("GET /api/v1/channels/{channel}/messages", rest.handleListMessages)

	doReq := func(method, target, body string, ident auth.Identity) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), ident))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	adminAuth := auth.Identity{ID: "sub-admin", Username: "adminuser", Type: "user"}
	bobAuth := auth.Identity{ID: "sub-bob", Username: "bob", Type: "user"}

	// Regular user cannot archive (#ops-legacy).
	rec := doReq(http.MethodPost, "/api/v1/channels/ops-legacy/archive", "", bobAuth)
	require.Equal(t, http.StatusForbidden, rec.Code)

	// Cannot archive #general.
	rec = doReq(http.MethodPost, "/api/v1/channels/general/archive", "", adminAuth)
	require.Equal(t, http.StatusBadRequest, rec.Code)

	// Admin archives #ops-legacy.
	rec = doReq(http.MethodPost, "/api/v1/channels/ops-legacy/archive", "", adminAuth)
	require.Equal(t, http.StatusOK, rec.Code)
	var archResp sharkfinv1.ArchiveChannelResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &archResp))
	require.True(t, archResp.Archived)
	require.Equal(t, "adminuser", archResp.ArchivedBy)

	// Unread counts now exclude archived channel.
	counts, err = store.GetUnreadCounts(bobIdent.ID)
	require.NoError(t, err)
	require.Empty(t, counts)

	// Default GET /api/v1/channels omits archived channels; ?include_archived=true returns it.
	listRec := doReq(http.MethodGet, "/api/v1/channels", "", adminAuth)
	require.Equal(t, http.StatusOK, listRec.Code)
	var activeList []map[string]any
	require.NoError(t, json.Unmarshal(listRec.Body.Bytes(), &activeList))
	for _, c := range activeList {
		require.NotEqual(t, "ops-legacy", c["name"])
	}

	incRec := doReq(http.MethodGet, "/api/v1/channels?include_archived=true", "", adminAuth)
	require.Equal(t, http.StatusOK, incRec.Code)
	require.Contains(t, incRec.Body.String(), `"ops-legacy"`)
	require.Contains(t, incRec.Body.String(), `"archived":true`)

	// Posting and renaming are blocked with 409 Conflict while history stays readable.
	sendRec := doReq(http.MethodPost, "/api/v1/channels/ops-legacy/messages", `{"body":"nope"}`, adminAuth)
	require.Equal(t, http.StatusConflict, sendRec.Code)
	renRec := doReq(http.MethodPatch, "/api/v1/channels/ops-legacy", `{"name":"ops-v2"}`, adminAuth)
	require.Equal(t, http.StatusConflict, renRec.Code)
	histRec := doReq(http.MethodGet, "/api/v1/channels/ops-legacy/messages", "", adminAuth)
	require.Equal(t, http.StatusOK, histRec.Code)
	require.Contains(t, histRec.Body.String(), "before archive")

	// WS send is also rejected while archived.
	ws := NewWSHandler(store, hub, NewPresenceHandler(0), 0, "test")
	sendCh := make(chan []byte, 4)
	ws.handleWSSendMessage(sendCh, "r1", json.RawMessage(`{"channel":"ops-legacy","body":"nope"}`), adminAuth, "adminuser", "user", adminIdent.ID)
	var errReply struct {
		OK bool `json:"ok"`
		D  struct {
			Message string `json:"message"`
		} `json:"d"`
	}
	require.NoError(t, json.Unmarshal(<-sendCh, &errReply))
	require.False(t, errReply.OK)
	require.Contains(t, errReply.D.Message, "archived")

	// DM cannot be archived.
	dmName, _, err := store.OpenDM(adminIdent.ID, bobIdent.ID, "bob")
	require.NoError(t, err)
	dmRec := doReq(http.MethodPost, "/api/v1/channels/"+dmName+"/archive", "", adminAuth)
	require.Equal(t, http.StatusBadRequest, dmRec.Code)

	// Unarchive via REST restores posting & active channel visibility.
	unRec := doReq(http.MethodPost, "/api/v1/channels/ops-legacy/unarchive", "", adminAuth)
	require.Equal(t, http.StatusOK, unRec.Code)
	sendRec = doReq(http.MethodPost, "/api/v1/channels/ops-legacy/messages", `{"body":"back online"}`, adminAuth)
	require.Equal(t, http.StatusCreated, sendRec.Code)

	// WS channel_archive works for authorized callers.
	ws.handleWSChannelArchive(sendCh, "r2", json.RawMessage(`{"channel":"ops-legacy"}`), adminAuth, "adminuser", true)
	var wsArchReply struct {
		OK bool                              `json:"ok"`
		D  sharkfinv1.ArchiveChannelResponse `json:"d"`
	}
	require.NoError(t, json.Unmarshal(<-sendCh, &wsArchReply))
	require.True(t, wsArchReply.OK)
	require.True(t, wsArchReply.D.Archived)

	_ = bytes.NewReader(nil)
}
