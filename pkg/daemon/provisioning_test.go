// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	commonv1 "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"
	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/charmbracelet/log"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra"
	"github.com/Work-Fort/sharkfin/pkg/policy"
	"github.com/Work-Fort/sharkfin/pkg/teams"
	"github.com/Work-Fort/sharkfin/pkg/teams/teamstest"
)

const (
	provisionIssuer = "https://id.example.test"
	provisionPolicy = `{
		"groups": {"super_admin": ["root"], "admin": ["service-other"], "human": ["person-one", "person-two", "stranger"], "services": ["service-flow"], "agents": ["builder"]},
		"public_channels": {"read": ["group:human"], "write": ["group:human"]},
		"channels": [
			{"channel": "*", "read": ["root"], "write": ["root"], "manage": ["person-one"]},
			{"channel": "ruled-*", "read": ["root"], "write": ["root"], "manage": ["person-one"]}
		],
		"sharkfin": [{"id": "flow", "principals": ["service-flow"], "capabilities": ["sharkfin:provisioning:delegate"]}]
	}`
)

// provisionEnv serves one store with two Hive teams. person-one and person-two
// are in team-a with the agent builder; stranger is in team-b only.
type provisionEnv struct {
	*superChannelsEnv
	hive  *teamstest.Hive
	dir   *teams.Directory
	hub   *Hub
	teams []domain.Team
	admin *RESTHandler
}

func userMember(name string) domain.TeamMember {
	return domain.TeamMember{Kind: "user", Principal: "uuid-" + name, Username: name}
}

// eachProvisionStore runs a test on SQLite and, when SHARKFIN_DB names one, on
// Postgres.
func eachProvisionStore(t *testing.T, run func(t *testing.T, e *provisionEnv)) {
	t.Run("sqlite", func(t *testing.T) { run(t, newProvisionEnv(t, t.TempDir()+"/sharkfin.db")) })
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("SHARKFIN_DB")
		if !strings.HasPrefix(dsn, "postgres") {
			t.Skip("SHARKFIN_DB is not a Postgres DSN")
		}
		run(t, newProvisionEnv(t, postgresSchema(t, dsn)))
	})
}

func newProvisionEnv(t *testing.T, dsn string) *provisionEnv {
	t.Helper()
	store, err := infra.Open(dsn)
	require.NoError(t, err)
	t.Cleanup(func() { store.Close() })
	e := &provisionEnv{
		superChannelsEnv: &superChannelsEnv{t: t, store: store, mux: http.NewServeMux(), ids: map[string]string{}},
		hive:             teamstest.New(t),
	}
	for _, who := range [][3]string{
		{"root", "user", domain.RoleSuperAdmin}, {"person-one", "user", domain.RoleUser}, {"person-two", "user", domain.RoleUser},
		{"stranger", "user", domain.RoleUser}, {"builder", "agent", domain.RoleAgent},
		{"service-flow", "service", domain.RoleUser}, {"service-other", "service", domain.RoleAdmin},
	} {
		ident, err := store.UpsertIdentity("uuid-"+who[0], who[0], who[0], who[1], who[2])
		require.NoError(t, err)
		require.NoError(t, store.SetUserRole(who[0], who[2]))
		e.ids[who[0]] = ident.ID
	}
	for _, perm := range []string{"create_channel", "archive_channel", "rename_channel", permSetChannelTeam} {
		require.NoError(t, store.GrantPermission(domain.RoleUser, perm))
	}

	e.dir, err = teams.New(store, e.hive.Config)
	require.NoError(t, err)
	e.setTeams(
		domain.Team{
			ID: "team-a", Slug: "alpha", Members: []domain.TeamMember{userMember("person-one"), userMember("person-two"), agentMember("builder", false)},
			Projects: []domain.Project{{ID: "prj-1", Name: "orbit"}},
		},
		domain.Team{
			ID: "team-b", Slug: "beta", Members: []domain.TeamMember{userMember("stranger"), userMember("person-one")},
			Projects: []domain.Project{{ID: "prj-of-team-b", Name: "other"}},
		},
	)

	e.rel = policy.NewDynamicReloader(nil, nil)
	e.rel.SetTeams(e.dir)
	e.setPolicy(provisionPolicy)
	e.hub = NewHub(domain.NewEventBus())
	e.hub.SetPolicy(e.rel)
	e.hub.SetTeams(e.dir)
	e.ws = NewWSHandler(store, e.hub, NewPresenceHandler(20*time.Second), 20*time.Second, "test")
	e.ws.SetPolicy(e.rel)
	e.ws.SetTeams(e.dir)
	e.mcp = NewSharkfinMCP(store, e.hub, nil, "test")
	e.mcp.SetPolicy(e.rel)
	e.mcp.SetTeams(e.dir)
	rest := NewRESTHandler(store, e.hub, nil)
	rest.SetPolicy(e.rel)
	rest.SetTeams(e.dir)
	rest.actors = actorIssuer{issuer: provisionIssuer}
	e.admin = rest
	for route, fn := range map[string]http.HandlerFunc{
		"POST /api/v1/provisioning/channels/preview":                            rest.handlePreviewProvisioning,
		"POST /api/v1/provisioning/channels":                                    rest.handleProvisionChannel,
		"POST /api/v1/provisioning/channels/{channel_uuid}/conditional-archive": rest.handleConditionalArchive,
		"GET /api/v1/policy/setup-grants/rules":                                 rest.handleListSetupRules,
		"POST /api/v1/policy/setup-grants/rules/enable":                         rest.handleEnableSetupRules,
		"POST /api/v1/policy/setup-grants/rules/disable":                        rest.handleDisableSetupRules,
		"GET /api/v1/policy/setup-grants/grants":                                rest.handleListSetupGrants,
		"POST /api/v1/policy/setup-grants/grants/revoke":                        rest.handleRevokeSetupGrant,
		"POST /api/v1/policy/setup-grants/grants/bulk-revoke":                   rest.handleBulkRevokeSetupGrants,
		"GET /api/v1/channels":                                                  rest.handleListChannels,
		"POST /api/v1/channels":                                                 rest.handleCreateChannel,
		"GET /api/v1/channels/{channel}":                                        rest.handleGetChannel,
		"PATCH /api/v1/channels/{channel}":                                      rest.handleUpdateChannel,
		"POST /api/v1/channels/{channel}/join":                                  rest.handleJoinChannel,
		"GET /api/v1/channels/{channel}/messages":                               rest.handleListMessages,
		"POST /api/v1/channels/{channel}/messages":                              rest.handleSendMessage,
	} {
		e.mux.HandleFunc(route, fn)
	}
	return e
}

