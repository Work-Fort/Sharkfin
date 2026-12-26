// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

func TestSubChannelCreate_REST_DepthAndNotifySemantics(t *testing.T) {
	store, hub, _ := notifTestSetup(t)
	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	bob, err := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
	require.NoError(t, err)
	pm, err := store.UpsertIdentity("uuid-pm", "pm", "PM", "agent", "agent")
	require.NoError(t, err)

	parentID, err := store.CreateChannel("sharkfin", true, []string{alice.ID, pm.ID}, "channel")
	require.NoError(t, err)
	require.NoError(t, store.SetChannelNotifyLevel(parentID, pm.ID, domain.NotifyAll))

	rest := NewRESTHandler(store, hub, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/channels", rest.handleListChannels)
	mux.HandleFunc("POST /api/v1/channels", rest.handleCreateChannel)

	aliceAuth := auth.Identity{ID: alice.AuthID, Username: "alice", DisplayName: "Alice", Type: "user"}
	doReq := func(method, target, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, bytes.NewReader([]byte(body)))
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), aliceAuth))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// Create depth-2 sub-channel under #sharkfin; omits public -> inherits parent's public=true.
	rec := doReq(http.MethodPost, "/api/v1/channels", `{"name":"debug","parent":"sharkfin","members":["bob"]}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	var created sharkfinv1.CreateChannelResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	require.Equal(t, "sharkfin-debug", created.Name)
	require.Equal(t, "debug", created.DisplayName)
	require.True(t, created.Public)
	require.NotNil(t, created.ParentId)
	require.Equal(t, parentID, *created.ParentId)
	require.Equal(t, "sharkfin", created.ParentName)

	// Depth > 2 must be rejected cleanly.
	nestRec := doReq(http.MethodPost, "/api/v1/channels", `{"name":"deep","parent":"sharkfin-debug"}`)
	require.Equal(t, http.StatusBadRequest, nestRec.Code)
	require.Contains(t, nestRec.Body.String(), "2 levels")

	// Creator defaults to 'all', invited non-creator defaults to 'mentions', and parent 'all' watcher (pm) is NOT subscribed.
	isCreatorMember, creatorLvl, err := store.GetChannelNotifyLevel(created.Id, alice.ID)
	require.NoError(t, err)
	require.True(t, isCreatorMember)
	require.Equal(t, domain.NotifyAll, creatorLvl)

	isBobMember, bobLvl, err := store.GetChannelNotifyLevel(created.Id, bob.ID)
	require.NoError(t, err)
	require.True(t, isBobMember)
	require.Equal(t, domain.NotifyMentions, bobLvl)

	isPmMember, err := store.IsChannelMember(created.Id, pm.ID)
	require.NoError(t, err)
	require.False(t, isPmMember)

	// Adding a subsequent member to a sub-channel also defaults to 'mentions'.
	require.NoError(t, store.AddChannelMember(created.Id, pm.ID))
	isPmMember, pmLvl, err := store.GetChannelNotifyLevel(created.Id, pm.ID)
	require.NoError(t, err)
	require.True(t, isPmMember)
	require.Equal(t, domain.NotifyMentions, pmLvl)

	// Channel listing surfaces parent metadata and display_name.
	listRec := doReq(http.MethodGet, "/api/v1/channels", "")
	require.Equal(t, http.StatusOK, listRec.Code)
	var listed []struct {
		Name        string `json:"name"`
		DisplayName string `json:"display_name"`
		ParentName  string `json:"parent_name"`
	}
	require.NoError(t, json.Unmarshal(listRec.Body.Bytes(), &listed))
	var found bool
	for _, ch := range listed {
		if ch.Name == "sharkfin-debug" {
			found = true
			require.Equal(t, "debug", ch.DisplayName)
			require.Equal(t, "sharkfin", ch.ParentName)
		}
	}
	require.True(t, found)

	// Cannot create a sub-channel under an archived parent.
	_, err = store.SetChannelArchived(parentID, true, "alice")
	require.NoError(t, err)
	archRec := doReq(http.MethodPost, "/api/v1/channels", `{"name":"triage","parent":"sharkfin"}`)
	require.Equal(t, http.StatusConflict, archRec.Code)
}

func TestSubChannelCreate_PrivateVisibilityAndPolicy(t *testing.T) {
	store, hub, _ := notifTestSetup(t)
	alice, err := store.UpsertIdentity("uuid-alice", "alice", "Alice", "user", "user")
	require.NoError(t, err)
	bob, err := store.UpsertIdentity("uuid-bob", "bob", "Bob", "user", "user")
	require.NoError(t, err)

	_, err = store.CreateChannel("ops", false, []string{alice.ID}, "channel")
	require.NoError(t, err)
	_, err = store.CreateChannel("sharkfin", true, []string{alice.ID}, "channel")
	require.NoError(t, err)

	polDir := t.TempDir()
	polPath := filepath.Join(polDir, "policy.hujson")
	require.NoError(t, os.WriteFile(polPath, []byte(`{
		"groups": { "sharkfin-team": ["alice"], "ops-team": ["alice"] },
		"channels": [
			{"channel": "*", "read": ["*"]},
			{"channel": "sharkfin*", "read": ["*"], "write": ["*"], "manage": ["group:sharkfin-team"]},
			{"channel": "ops*", "read": ["group:ops-team"], "manage": ["group:ops-team"]}
		]
	}`), 0o600))
	polRel, err := policy.NewReloader(t.Context(), polPath, 0)
	require.NoError(t, err)
	defer polRel.Close()

	rest := NewRESTHandler(store, hub, nil)
	rest.SetPolicy(polRel)

	// Public sub-channel under a private parent must be rejected.
	_, err = executeChannelCreate(store, nil, polRel, nil, auth.Identity{ID: alice.AuthID, Username: "alice"}, alice, "secrets", true, true, "ops", nil, "", "")
	require.Error(t, err)
	require.Contains(t, err.Error(), "cannot be public")

	// Omitting public under private parent inherits public=false.
	subPriv, err := executeChannelCreate(store, nil, polRel, nil, auth.Identity{ID: alice.AuthID, Username: "alice"}, alice, "audit", false, false, "ops", nil, "", "")
	require.NoError(t, err)
	require.Equal(t, "ops-audit", subPriv.Name)
	require.False(t, subPriv.Public)

	// Bob lacks manage permission on parent sharkfin -> denied even if he tries to create a child.
	_, err = executeChannelCreate(store, nil, polRel, nil, auth.Identity{ID: bob.AuthID, Username: "bob"}, bob, "debug", true, true, "sharkfin", nil, "", "")
	require.Error(t, err)
	require.Contains(t, err.Error(), "permission denied")

	// Alice manages sharkfin* -> succeeds even if already prefixed ("sharkfin-ci").
	subPub, err := executeChannelCreate(store, nil, polRel, nil, auth.Identity{ID: alice.AuthID, Username: "alice"}, alice, "sharkfin-ci", true, true, "sharkfin", nil, "", "")
	require.NoError(t, err)
	require.Equal(t, "sharkfin-ci", subPub.Name)
	require.Equal(t, "ci", subPub.DisplayName)
}

func TestSubChannelCreate_WSAndMCPAndRename(t *testing.T) {
	env := newWSTestEnv(t)
	aliceConn := connectUser(t, env, "alice")
	createParent := wsReq(t, aliceConn, "channel_create", map[string]any{
		"name":   "hive",
		"public": true,
	}, "p-1")
	require.NotNil(t, createParent.OK)
	require.True(t, *createParent.OK)

	// Create sub-channel via WebSocket.
	createChild := wsReq(t, aliceConn, "channel_create", map[string]any{
		"name":   "alerts",
		"parent": "hive",
	}, "c-1")
	require.NotNil(t, createChild.OK)
	require.True(t, *createChild.OK)

	listResp := wsReq(t, aliceConn, "channel_list", nil, "l-1")
	require.NotNil(t, listResp.OK)
	require.True(t, *listResp.OK)
	raw, _ := json.Marshal(listResp.D)
	require.Contains(t, string(raw), `"name":"hive-alerts"`)
	require.Contains(t, string(raw), `"display_name":"alerts"`)
	require.Contains(t, string(raw), `"parent_name":"hive"`)

	// Create another sub-channel via MCP tool.
	s := NewSharkfinMCP(env.store, env.hub, env.presence, "test")
	ctx := context.WithValue(t.Context(), usernameKey, "alice")
	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]any{
		"name":   "logs",
		"parent": "hive",
	}
	res, err := s.handleChannelCreate(ctx, req)
	require.NoError(t, err)
	require.False(t, res.IsError)
	require.Contains(t, res.Content[0].(mcp.TextContent).Text, "hive-logs")

	// Rename sub-channel updates its short display name too.
	ch, err := env.store.GetChannelByName("hive-logs")
	require.NoError(t, err)
	require.NoError(t, env.store.RenameChannel(ch.ID, "hive-debug"))
	renamed, err := env.store.GetChannelByID(ch.ID)
	require.NoError(t, err)
	require.Equal(t, "hive-debug", renamed.Name)
	require.Equal(t, "debug", renamed.DisplayName)
	require.Equal(t, "hive", renamed.ParentName)
}
