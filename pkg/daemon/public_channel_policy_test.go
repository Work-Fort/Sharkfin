// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

func TestPublicChannelPolicyFallback(t *testing.T) {
	store, hub, wh := notifTestSetup(t)

	polDir := t.TempDir()
	polPath := filepath.Join(polDir, "policy.hujson")
	require.NoError(t, os.WriteFile(polPath, []byte(`{
		"groups": {
			"admin": ["alice"],
			"agent-operations": ["agent-ops"],
			"agent-build": ["agent-builder"],
			"test-devices": ["phone-tester"]
		},
		"channels": [
			{"channel": "*", "read": ["group:admin"], "write": ["group:admin"], "manage": ["group:admin"]},
			{"channel": "general", "read": ["*"], "write": ["group:agent-operations"]},
			{"channel": "ops-restricted", "read": ["nobody"]}
		]
	}`), 0600))
	polRel, err := policy.NewReloader(t.Context(), polPath, 0)
	require.NoError(t, err)
	defer polRel.Close()

	hub.SetPolicy(polRel)
	wh.SetPolicy(polRel)
	rest := NewRESTHandler(store, hub, nil)
	rest.SetPolicy(polRel)

	// Explicit restricted public channel already exists; admin creates #human-needed (public) and #secret (private).
	_, err = store.CreateChannel("ops-restricted", true, nil, "channel")
	require.NoError(t, err)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/channels", rest.handleListChannels)
	mux.HandleFunc("POST /api/v1/channels", rest.handleCreateChannel)
	mux.HandleFunc("PATCH /api/v1/channels/{channel}", rest.handleRenameChannel)
	mux.HandleFunc("PUT /api/v1/channels/{channel}/notify", rest.handleSetChannelNotify)
	mux.HandleFunc("GET /api/v1/watches", rest.handleListWatches)
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages", rest.handleSendMessage)
	mux.HandleFunc("GET /api/v1/channels/{channel}/messages", rest.handleListMessages)

	doReq := func(method, target, body string, ident auth.Identity) *httptest.ResponseRecorder {
		rBody := bytes.NewReader([]byte(body))
		if body == "" {
			rBody = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, target, rBody)
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), ident))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	aliceAuth := auth.Identity{ID: "uuid-alice", Username: "alice", DisplayName: "Alice", Type: "user"}
	builderAuth := auth.Identity{ID: "uuid-builder", Username: "agent-builder", DisplayName: "Builder", Type: "agent"}
	phoneAuth := auth.Identity{ID: "uuid-phone", Username: "phone-tester", DisplayName: "Phone", Type: "user"}
	strangerAuth := auth.Identity{ID: "uuid-stranger", Username: "stranger", DisplayName: "Stranger", Type: "user"}

	require.Equal(t, http.StatusCreated, doReq(http.MethodPost, "/api/v1/channels", `{"name":"human-needed","public":true}`, aliceAuth).Code)
	require.Equal(t, http.StatusCreated, doReq(http.MethodPost, "/api/v1/channels", `{"name":"secret","public":false}`, aliceAuth).Code)

	// 1. Authorized workspace agent (group:agent-build) can discover, watch, post, and read #human-needed.
	listRec := doReq(http.MethodGet, "/api/v1/channels", "", builderAuth)
	require.Equal(t, http.StatusOK, listRec.Code)
	var listed []struct {
		Name string `json:"name"`
	}
	require.NoError(t, json.Unmarshal(listRec.Body.Bytes(), &listed))
	names := make([]string, 0, len(listed))
	for _, c := range listed {
		names = append(names, c.Name)
	}
	require.Contains(t, names, "human-needed")
	require.Contains(t, names, "general")
	require.NotContains(t, names, "secret")
	require.NotContains(t, names, "ops-restricted")

	notifyRec := doReq(http.MethodPut, "/api/v1/channels/human-needed/notify", `{"level":"all"}`, builderAuth)
	require.Equal(t, http.StatusOK, notifyRec.Code)

	watchesRec := doReq(http.MethodGet, "/api/v1/watches", "", builderAuth)
	require.Equal(t, http.StatusOK, watchesRec.Code)
	require.Contains(t, watchesRec.Body.String(), `"channel":"human-needed"`)

	sendRec := doReq(http.MethodPost, "/api/v1/channels/human-needed/messages", `{"body":"blocker @agent-builder"}`, aliceAuth)
	require.Equal(t, http.StatusCreated, sendRec.Code)

	postRec := doReq(http.MethodPost, "/api/v1/channels/human-needed/messages", `{"body":"need human signoff"}`, builderAuth)
	require.Equal(t, http.StatusCreated, postRec.Code)

	histRec := doReq(http.MethodGet, "/api/v1/channels/human-needed/messages", "", builderAuth)
	require.Equal(t, http.StatusOK, histRec.Code)
	require.Contains(t, histRec.Body.String(), "need human signoff")

	// 2. Notification replay and live stream honor #human-needed fallback for builderAuth, NOT phoneAuth.
	notifSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ident := builderAuth
		if r.URL.Query().Get("user") == "phone" {
			ident = phoneAuth
		}
		ctx := auth.ContextWithIdentity(r.Context(), ident)
		wh.handleNotificationSubscribe(w, r.WithContext(ctx))
	}))
	defer notifSrv.Close()

	builderWS, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(notifSrv.URL, "http")+"?since=0", nil)
	require.NoError(t, err)
	defer builderWS.Close()

	builderWS.SetReadDeadline(time.Now().Add(time.Second))
	var replayed notificationPayload
	require.NoError(t, builderWS.ReadJSON(&replayed))
	require.Equal(t, "human-needed", replayed.Channel)
	require.Contains(t, replayed.Body, "blocker")

	phoneWS, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(notifSrv.URL, "http")+"?user=phone&since=0", nil)
	require.NoError(t, err)
	defer phoneWS.Close()

	// Live message on #human-needed delivers to builderWS and NOT phoneWS.
	require.Equal(t, http.StatusCreated, doReq(http.MethodPost, "/api/v1/channels/human-needed/messages", `{"body":"second blocker"}`, aliceAuth).Code)
	builderWS.SetReadDeadline(time.Now().Add(time.Second))
	var live notificationPayload
	require.NoError(t, builderWS.ReadJSON(&live))
	require.Equal(t, "human-needed", live.Channel)
	require.Equal(t, "second blocker", live.Body)

	phoneWS.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	var unexpected notificationPayload
	require.Error(t, phoneWS.ReadJSON(&unexpected), "restricted test-devices account must not receive #human-needed notifications")

	// 3. Management, private channels, explicitly restricted public channels, and read-only rules remain 403.
	require.Equal(t, http.StatusForbidden, doReq(http.MethodPatch, "/api/v1/channels/human-needed", `{"name":"renamed"}`, builderAuth).Code)
	require.Equal(t, http.StatusForbidden, doReq(http.MethodGet, "/api/v1/channels/secret/messages", "", builderAuth).Code)
	require.Equal(t, http.StatusForbidden, doReq(http.MethodPost, "/api/v1/channels/secret/messages", `{"body":"x"}`, builderAuth).Code)
	require.Equal(t, http.StatusForbidden, doReq(http.MethodPut, "/api/v1/channels/secret/notify", `{"level":"all"}`, builderAuth).Code)
	require.Equal(t, http.StatusForbidden, doReq(http.MethodGet, "/api/v1/channels/ops-restricted/messages", "", builderAuth).Code)
	require.Equal(t, http.StatusForbidden, doReq(http.MethodPost, "/api/v1/channels/ops-restricted/messages", `{"body":"x"}`, builderAuth).Code)
	require.Equal(t, http.StatusForbidden, doReq(http.MethodPost, "/api/v1/channels/general/messages", `{"body":"x"}`, builderAuth).Code)

	// 4. Restricted group ("group:test-devices" -> phone-tester) stays strictly confined to #general.
	require.Equal(t, http.StatusOK, doReq(http.MethodGet, "/api/v1/channels/general/messages", "", phoneAuth).Code)
	require.Equal(t, http.StatusForbidden, doReq(http.MethodPut, "/api/v1/channels/human-needed/notify", `{"level":"all"}`, phoneAuth).Code)
	require.Equal(t, http.StatusForbidden, doReq(http.MethodPost, "/api/v1/channels/human-needed/messages", `{"body":"x"}`, phoneAuth).Code)
	require.Equal(t, http.StatusForbidden, doReq(http.MethodGet, "/api/v1/channels/human-needed/messages", "", phoneAuth).Code)

	// 5. Unknown caller with no policy access gets 403.
	require.Equal(t, http.StatusForbidden, doReq(http.MethodGet, "/api/v1/channels/human-needed/messages", "", strangerAuth).Code)
	_ = domain.NotifyAll
}