func (e *provisionEnv) setPolicy(raw string) {
	e.t.Helper()
	pol, err := policy.Parse([]byte(raw))
	require.NoError(e.t, err)
	e.rel.SetPolicy(pol, []byte(raw))
}

// setTeams publishes the teams in Hive and polls them.
func (e *provisionEnv) setTeams(list ...domain.Team) {
	e.t.Helper()
	e.teams = list
	e.hive.SetTeams(list...)
	require.NoError(e.t, e.dir.Poll(e.t.Context()))
}

// changeTeam changes team-a, as setTeams does.
func (e *provisionEnv) changeTeam(change func(*domain.Team)) {
	e.t.Helper()
	list := slices.Clone(e.teams)
	list[0].Members = slices.Clone(list[0].Members)
	change(&list[0])
	e.setTeams(list...)
}

// as sends a request like rest, as any caller, and returns the raw answer.
func (e *provisionEnv) as(caller auth.Identity, path string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	raw, ok := body.(string)
	if !ok {
		b, err := json.Marshal(body)
		require.NoError(e.t, err)
		raw = string(b)
	}
	req := httptest.NewRequest("POST", path, strings.NewReader(raw))
	req = req.WithContext(auth.ContextWithIdentity(req.Context(), caller))
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

func (e *provisionEnv) service(who string) auth.Identity {
	return auth.Identity{ID: "uuid-" + who, Username: who, DisplayName: who, Type: auth.TypeService}
}

func (e *provisionEnv) flow(path string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.as(e.service("service-flow"), path, body)
}

// refused checks that an answer is a ProvisioningError.
func refused(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	require.Equal(t, status, rec.Code, rec.Body.String())
	var got commonv1.ProvisioningError
	require.NoError(t, wire.Unmarshal(rec.Body.Bytes(), &got), rec.Body.String())
	require.Equal(t, "PROVISIONING_ERROR_CODE_"+code, got.Code.String(), got.Message)
	require.NotEmpty(t, got.Message)
}

type obj = map[string]any

const (
	createPath  = "/api/v1/provisioning/channels"
	previewPath = createPath + "/preview"
)

func previewContext() obj {
	return obj{"actor_issuer": provisionIssuer, "actor_subject": "uuid-person-one", "team_id": "team-a"}
}

func executionContext() obj {
	c := previewContext()
	c["plan_id"], c["run_id"], c["step_id"] = "plan-1", "run-1", "channel"
	return c
}

func (e *provisionEnv) preview(mode, name string, more obj) *sharkfinv1.PreviewChannelProvisioningResponse {
	e.t.Helper()
	req := obj{"context": previewContext(), "name": name, "audience_mode": "CHANNEL_AUDIENCE_MODE_" + mode}
	for k, v := range more {
		req[k] = v
	}
	rec := e.flow(previewPath, req)
	require.Equal(e.t, 200, rec.Code, rec.Body.String())
	var res sharkfinv1.PreviewChannelProvisioningResponse
	require.NoError(e.t, wire.Unmarshal(rec.Body.Bytes(), &res))
	return &res
}

// createRequest is a confirmed request for a channel.
func (e *provisionEnv) createRequest(key, mode, name string, members ...string) obj {
	e.t.Helper()
	channel := obj{"name": name, "project_id": "prj-1", "audience_mode": "CHANNEL_AUDIENCE_MODE_" + mode}
	more := obj{}
	if len(members) > 0 {
		channel["members"], more["members"] = members, members
	}
	return obj{
		"context": executionContext(), "idempotency_key": key, "channel": channel,
		"expected_audience_digest": e.preview(mode, name, more).Audience.Digest,
	}
}

func (e *provisionEnv) create(req obj) *sharkfinv1.ProvisionChannelResponse {
	e.t.Helper()
	rec := e.flow(createPath, req)
	require.Equal(e.t, 201, rec.Code, rec.Body.String())
	var res sharkfinv1.ProvisionChannelResponse
	require.NoError(e.t, wire.Unmarshal(rec.Body.Bytes(), &res))
	return &res
}

func (e *provisionEnv) archive(key, uuid, createKey string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.flow(createPath+"/"+uuid+"/conditional-archive", archiveRequest(key, uuid, createKey))
}

func archiveRequest(key, uuid, createKey string) obj {
	return obj{"context": executionContext(), "idempotency_key": key, "channel_uuid": uuid, "expected_idempotency_key": createKey, "expected_revision": "1"}
}

func (e *provisionEnv) exists(name string) bool {
	e.t.Helper()
	_, err := e.store.GetChannelByName(name)
	if err != nil {
		require.ErrorIs(e.t, err, domain.ErrChannelNotFound)
	}
	return err == nil
}

func (e *provisionEnv) archived(uuid string) bool {
	e.t.Helper()
	ch, err := e.store.GetChannelByUUID(uuid)
	require.NoError(e.t, err)
	return ch.IsArchived()
}

type provisionVector struct {
	ID       string
	Services []string
	Steps    []struct {
		Kind    string
		Route   string
		Request obj
		Expect  struct {
			Status   int `json:"http_status"`
			Response obj
		}
	}
}

func provisionVectors(t *testing.T) map[string]provisionVector {
	t.Helper()
	dir, err := exec.CommandContext(t.Context(), "go", "list", "-m", "-f", "{{.Dir}}", "github.com/Work-Fort/Proto").Output()
	require.NoError(t, err)
	raw, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(dir)), "contract-tests", "project_provisioning.json"))
	require.NoError(t, err)
	var file struct{ Vectors []provisionVector }
	require.NoError(t, json.Unmarshal(raw, &file))
	out := map[string]provisionVector{}
	for _, v := range file.Vectors {
		if slices.Contains(v.Services, "sharkfin") {
			out[v.ID] = v
		}
	}
	require.NotEmpty(t, out)
	return out
}

