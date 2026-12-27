// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/teams/teamstest"
)

// A service signs in with its certificate and provisions a team's channel for a
// person. The calls work the same on both listeners.
func TestChannelProvisioning(t *testing.T) { forEachDSN(t, testChannelProvisioning) }

func testChannelProvisioning(t *testing.T, dsn string) {
	s := startSignInServer(t, dsn, func(t *testing.T, store domain.Store, cfg *pkgdaemon.ServerConfig) {
		_, err := store.UpsertIdentity("sub-kaz", "kaz", "Kaz", "user", "user")
		require.NoError(t, err)
		require.NoError(t, store.GrantPermission("user", "create_channel"))
		_, err = store.SavePolicyRevision(`{
			"groups": {"super_admin": ["boss"], "human": ["kaz", "tess"], "agents": ["flow", "flow-key", "lead"]},
			"channels": [{"channel": "*", "manage": ["kaz"]}],
			"sharkfin": [{"id": "flow", "principals": ["flow", "flow-key"], "capabilities": ["sharkfin:provisioning:delegate"]}]
		}`, "test", "")
		require.NoError(t, err)
		h := teamstest.New(t)
		h.SetTeams(domain.Team{ID: "tm_1", Slug: "red", Members: []domain.TeamMember{
			{Kind: "user", Principal: "sub-kaz", Username: "kaz"}, {Kind: "agent", Principal: "lead", Username: "lead"},
		}})
		h.Config.PollInterval = 30 * time.Millisecond
		cfg.Hive = &h.Config
	})
	flow := s.byCert("flow")
	call := func(c credential, path, body string, want int) map[string]any {
		t.Helper()
		code, raw, err := c.do(http.MethodPost, "/api/v1/provisioning/channels"+path, body)
		require.NoError(t, err)
		require.Equal(t, want, code, raw)
		var out map[string]any
		require.NoError(t, json.Unmarshal([]byte(raw), &out), raw)
		return out
	}
	_, manifest, err := flow.do(http.MethodGet, "/ui/health", "")
	require.NoError(t, err)
	require.Contains(t, manifest, `"workfort.common.v1.delegation"`)

	context := fmt.Sprintf(`"actor_issuer":%q,"actor_subject":"sub-kaz","team_id":"tm_1"`, s.issuer.issuer)
	preview := `{"context":{` + context + `},"name":"orbit","audience_mode":"CHANNEL_AUDIENCE_MODE_TEAM"}`
	require.Eventually(t, func() bool { // until the first poll
		code, _, err := flow.do(http.MethodPost, "/api/v1/provisioning/channels/preview", preview)
		return err == nil && code == http.StatusOK
	}, 5*time.Second, 20*time.Millisecond)
	digest := call(flow, "/preview", preview, 200)["audience"].(map[string]any)["digest"]

	execution := `"context":{` + context + `,"plan_id":"p","run_id":"r","step_id":"s"}`
	create := fmt.Sprintf(`{%s,"idempotency_key":"k","channel":{"name":"orbit","audience_mode":"CHANNEL_AUDIENCE_MODE_TEAM"},"expected_audience_digest":%q}`, execution, digest)
	// The person has every right to the channel, but may not speak as a service.
	denied := call(s.person("kaz"), "", create, 403)
	require.Equal(t, "PROVISIONING_ERROR_CODE_DELEGATION_DENIED", denied["code"])
	id := call(flow, "", create, 201)["channel"].(map[string]any)["uuid"].(string)
	require.Equal(t, id, call(flow, "", create, 201)["channel"].(map[string]any)["uuid"])

	// The main listener, with a key: another service, so another key space.
	key := s.byKey("flow-key")
	require.Equal(t, digest, call(key, "/preview", strings.Replace(preview, "orbit", "comet", 1), 200)["audience"].(map[string]any)["digest"])
	require.Equal(t, "PROVISIONING_ERROR_CODE_RESOURCE_NAME_TAKEN", call(key, "", create, 409)["code"])

	// The agent of the team reads and writes without joining; others see nothing.
	lead := s.byCert("lead")
	for who, want := range map[*credential]int{&lead: 200, ptr(s.person("tess")): 403} {
		code, raw, err := who.do(http.MethodGet, "/api/v1/channels/orbit/messages", "")
		require.NoError(t, err)
		require.Equal(t, want, code, raw)
	}

	archive := fmt.Sprintf(`{%s,"idempotency_key":"c","channel_uuid":%q,"expected_idempotency_key":"k","expected_revision":"1"}`, execution, id)
	require.Equal(t, "PROVISIONING_ERROR_CODE_DELEGATION_DENIED", call(flow, "/"+id+"/conditional-archive", archive, 403)["code"], "kaz may not archive")
	require.NoError(t, s.store.GrantPermission("user", "archive_channel"))
	require.Equal(t, id, call(flow, "/"+id+"/conditional-archive", archive, 200)["channel_uuid"])
}

func ptr[T any](v T) *T { return &v }