// send runs step i of a vector that calls Sharkfin. ids replaces its example
// IDs; digest is the confirmed one, if the vector expects that it is known.
func (e *provisionEnv) send(v provisionVector, i int, digest string, ids map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	step := v.Steps[i]
	path, ok := strings.CutPrefix(step.Route, "POST ")
	require.True(e.t, ok && strings.HasPrefix(path, "/api/v1/provisioning/channels"), "%s step %d doesn't call Sharkfin", v.ID, i)
	raw, err := json.Marshal(step.Request)
	require.NoError(e.t, err)
	pairs := []string{`"person-1"`, `"uuid-person-one"`}
	if digest != "" {
		pairs = append(pairs, `"aud-1"`, `"`+digest+`"`)
	}
	for from, to := range ids {
		pairs = append(pairs, `"`+from+`"`, `"`+to+`"`)
		path = strings.ReplaceAll(path, from, to)
	}
	rec := e.flow(path, strings.NewReplacer(pairs...).Replace(string(raw)))
	require.Equal(e.t, step.Expect.Status, rec.Code, "%s step %d: %s", v.ID, i, rec.Body.String())
	if code, ok := step.Expect.Response["code"].(string); ok {
		refused(e.t, rec, step.Expect.Status, strings.TrimPrefix(code, "PROVISIONING_ERROR_CODE_"))
	}
	return rec
}

// provisionCases has a test for every vector of the contract that Sharkfin
// takes part in. Vectors that call another service are run as the same request
// for a channel.
var provisionCases = map[string]func(t *testing.T, e *provisionEnv, v provisionVector){
	"idempotent-replay": func(t *testing.T, e *provisionEnv, _ provisionVector) {
		req := e.createRequest("k", "TEAM", "orbit")
		first := e.flow(createPath, req)
		require.Equal(t, 201, first.Code, first.Body.String())
		e.rest("person-one", "PATCH", "/api/v1/channels/orbit", `{"display_name":"Changed"}`, 200)
		ch, err := e.store.GetChannelByName("orbit")
		require.NoError(t, err)
		require.EqualValues(t, 2, ch.Revision)
		again := e.flow(createPath, req)
		require.Equal(t, 201, again.Code)
		require.Equal(t, first.Body.String(), again.Body.String())
		require.Contains(t, again.Body.String(), `"revision":"1"`)
	},
	"idempotency-key-mismatch": func(t *testing.T, e *provisionEnv, _ provisionVector) {
		req := e.createRequest("k", "TEAM", "orbit")
		first := e.create(req)
		refused(t, e.flow(createPath, e.createRequest("k", "TEAM", "comet")), 409, "IDEMPOTENCY_CONFLICT")
		require.False(t, e.exists("comet"))
		require.Equal(t, first.Channel.Uuid, e.create(req).Channel.Uuid)
	},
	"resource-name-taken": func(t *testing.T, e *provisionEnv, _ provisionVector) {
		_, err := e.store.CreateChannel("orbit", false, []string{e.ids["stranger"]}, "channel")
		require.NoError(t, err)
		res := e.preview("TEAM", "orbit", nil)
		require.False(t, res.NameAvailable)
		require.Equal(t, "name_taken", res.BlockedReasons[0].Code)
		rec := e.flow(createPath, e.createRequest("k", "TEAM", "orbit"))
		refused(t, rec, 409, "RESOURCE_NAME_TAKEN")
		require.NotContains(t, rec.Body.String(), "stranger")
		require.False(t, e.member("person-one", "orbit"))
	},
	"preview-context-on-mutation": func(t *testing.T, e *provisionEnv, _ provisionVector) {
		req := e.createRequest("k", "TEAM", "orbit")
		req["context"] = previewContext()
		refused(t, e.flow(createPath, req), 400, "INVALID_CONTEXT")
		require.False(t, e.exists("orbit"))
		// The other way round it is refused as well.
		refused(t, e.flow(previewPath, obj{"context": executionContext(), "name": "orbit", "audience_mode": "CHANNEL_AUDIENCE_MODE_TEAM"}), 400, "INVALID_CONTEXT")
	},
	"delegation-stale-permission": func(t *testing.T, e *provisionEnv, v provisionVector) {
		digest := e.preview("TEAM", "orbit", nil).Audience.Digest
		e.send(v, 0, digest, nil)
		require.True(t, e.member("person-one", "orbit"))
		e.changeTeam(func(a *domain.Team) { a.Members = a.Members[1:] })
		e.send(v, 2, digest, nil)
	},
	"delegation-issuer-mismatch": func(t *testing.T, e *provisionEnv, _ provisionVector) {
		req := e.createRequest("k", "TEAM", "orbit")
		e.create(req)
		req["context"].(obj)["actor_issuer"] = "https://other-id.example.test"
		refused(t, e.flow(createPath, req), 403, "DELEGATION_DENIED")
	},
	"delegation-caller-not-allowed": func(t *testing.T, e *provisionEnv, _ provisionVector) {
		req := e.createRequest("k", "TEAM", "orbit")
		root := e.identity("root")
		root.Granted = []string{domain.RoleSuperAdmin}
		for _, who := range []auth.Identity{e.service("service-other"), root, e.identity("person-one")} {
			refused(t, e.as(who, createPath, req), 403, "DELEGATION_DENIED")
			refused(t, e.as(who, previewPath, "not even JSON"), 403, "DELEGATION_DENIED")
		}
		// Only the capability by its name counts, and a policy has to give it.
		e.setPolicy(strings.Replace(provisionPolicy, `"sharkfin:provisioning:delegate"`, `"sharkfin:channel:create"`, 1))
		refused(t, e.flow(createPath, req), 403, "DELEGATION_DENIED")
		require.False(t, e.exists("orbit"))
	},
	"delegation-cross-team-project": func(t *testing.T, e *provisionEnv, _ provisionVector) {
		req := e.createRequest("k", "TEAM", "orbit") // person-one is in both teams
		req["channel"].(obj)["project_id"] = "prj-of-team-b"
		refused(t, e.flow(createPath, req), 403, "DELEGATION_DENIED")
		require.False(t, e.exists("orbit"))
	},
	"audience-unspecified": func(t *testing.T, e *provisionEnv, v provisionVector) {
		e.send(v, 0, "", nil)
		require.False(t, e.exists("orbit"))
		refused(t, e.flow(previewPath, obj{"context": previewContext(), "name": "orbit"}), 422, "AUDIENCE_UNSUPPORTED")
	},
	"audience-unknown": func(t *testing.T, e *provisionEnv, v provisionVector) {
		e.send(v, 0, "", nil)
		for _, mode := range []any{"CHANNEL_AUDIENCE_MODE_FROM_THE_FUTURE", 99} {
			refused(t, e.flow(previewPath, obj{"context": previewContext(), "name": "orbit", "audience_mode": mode}), 422, "AUDIENCE_UNSUPPORTED")
		}
		require.False(t, e.exists("orbit"))
	},
	"cleanup-unchanged": func(t *testing.T, e *provisionEnv, _ provisionVector) {
		id := e.create(e.createRequest("k", "TEAM", "orbit")).Channel.Uuid
		first := e.archive("k-clean", id, "k")
		require.Equal(t, 200, first.Code, first.Body.String())
		require.JSONEq(t, `{"channel_uuid":"`+id+`"}`, first.Body.String())
		require.True(t, e.archived(id))
		again := e.archive("k-clean", id, "k")
		require.Equal(t, 200, again.Code)
		require.JSONEq(t, `{"channel_uuid":"`+id+`","already_archived":true}`, again.Body.String())
		ch, err := e.store.GetChannelByUUID(id)
		require.NoError(t, err)
		require.Equal(t, []string{"prj-1", "person-one"}, []string{ch.ProjectID, ch.ArchivedBy})
	},
	"cleanup-concurrent-change": func(t *testing.T, e *provisionEnv, _ provisionVector) {
		id := e.create(e.createRequest("k", "TEAM", "orbit")).Channel.Uuid
		e.rest("person-one", "PATCH", "/api/v1/channels/orbit", `{"name":"comet"}`, 200)
		refused(t, e.archive("k-clean", id, "k"), 409, "RESOURCE_CHANGED")
		require.False(t, e.archived(id))
	},
	"cleanup-wrong-key": func(t *testing.T, e *provisionEnv, _ provisionVector) {
		id := e.create(e.createRequest("k", "TEAM", "orbit")).Channel.Uuid
		refused(t, e.archive("k-clean", id, "k-other"), 409, "RESOURCE_CHANGED")
		// Somebody else's channel, made without provisioning.
		e.rest("person-one", "POST", "/api/v1/channels", `{"name":"own","public":false}`, 201)
		own, err := e.store.GetChannelByName("own")
		require.NoError(t, err)
		refused(t, e.archive("k-clean", own.UUID, "k"), 409, "RESOURCE_CHANGED")
		require.False(t, e.archived(id) || e.archived(own.UUID))
	},
	"cleanup-concurrent-use": func(t *testing.T, e *provisionEnv, _ provisionVector) {
		id := e.create(e.createRequest("k", "TEAM", "orbit")).Channel.Uuid
		e.rest("person-two", "POST", "/api/v1/channels/orbit/join", "", 200)
		refused(t, e.archive("k-clean", id, "k"), 409, "RESOURCE_IN_USE")
		require.False(t, e.archived(id))
	},
	"cleanup-channel-archive": func(t *testing.T, e *provisionEnv, v provisionVector) {
		id := e.create(e.createRequest("k-channel", "TEAM", "orbit")).Channel.Uuid
		e.rest("person-one", "POST", "/api/v1/channels/orbit/messages", `{"body":"hi"}`, 201)
		e.send(v, 1, "", map[string]string{"chn-1": id})
		require.False(t, e.archived(id))
	},
	"cleanup-emptied-is-still-used": func(t *testing.T, e *provisionEnv, v provisionVector) {
		id := e.create(e.createRequest("k-channel", "TEAM", "orbit")).Channel.Uuid
		ch, err := e.store.GetChannelByUUID(id)
		require.NoError(t, err)
		require.NoError(t, e.store.CreateAttachment(&domain.Attachment{
			ID: "att-1", UploaderIdentityID: e.ids["person-one"], ChannelID: ch.ID, Status: domain.AttachmentPending, Filename: "a", ContentType: "image/png", CreatedAt: time.Now(),
		}))
		_, err = e.store.DeletePendingAttachment("att-1", e.ids["person-one"], ch.ID)
		require.NoError(t, err)
		e.send(v, len(v.Steps)-1, "", map[string]string{"chn-1": id})
		require.False(t, e.archived(id))
	},
	"cleanup-archive-uuid-mismatch": func(t *testing.T, e *provisionEnv, v provisionVector) {
		one := e.create(e.createRequest("k-channel", "TEAM", "orbit")).Channel.Uuid
		two := e.create(e.createRequest("k-2", "TEAM", "comet")).Channel.Uuid
		e.send(v, 0, "", map[string]string{"chn-1": one, "chn-2": two})
		require.False(t, e.archived(one) || e.archived(two))
	},
	"team-missing-in-directory": func(t *testing.T, e *provisionEnv, v provisionVector) {
		list := e.teams
		list[0].Projects = nil
		e.setTeams(list...)
		polls := len(e.hive.IfNoneMatch())
		e.send(v, 0, "", nil)
		require.Len(t, e.hive.IfNoneMatch(), polls+1, "one refresh")

		// Hive has it now, but Sharkfin didn't poll since.
		list = append(slices.Clone(list), domain.Team{ID: "tm_7", Slug: "seven", Members: list[0].Members, Projects: []domain.Project{{ID: "prj-1", Name: "orbit"}}})
		e.hive.SetTeams(list...)
		ctx := previewContext()
		ctx["team_id"] = "tm_7"
		digest := e.preview("TEAM", "orbit", obj{"context": ctx}).Audience.Digest
		e.send(v, 2, digest, nil)
	},
	"audience-drift-channel": func(t *testing.T, e *provisionEnv, v provisionVector) {
		digest := e.preview("TEAM", "orbit", nil).Audience.Digest
		e.changeTeam(func(a *domain.Team) {
			for i := range 40 {
				a.Members = append(a.Members, userMember(fmt.Sprintf("new-%d", i)))
			}
		})
		e.send(v, 1, digest, nil)
		require.False(t, e.exists("orbit"))
	},
	"channel-members-preview": func(t *testing.T, e *provisionEnv, v provisionVector) {
		var res sharkfinv1.PreviewChannelProvisioningResponse
		require.NoError(t, wire.Unmarshal(e.send(v, 0, "", nil).Body.Bytes(), &res))
		require.True(t, res.NameAvailable)
		require.Empty(t, res.BlockedReasons)
		require.Equal(t, commonv1.AudienceScope_AUDIENCE_SCOPE_MEMBERS, res.Audience.Scope)
		require.EqualValues(t, []int32{2, 1}, []int32{int32(res.Audience.HumanCount), int32(res.Audience.AgentCount)})
		require.Contains(t, res.SupportedAudienceModes, modeMembers)
		require.Contains(t, res.SupportedAudienceModes, modeTeam)

		// Once the plan has made the agent, which never connects before, the same
		// digest holds.
		e.changeTeam(func(a *domain.Team) { a.Members = append(a.Members, agentMember("orbit-lead", true)) })
		req := e.createRequest("k", "MEMBERS", "orbit", "person-one", "person-two", "orbit-lead")
		require.Equal(t, res.Audience.Digest, req["expected_audience_digest"])
		e.create(req)
		require.True(t, e.member("person-one", "orbit"))
		require.True(t, e.member("person-two", "orbit"))
		lead, err := e.store.GetIdentityByUsername("orbit-lead")
		require.NoError(t, err)
		require.Equal(t, []string{"mtls:orbit-lead", domain.IdentityTypeAgent}, []string{lead.AuthID, lead.Type})
		e.ids["orbit-lead"] = lead.ID
		require.True(t, e.member("orbit-lead", "orbit"))
	},
}

// vectorsElsewhere are scenarios without a call that Sharkfin could answer.
var vectorsElsewhere = map[string]string{
	"older-service-fails-closed":             "how Flow treats a service without these routes",
	"older-service-unconditional-delete":     "how Flow treats a service without these routes",
	"enroll-old-host-denied":                 "certificate enrollment in Hive",
	"enroll-expired-certificate-old-session": "certificate enrollment in Hive",
	"agent-handle-of-new-project":            "TestProjectHandle",
}

func TestProvisioningVectors(t *testing.T) {
	vectors := provisionVectors(t)
	for id := range vectors {
		require.True(t, provisionCases[id] != nil || vectorsElsewhere[id] != "", "no test for the vector %s", id)
	}
	for id, run := range provisionCases {
		require.Contains(t, vectors, id)
		t.Run(id, func(t *testing.T) {
			eachProvisionStore(t, func(t *testing.T, e *provisionEnv) { run(t, e, vectors[id]) })
		})
	}
}

func TestProvisioningRefusals(t *testing.T) {
	eachProvisionStore(t, func(t *testing.T, e *provisionEnv) {
		good := e.createRequest("k", "TEAM", "orbit")
		change := func(edit func(req, ctx, channel obj)) obj {
			raw, err := json.Marshal(good)
			require.NoError(t, err)
			var req obj
			require.NoError(t, json.Unmarshal(raw, &req))
			edit(req, req["context"].(obj), req["channel"].(obj))
			return req
		}
		_, err := e.store.UpsertIdentity("tester:bob", "t-bob", "Bob", "user", "user")
		require.NoError(t, err)
		_, err = e.store.UpsertIdentity("uuid-gone", "gone", "Gone", "user", "user")
		require.NoError(t, err)
		_, err = e.store.SetIdentityDeactivated("gone", true)
		require.NoError(t, err)
		e.changeTeam(func(a *domain.Team) {
			a.Members = append(a.Members, domain.TeamMember{Kind: "user", Principal: "tester:bob", Username: "t-bob"}, userMember("gone"), userMember("never"))
		})

		for name, tc := range map[string]struct {
			status int
			code   string
			edit   func(req, ctx, channel obj)
		}{
			"no plan":          {400, "INVALID_CONTEXT", func(_, ctx, _ obj) { delete(ctx, "plan_id") }},
			"no step":          {400, "INVALID_CONTEXT", func(_, ctx, _ obj) { ctx["step_id"] = "" }},
			"no team":          {400, "INVALID_CONTEXT", func(_, ctx, _ obj) { delete(ctx, "team_id") }},
			"unknown field":    {400, "INVALID_CONTEXT", func(_, ctx, _ obj) { ctx["scope"] = "x" }},
			"no context":       {400, "INVALID_CONTEXT", func(req, _, _ obj) { delete(req, "context") }},
			"no key":           {400, "INVALID_CONTEXT", func(req, _, _ obj) { delete(req, "idempotency_key") }},
			"long key":         {400, "INVALID_CONTEXT", func(req, _, _ obj) { req["idempotency_key"] = strings.Repeat("k", 129) }},
			"no digest":        {400, "INVALID_CONTEXT", func(req, _, _ obj) { delete(req, "expected_audience_digest") }},
			"public":           {400, "INVALID_CONTEXT", func(_, _, ch obj) { ch["public"] = false }},
			"parent":           {400, "INVALID_CONTEXT", func(_, _, ch obj) { ch["parent"] = "general" }},
			"members of team":  {400, "INVALID_CONTEXT", func(_, _, ch obj) { ch["members"] = []string{"person-two"} }},
			"bad name":         {400, "INVALID_CONTEXT", func(_, _, ch obj) { ch["name"] = "a b" }},
			"wrong digest":     {409, "CONFIRMATION_REQUIRED", func(req, _, _ obj) { req["expected_audience_digest"] = "x" }},
			"external tester":  {403, "DELEGATION_DENIED", func(_, ctx, _ obj) { ctx["actor_subject"] = "tester:bob" }},
			"deactivated":      {403, "DELEGATION_DENIED", func(_, ctx, _ obj) { ctx["actor_subject"] = "uuid-gone" }},
			"never signed in":  {403, "DELEGATION_DENIED", func(_, ctx, _ obj) { ctx["actor_subject"] = "uuid-never" }},
			"an agent":         {403, "DELEGATION_DENIED", func(_, ctx, _ obj) { ctx["actor_subject"] = "uuid-builder" }},
			"not in the team":  {403, "DELEGATION_DENIED", func(_, ctx, _ obj) { ctx["actor_subject"] = "uuid-stranger" }},
			"no right to it":   {403, "DELEGATION_DENIED", func(_, ctx, _ obj) { ctx["actor_subject"] = "uuid-person-two" }},
			"another grouping": {403, "DELEGATION_DENIED", func(_, _, ch obj) { ch["team"] = "beta" }},
			"unknown project":  {503, "UNAVAILABLE", func(_, _, ch obj) { ch["project_id"] = "prj-9" }},
			"fort under rules": {422, "AUDIENCE_UNSUPPORTED", func(_, _, ch obj) {
				ch["name"], ch["audience_mode"] = "ruled-1", "CHANNEL_AUDIENCE_MODE_FORT"
			}},
		} {
			refused(t, e.flow(createPath, change(tc.edit)), tc.status, tc.code)
			require.False(t, e.exists("orbit"), name)
		}
		refused(t, e.flow(createPath, "{"), 400, "INVALID_CONTEXT")

		// The refusals took no key.
		good = e.createRequest("k", "TEAM", "orbit")
		good["channel"].(obj)["team"] = "alpha"
		id := e.create(good).Channel.Uuid
		ch, err := e.store.GetChannelByUUID(id)
		require.NoError(t, err)
		require.Equal(t, "team-a", ch.TeamID)

		// Hive down: a directory that is still fresh is enough, a lookup isn't.
		e.hive.SetResponse(500, "")
		e.create(good)
		refused(t, e.flow(createPath, change(func(_, ctx, _ obj) { ctx["team_id"] = "tm_9" })), 503, "UNAVAILABLE")
	})
}

// A project that is gone from Hive doesn't keep its channel from the cleanup.
func TestProvisioningCleanupWithoutProject(t *testing.T) {
	eachProvisionStore(t, func(t *testing.T, e *provisionEnv) {
		id := e.create(e.createRequest("k", "TEAM", "orbit")).Channel.Uuid
		e.changeTeam(func(a *domain.Team) { a.Projects = nil })
		require.Equal(t, 200, e.archive("c", id, "k").Code)
		require.True(t, e.archived(id))
	})
}

func TestProvisioningAudits(t *testing.T) {
	e := newProvisionEnv(t, t.TempDir()+"/sharkfin.db")
	req := e.createRequest("k", "TEAM", "orbit")
	var out strings.Builder
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	e.create(req)
	line := out.String()
	for _, want := range []string{"service=service-flow", "actor=person-one", "run=run-1", "team=team-a"} {
		require.Contains(t, line, want)
	}
}

// Agents that a plan creates count in the preview, and nothing drifts when they
// are there.
func TestProvisioningPlannedAgents(t *testing.T) {
	eachProvisionStore(t, func(t *testing.T, e *provisionEnv) {
		before := e.preview("TEAM", "orbit", nil).Audience
		planned := e.preview("TEAM", "orbit", obj{"planned_agent_ids": []string{"orbit-lead"}}).Audience
		require.Equal(t, before.AgentCount+1, planned.AgentCount)
		require.Equal(t, before.HumanCount, planned.HumanCount)
		require.NotEqual(t, before.Digest, planned.Digest)
		e.changeTeam(func(a *domain.Team) { a.Members = append(a.Members, agentMember("orbit-lead", true)) })
		req := e.createRequest("k", "TEAM", "orbit")
		require.Equal(t, planned.Digest, req["expected_audience_digest"])
		e.create(req)

		// Agents can't read this fort's public channels.
		fort := e.preview("FORT", "plaza", nil).Audience
		require.EqualValues(t, 0, fort.AgentCount)
		require.Equal(t, fort.Digest, e.preview("FORT", "plaza", obj{"planned_agent_ids": []string{"scout"}}).Audience.Digest)
		e.setPolicy(strings.Replace(provisionPolicy, `"read": ["group:human"]`, `"read": ["group:human", "scout"]`, 1))
		open := e.preview("FORT", "plaza", obj{"planned_agent_ids": []string{"scout"}}).Audience
		require.EqualValues(t, 1, open.AgentCount)
		require.NotEqual(t, fort.Digest, open.Digest)
	})
}

// Hive has the agents and the project that a plan created before Sharkfin polls
// it again. The first create call must see them, and still notice real drift.
func TestProvisioningStaleDirectory(t *testing.T) {
	// planned confirms a channel for a plan with a new agent, which Hive then has,
	// with whatever else change does. The saved directory stays old.
	planned := func(e *provisionEnv, key, mode, name, project string, change func(teams []domain.Team)) obj {
		channel := obj{"name": name, "audience_mode": "CHANNEL_AUDIENCE_MODE_" + mode}
		more := obj{"planned_agent_ids": []string{name + "-lead"}}
		if mode == "MEMBERS" {
			channel["members"] = []string{name + "-lead"}
			more["members"] = channel["members"]
		}
		if project != "" {
			channel["project_id"] = project
		}
		req := obj{
			"context": executionContext(), "idempotency_key": key, "channel": channel,
			"expected_audience_digest": e.preview(mode, name, more).Audience.Digest,
		}
		list := slices.Clone(e.teams)
		for i := range list {
			list[i].Members, list[i].Projects = slices.Clone(list[i].Members), slices.Clone(list[i].Projects)
		}
		list[0].Members = append(list[0].Members, agentMember(name+"-lead", true))
		if change != nil {
			change(list)
		}
		e.teams = list
		e.hive.SetTeams(list...)
		return req
	}
	addProject := func(list []domain.Team) {
		list[0].Projects = append(list[0].Projects, domain.Project{ID: "prj-new", Name: "new"})
	}
	addPerson := func(list []domain.Team) { list[0].Members = append(list[0].Members, userMember("stranger")) }
	dropActor := func(list []domain.Team) { list[0].Members = list[0].Members[1:] }

	for name, tc := range map[string]struct {
		mode, project string
		change        func([]domain.Team)
		status        int
		code          string // of the refusal
	}{
		"new project":          {"TEAM", "prj-new", addProject, 201, ""},
		"known project":        {"TEAM", "prj-1", nil, 201, ""},
		"no project":           {"TEAM", "", nil, 201, ""},
		"named agent":          {"MEMBERS", "", nil, 201, ""},
		"drift, new project":   {"TEAM", "prj-new", func(l []domain.Team) { addProject(l); addPerson(l) }, 409, "CONFIRMATION_REQUIRED"},
		"drift, known project": {"TEAM", "prj-1", addPerson, 409, "CONFIRMATION_REQUIRED"},
		"drift, no project":    {"TEAM", "", addPerson, 409, "CONFIRMATION_REQUIRED"},
		"actor left":           {"TEAM", "", dropActor, 403, "DELEGATION_DENIED"},
		"actor left, project":  {"TEAM", "prj-new", func(l []domain.Team) { addProject(l); dropActor(l) }, 403, "DELEGATION_DENIED"},
		"actor left, named":    {"MEMBERS", "", dropActor, 403, "DELEGATION_DENIED"},
		"project moved":        {"TEAM", "prj-1", func(l []domain.Team) { l[1].Projects, l[0].Projects = l[0].Projects, nil }, 403, "DELEGATION_DENIED"},
		"team gone":            {"TEAM", "", func(l []domain.Team) { l[0].ID = "team-c" }, 503, "UNAVAILABLE"},
	} {
		t.Run(name, func(t *testing.T) {
			eachProvisionStore(t, func(t *testing.T, e *provisionEnv) {
				polls := len(e.hive.IfNoneMatch())
				rec := e.flow(createPath, planned(e, "k", tc.mode, "comet", tc.project, tc.change))
				require.Len(t, e.hive.IfNoneMatch(), polls+1, "one refresh")
				if tc.code != "" {
					refused(t, rec, tc.status, tc.code)
				} else {
					require.Equal(t, tc.status, rec.Code, rec.Body.String())
				}
				require.Equal(t, tc.code == "", e.exists("comet"))
			})
		})
	}

	t.Run("Hive down", func(t *testing.T) {
		eachProvisionStore(t, func(t *testing.T, e *provisionEnv) {
			req := planned(e, "k", "TEAM", "comet", "", nil)
			e.hive.SetResponse(500, "")
			refused(t, e.flow(createPath, req), 503, "UNAVAILABLE")
			require.False(t, e.exists("comet"))
			// The refusal took no key.
			e.hive.SetTeams(e.teams...)
			e.create(req)
		})
	})
}

// may says whether somebody reads and writes in a channel over REST, WebSocket
// and MCP. All must agree.
func (e *provisionEnv) may(who, channel string) bool {
	e.t.Helper()
	conn := e.dial(who)
	ref := obj{"channel": channel}
	caller := e.identity(who)
	req := httptest.NewRequest("GET", "/api/v1/channels/"+channel+"/messages", nil)
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req.WithContext(auth.ContextWithIdentity(req.Context(), caller)))
	read := rec.Code == 200
	ok, d := e.call(conn, "history", ref)
	require.Equal(e.t, read, ok, "%s history over WebSocket: %s", who, d)
	ok, d = e.tool(who, e.mcp.handleHistory, ref)
	require.Equal(e.t, read, ok, "%s history over MCP: %s", who, d)
	write := e.as(caller, "/api/v1/channels/"+channel+"/messages", obj{"body": "hi from " + who}).Code == 201
	require.Equal(e.t, read, write, "%s writes", who)
	ok, d = e.call(conn, "send_message", obj{"channel": channel, "body": "hi"})
	require.Equal(e.t, write, ok, "%s sends over WebSocket: %s", who, d)
	_, list := e.call(conn, "channel_list", nil)
	require.Equal(e.t, read, strings.Contains(list, `"name":"`+channel+`"`), "%s lists", who)
	return read
}

// The audience holds from the start, without a rule for the channel.
func TestProvisionedAudiences(t *testing.T) {
	eachProvisionStore(t, func(t *testing.T, e *provisionEnv) {
		e.create(e.createRequest("k1", "TEAM", "orbit"))
		require.False(t, e.member("person-two", "orbit"))
		require.True(t, e.may("person-two", "orbit"), "a teammate needn't join")
		require.True(t, e.may("builder", "orbit"), "nor an agent of the team")
		require.False(t, e.may("stranger", "orbit"))
		e.rest("stranger", "POST", "/api/v1/channels/orbit/join", "", 403)
		e.rest("stranger", "GET", "/api/v1/channels/orbit", "", 403)

		// Sub-channels are the team's too.
		e.rest("person-one", "POST", "/api/v1/channels", `{"name":"lab","parent":"orbit"}`, 201)
		require.True(t, e.may("person-two", "orbit-lab"))
		require.False(t, e.may("stranger", "orbit-lab"))

		// Membership of the channel doesn't outlast that of the team.
		e.rest("person-two", "POST", "/api/v1/channels/orbit/join", "", 200)
		e.changeTeam(func(a *domain.Team) { a.Members = slices.Delete(a.Members, 1, 2) })
		require.True(t, e.member("person-two", "orbit"))
		require.False(t, e.may("person-two", "orbit"))
		e.changeTeam(func(a *domain.Team) { a.Members = append(a.Members, userMember("stranger")) })
		require.True(t, e.may("stranger", "orbit"), "new teammates are in at once")

		e.create(e.createRequest("k2", "MEMBERS", "den", "builder"))
		require.True(t, e.may("person-one", "den"))
		require.True(t, e.may("builder", "den"), "no rule names the agent")
		require.False(t, e.may("stranger", "den"), "a teammate, but not named")

		e.create(e.createRequest("k3", "FORT", "plaza"))
		e.rest("person-two", "POST", "/api/v1/channels/plaza/join", "", 200)
		require.True(t, e.may("person-two", "plaza"))
		ch, err := e.store.GetChannelByName("plaza")
		require.NoError(t, err)
		outsider := auth.Identity{ID: "tester:bob", Username: "t-bob", Type: "user", Groups: []string{"human"}, External: true}
		require.False(t, checkPolicyChannelAccess(e.rel, outsider, ch.UUID, ch.Name, ch.Access(), "read"))
		outsider.External = false
		require.True(t, checkPolicyChannelAccess(e.rel, outsider, ch.UUID, ch.Name, ch.Access(), "read"))
	})
}

// Without a usable team list nobody passes for a teammate.
func TestTeamAudienceWithoutDirectory(t *testing.T) {
	access := domain.ChannelAccess{Audience: domain.AudienceTeam, TeamID: "team-a"}
	for _, rel := range []*policy.Reloader{nil, policy.NewDynamicReloader(nil, nil)} {
		require.False(t, checkPolicyChannelAccess(rel, auth.Identity{ID: "uuid-person-one", Username: "person-one"}, "u", "orbit", access, "read"))
	}
}

// Live messages follow the audience: teammates get them as in a public channel,
// by joining or a mention, and lose them with the team.
func TestTeamAudienceBroadcast(t *testing.T) {
	e := newProvisionEnv(t, t.TempDir()+"/sharkfin.db")
	mate, stranger := e.dial("person-two"), e.dial("stranger")
	e.create(e.createRequest("k", "TEAM", "orbit"))
	require.Contains(t, e.events(mate), "channel.updated")
	say := func() {
		e.rest("person-one", "POST", "/api/v1/channels/orbit/messages", `{"body":"@person-two @stranger hi"}`, 201)
	}
	say()
	require.Contains(t, e.events(mate), "message.new")
	e.rest("person-two", "POST", "/api/v1/channels/orbit/join", "", 200)
	e.events(mate)
	e.changeTeam(func(a *domain.Team) { a.Members = slices.Delete(a.Members, 1, 2) })
	say()
	require.NotContains(t, e.events(mate), "message.new")
	require.Empty(t, e.events(stranger))
}

// A new project's handle is for the agents that Hive names, and moves on when its
// holder goes offline, without a rule for it in the policy.
func TestProjectHandle(t *testing.T) {
	team := func(eligible ...string) domain.Team {
		tm := coreTeam(agentMember("a", false), agentMember("b", false), agentMember("c", false))
		tm.SharkfinHandle = ""
		tm.Projects = []domain.Project{{ID: "prj-1", Name: "orbit", SharkfinHandle: "orbit", EligibleHolderAgentIDs: eligible}}
		return tm
	}
	e := newTeamEnv(t, team())
	require.Empty(t, e.holder("orbit"), "nobody may hold it yet")
	e.presence.online["a"], e.presence.online["b"], e.presence.online["c"] = true, true, true
	e.poll(team("a", "b"))
	require.NoError(t, e.claim("a", "orbit"))
	require.Equal(t, "a", e.holder("orbit"))
	require.Error(t, e.claim("c", "orbit"), "a teammate that Hive doesn't name")

	e.presence.online["a"] = false
	e.handles.run()
	require.Equal(t, "b", e.holder("orbit"))

	e.poll(team("a"))
	require.NotEqual(t, "b", e.holder("orbit"), "no longer eligible")
}
