// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const setupPath = "/api/v1/policy/setup-grants"

// setupPolicy has the super admin root, the admin service-other, and the permissions given by hand.
func setupPolicy(manual ...domain.SetupGrantKey) string {
	rules := []obj{}
	for i, m := range manual {
		rules = append(rules, obj{"id": fmt.Sprintf("by-hand-%d", i), "principals": []string{m.ServicePrincipal},
			"capabilities": []obj{{"permission": m.Operation, "scope": obj{"team": m.TeamID}}}})
	}
	raw, _ := json.Marshal(rules)
	return `{
		"groups": {"super_admin": ["root"], "admin": ["service-other"], "human": ["person-one", "person-two", "stranger"], "services": ["service-flow", "service-hive"], "agents": ["builder"]},
		"public_channels": {"read": ["group:human"], "write": ["group:human"]},
		"channels": [{"channel": "*", "read": ["root"], "write": ["root", "group:services"], "manage": ["person-one"]}],
		"sharkfin": ` + string(raw) + `
	}`
}

// --- The shared contract vectors ---

type setupRead struct {
	Directory   string  `json:"directory"`
	Seq         *uint64 `json:"seq,string"`
	Checkpoint  string  `json:"checkpoint"`
	NotFound    bool    `json:"not_found"`
	Unavailable bool    `json:"unavailable"`
}

type setupStep struct {
	Do           string          `json:"do"`
	Request      json.RawMessage `json:"request"`
	Hive         []setupRead     `json:"hive"`
	BeforeCommit []setupStep     `json:"before_commit"`
	CommitFails  bool            `json:"commit_fails"`
	PolicyAdmin  *bool           `json:"policy_admin"`
	Caller       string          `json:"caller"`
	Principal    string          `json:"service_principal"`
	Operation    string          `json:"operation"`
	TeamID       string          `json:"team_id"`
	ProjectID    string          `json:"project_id"`
	ActorAllowed *bool           `json:"actor_allowed"`
	Answer       struct {
		Status   int             `json:"status"`
		Code     string          `json:"code"`
		Body     json.RawMessage `json:"body"`
		Rules    json.RawMessage `json:"rules"`
		Revision string          `json:"revision"`
	} `json:"answer"`
}

type setupScenario struct {
	ID       string `json:"id"`
	Receiver string `json:"receiver"`
	Cache    string `json:"cache"`
	Manual   []struct {
		Principal string `json:"service_principal"`
		Operation string `json:"operation"`
		TeamID    string `json:"team_id"`
	} `json:"manual"`
	Steps []setupStep `json:"steps"`
}

type setupVectors struct {
	Operations      map[string][]string    `json:"operations"`
	NeverOperations []string               `json:"never_operations"`
	Directories     map[string]obj         `json:"directories"`
	Checkpoints     map[string]interface{} `json:"checkpoints"`
	Scenarios       []setupScenario        `json:"scenarios"`
}

// loadSetupVectors reads contract-tests/delegation_opt_in_v1.json of the Proto
// release in go.mod. Its scenarios are written for Combine, so their operations
// are replaced with Sharkfin's, in the same order.
func loadSetupVectors(t *testing.T) setupVectors {
	t.Helper()
	dir, err := exec.CommandContext(t.Context(), "go", "list", "-m", "-f", "{{.Dir}}", "github.com/Work-Fort/Proto").Output()
	require.NoError(t, err)
	raw, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(dir)), "contract-tests", "delegation_opt_in_v1.json"))
	require.NoError(t, err)
	var v, own setupVectors
	require.NoError(t, json.Unmarshal(raw, &own))
	mapped := strings.NewReplacer(
		`"combine:delegate:import-start"`, `"sharkfin:provisioning:channel_archive"`,
		`"combine:delegate:repo-create"`, `"sharkfin:provisioning:channel_create"`,
		`"combine:delegate:repo-preview"`, `"sharkfin:provisioning:channel_preview"`,
	).Replace(string(raw))
	require.NoError(t, json.Unmarshal([]byte(mapped), &v))
	v.Operations = own.Operations
	v.Scenarios = slices.DeleteFunc(v.Scenarios, func(s setupScenario) bool { return s.Receiver == "hive" })
	require.Len(t, v.Scenarios, 41, "the vectors changed: see whether the scenarios still run as they should")
	return v
}

// setupStore runs a step's changes just before its own transaction.
type setupStore struct {
	domain.Store
	beforeCommit func() error
}

func (s *setupStore) before() error {
	fn := s.beforeCommit
	s.beforeCommit = nil
	if fn == nil {
		return nil
	}
	return fn()
}

func (s *setupStore) ChangeSetupGrantRules(c domain.SetupGrantChange) (string, error) {
	if err := s.before(); err != nil {
		return "", err
	}
	return s.Store.ChangeSetupGrantRules(c)
}

func (s *setupStore) IssueSetupGrant(k domain.SetupGrantKey, checked domain.SetupGrantCutoff, at time.Time) (bool, error) {
	if err := s.before(); err != nil {
		return false, err
	}
	return s.Store.IssueSetupGrant(k, checked, at)
}

func (s *setupStore) SuspendSetupGrantRule(principal, operation string, checked domain.SetupGrantCutoff, reason string, at time.Time) (bool, error) {
	if err := s.before(); err != nil {
		return false, err
	}
	return s.Store.SuspendSetupGrantRule(principal, operation, checked, reason, at)
}

// setupRun runs scenarios through the real routes for administrators, and calls
// through a route that has only what every provisioning route does.
type setupRun struct {
	t      *testing.T
	v      setupVectors
	dsn    string
	e      *provisionEnv
	store  *setupStore
	manual []domain.SetupGrantKey
	reads  []setupRead
	cache  string
}

func (r *setupRun) start() {
	r.t.Helper()
	r.e = newProvisionEnv(r.t, r.dsn)
	_, err := r.e.store.UpsertIdentity("uuid-service-hive", "service-hive", "service-hive", "service", domain.RoleUser)
	require.NoError(r.t, err)
	r.store = &setupStore{Store: r.e.store}
	r.e.admin.store = r.store
	r.e.setPolicy(setupPolicy(r.manual...))
	for op, capability := range provisionCapabilities {
		r.e.mux.HandleFunc("POST /call/"+capability, func(w http.ResponseWriter, req *http.Request) {
			var body sharkfinv1.PreviewChannelProvisioningRequest
			r.e.admin.serveProvisioning(w, req, op, &body, func(c *provisionCall) (int, []byte, error) {
				x := body.GetContext()
				if err := c.authorize(x.GetActorIssuer(), x.GetActorSubject(), x.GetTeamId()); err != nil {
					return 0, nil, err
				}
				project := func() error { return c.authorizeProject(body.GetName()) }
				if err := project(); err != nil {
					return 0, nil, err
				}
				return http.StatusOK, []byte("{}"), c.authorizeDelegation(project)
			})
		})
	}
	r.e.hive.SetHandler(r.serveHive)
	r.reads = []setupRead{{Directory: r.cache}}
	_, err = r.e.dir.ReadHistory(r.t.Context())
	require.NoError(r.t, err)
}

// serveHive answers the reads of the current step, in order.
func (r *setupRun) serveHive(w http.ResponseWriter, req *http.Request) {
	if len(r.reads) == 0 {
		r.t.Errorf("unexpected read of %s", req.URL)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	next := r.reads[0]
	r.reads = r.reads[1:]
	want := "/v1/directory/teams"
	if next.Seq != nil {
		want += "/history-checkpoint?seq=" + strconv.FormatUint(*next.Seq, 10)
	}
	if req.URL.RequestURI() != want || req.Header.Get("If-None-Match") != "" {
		r.t.Errorf("read of %s (If-None-Match %q), want %s", req.URL, req.Header.Get("If-None-Match"), want)
	}
	switch {
	case next.Unavailable:
		w.WriteHeader(http.StatusServiceUnavailable)
	case next.NotFound:
		w.WriteHeader(http.StatusNotFound)
	case next.Seq != nil:
		require.Contains(r.t, r.v.Checkpoints, next.Checkpoint)
		_ = json.NewEncoder(w).Encode(r.v.Checkpoints[next.Checkpoint])
	default:
		require.Contains(r.t, r.v.Directories, next.Directory)
		r.cache = next.Directory
		// The vectors have no members. person-one is in every team.
		raw, _ := json.Marshal(r.v.Directories[next.Directory])
		var dir obj
		_ = json.Unmarshal(raw, &dir)
		if list, ok := dir["teams"].([]any); ok {
			for _, team := range list {
				team.(obj)["members"] = []obj{{"kind": "user", "principal": "uuid-person-one", "username": "person-one"}}
			}
		}
		_ = json.NewEncoder(w).Encode(dir)
	}
}

// bare is a body as the scenarios have it, without times and administrators.
func bare(t *testing.T, raw []byte) any {
	t.Helper()
	var v any
	require.NoError(t, json.Unmarshal(raw, &v), string(raw))
	var strip func(v any)
	strip = func(v any) {
		switch v := v.(type) {
		case obj:
			for _, k := range []string{"updated_at", "updated_by", "issued_at", "revoked_at", "revoked_by"} {
				delete(v, k)
			}
			for _, x := range v {
				strip(x)
			}
		case []any:
			for _, x := range v {
				strip(x)
			}
		}
	}
	strip(v)
	return v
}

func (r *setupRun) send(who, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	id := r.e.service(who)
	if who == "root" {
		id = r.e.identity(who)
	}
	rec := httptest.NewRecorder()
	r.e.mux.ServeHTTP(rec, req.WithContext(auth.ContextWithIdentity(req.Context(), id)))
	return rec
}

func (r *setupRun) run(steps []setupStep) {
	r.t.Helper()
	outer := r.reads
	for i, s := range steps {
		where := fmt.Sprintf("step %d (%s %s)", i+1, s.Do, s.TeamID)
		r.reads = slices.Clone(s.Hive)
		if s.BeforeCommit != nil || s.CommitFails {
			r.store.beforeCommit = func() error {
				r.run(s.BeforeCommit)
				if s.CommitFails {
					return errors.New("the commit fails")
				}
				return nil
			}
		}
		admin := "root"
		if s.PolicyAdmin != nil && !*s.PolicyAdmin {
			admin = "service-hive"
		}
		var rec *httptest.ResponseRecorder
		want := s.Answer.Body
		switch s.Do {
		case "enable", "disable":
			rec = r.send(admin, "POST", setupPath+"/rules/"+s.Do, string(s.Request))
		case "revoke":
			rec = r.send(admin, "POST", setupPath+"/grants/revoke", string(s.Request))
		case "bulk_revoke":
			rec = r.send(admin, "POST", setupPath+"/grants/bulk-revoke", string(s.Request))
		case "list_grants":
			var filter obj
			require.NoError(r.t, json.Unmarshal(s.Request, &filter))
			q := url.Values{}
			for k, v := range filter {
				q.Set(k, fmt.Sprint(v))
			}
			rec = r.send(admin, "GET", setupPath+"/grants?"+q.Encode(), "")
		case "list_rules":
			rec = r.send(admin, "GET", setupPath+"/rules", "")
			got := bare(r.t, rec.Body.Bytes()).(obj)
			require.Len(r.t, got["operations"], 3, where)
			delete(got, "operations")
			if got["rules"] == nil {
				got["rules"] = []any{}
			}
			raw, _ := json.Marshal(got)
			require.JSONEq(r.t, fmt.Sprintf(`{"rules":%s,"revision":%q}`, s.Answer.Rules, s.Answer.Revision), string(raw), where)
			require.Equal(r.t, 200, rec.Code, where)
			continue
		case "call":
			ctx := obj{"actor_issuer": provisionIssuer, "actor_subject": "uuid-person-one", "team_id": s.TeamID}
			if s.ActorAllowed != nil && !*s.ActorAllowed {
				ctx["actor_subject"] = "uuid-stranger"
			}
			raw, _ := json.Marshal(obj{"context": ctx, "name": s.ProjectID})
			rec = r.send(s.Caller, "POST", "/call/"+s.Operation, string(raw))
		case "grant_by_hand":
			r.manual = append(r.manual, domain.SetupGrantKey{ServicePrincipal: s.Principal, Operation: s.Operation, TeamID: s.TeamID})
			r.e.setPolicy(setupPolicy(r.manual...))
			continue
		case "restart":
			require.NoError(r.t, r.e.store.Close())
			r.start()
			continue
		default:
			require.Fail(r.t, "unknown step", where)
		}
		require.Equal(r.t, s.Answer.Status, rec.Code, "%s: %s", where, rec.Body.String())
		if s.Answer.Code != "" {
			require.Contains(r.t, rec.Body.String(), strconv.Quote(s.Answer.Code), where)
		}
		require.Empty(r.t, r.reads, "%s: reads of Hive are missing", where)
		if want != nil {
			raw, _ := json.Marshal(bare(r.t, rec.Body.Bytes()))
			require.JSONEq(r.t, string(want), string(raw), where)
		}
	}
	r.reads = outer
}

// eachSetupDSN runs a test on an empty SQLite database and, when SHARKFIN_DB
// names one, on Postgres.
func eachSetupDSN(t *testing.T, run func(t *testing.T, dsn string)) {
	t.Run("sqlite", func(t *testing.T) { run(t, t.TempDir()+"/sharkfin.db") })
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("SHARKFIN_DB")
		if !strings.HasPrefix(dsn, "postgres") {
			t.Skip("SHARKFIN_DB is not a Postgres DSN")
		}
		run(t, postgresSchema(t, dsn))
	})
}

func TestSetupGrantVectors_Scenarios(t *testing.T) {
	v := loadSetupVectors(t)
	for _, s := range v.Scenarios {
		t.Run(s.ID, func(t *testing.T) {
			t.Parallel()
			eachSetupDSN(t, func(t *testing.T, dsn string) {
				r := &setupRun{t: t, v: v, dsn: dsn, cache: s.Cache}
				for _, m := range s.Manual {
					r.manual = append(r.manual, domain.SetupGrantKey{ServicePrincipal: m.Principal, Operation: m.Operation, TeamID: m.TeamID})
				}
				r.start()
				r.run(s.Steps)
			})
		})
	}
}

func TestSetupGrantVectors_Operations(t *testing.T) {
	v := loadSetupVectors(t)
	require.Equal(t, v.Operations["sharkfin"], setupGrantOperations)
	for receiver, ops := range v.Operations {
		for _, op := range ops {
			require.Equal(t, receiver == "sharkfin", checkSetupNames("service-flow", []string{op}) == "", op)
		}
	}
	for _, op := range v.NeverOperations {
		require.NotEmpty(t, checkSetupNames("service-flow", []string{op}), "%q", op)
	}
	for _, who := range []string{"", "*", "service-*", "group:services", "team:alpha", "type:service", "a b"} {
		require.NotEmpty(t, checkSetupNames(who, setupGrantOperations), "%q", who)
	}
}

// --- The real routes ---

// historyHive is a Hive whose history the test controls.
type historyHive struct {
	epoch string
	teams []domain.Team
	reads int
}

func (h *historyHive) digests() []string {
	hash := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
	out := []string{hash("workfort-hive-team-history-v1:" + h.epoch + ":0")}
	for i, team := range h.teams {
		out = append(out, hash(fmt.Sprintf("%s:%d:%s", out[i], i+1, team.ID)))
	}
	return out
}

func (h *historyHive) directory() obj {
	digests, list := h.digests(), []obj{}
	for i, team := range h.teams {
		raw, _ := json.Marshal(team)
		var out obj
		_ = json.Unmarshal(raw, &out)
		out["created_seq"], out["creation_history_digest"] = strconv.Itoa(i+1), digests[i+1]
		list = append(list, out)
	}
	return obj{"etag": fmt.Sprint(len(list)), "teams": list, "directory_epoch": h.epoch, "team_creation_watermark": strconv.Itoa(len(list)), "team_creation_digest": digests[len(list)]}
}

func (h *historyHive) serve(w http.ResponseWriter, r *http.Request) {
	h.reads++
	if r.URL.Path == "/v1/directory/teams/history-checkpoint" {
		d := h.digests()
		seq, err := strconv.Atoi(r.URL.Query().Get("seq"))
		if err != nil || seq >= len(d) {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(obj{"directory_epoch": h.epoch, "team_creation_watermark": strconv.Itoa(len(h.teams)),
			"seq": strconv.Itoa(seq), "history_digest": d[seq], "team_creation_digest": d[len(h.teams)]})
		return
	}
	_ = json.NewEncoder(w).Encode(h.directory())
}

// add creates a team with person-one and one project, prj-<id>.
func (h *historyHive) add(id string) {
	h.teams = append(h.teams, domain.Team{ID: id, Slug: id, Members: []domain.TeamMember{userMember("person-one")}, Projects: []domain.Project{{ID: "prj-" + id, Name: id}}})
}

type setupRoutes struct {
	*provisionEnv
	hive *historyHive
}

func newSetupRoutes(t *testing.T, dsn string, hive *historyHive, manual ...domain.SetupGrantKey) *setupRoutes {
	t.Helper()
	e := &setupRoutes{provisionEnv: newProvisionEnv(t, dsn), hive: hive}
	e.setPolicy(setupPolicy(manual...))
	e.provisionEnv.hive.SetHandler(hive.serve)
	require.NoError(t, e.dir.Poll(t.Context()))
	return e
}

func (e *setupRoutes) in(team string, ctx obj) obj {
	ctx["team_id"] = team
	return ctx
}

func (e *setupRoutes) previewIn(team string) *httptest.ResponseRecorder {
	return e.flow(previewPath, obj{"context": e.in(team, previewContext()), "name": "new-" + team, "audience_mode": "CHANNEL_AUDIENCE_MODE_TEAM"})
}

// createIn creates a channel in the team, with the digest of a preview.
func (e *setupRoutes) createIn(team, key, name string) *httptest.ResponseRecorder {
	e.t.Helper()
	digest := "none"
	if rec := e.previewIn(team); rec.Code == 200 {
		var res sharkfinv1.PreviewChannelProvisioningResponse
		require.NoError(e.t, wire.Unmarshal(rec.Body.Bytes(), &res))
		digest = res.Audience.Digest
	}
	return e.flow(createPath, obj{
		"context": e.in(team, executionContext()), "idempotency_key": key, "expected_audience_digest": digest,
		"channel": obj{"name": name, "project_id": "prj-" + team, "audience_mode": "CHANNEL_AUDIENCE_MODE_TEAM"},
	})
}

func (e *setupRoutes) archiveIn(team, key, uuid, createKey string) *httptest.ResponseRecorder {
	req := archiveRequest(key, uuid, createKey)
	req["context"] = e.in(team, executionContext())
	return e.flow(createPath+"/"+uuid+"/conditional-archive", req)
}

func (e *setupRoutes) manage(what string, body obj) string {
	e.t.Helper()
	raw, _ := json.Marshal(body)
	return e.rest("root", "POST", setupPath+"/"+what, string(raw), 200)
}

func (e *setupRoutes) enableAll(key, base string) {
	e.t.Helper()
	e.manage("rules/enable", obj{"idempotency_key": key, "service_principal": "service-flow", "operations": setupGrantOperations, "base_revision": base})
}

func createdUUID(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	require.Equal(t, 201, rec.Code, rec.Body.String())
	var res sharkfinv1.ProvisionChannelResponse
	require.NoError(t, wire.Unmarshal(rec.Body.Bytes(), &res))
	return res.Channel.Uuid
}

// TestDisableAutoSetupKeepsIssuedGrants: disabling automatic setup grants stops
// new grants only. Issued ones keep working on every route, also after a restart,
// until they are revoked. Then no retry brings them back.
func TestDisableAutoSetupKeepsIssuedGrants(t *testing.T) {
	eachSetupDSN(t, func(t *testing.T, dsn string) {
		hive := &historyHive{epoch: "e1"}
		hive.add("old")
		e := newSetupRoutes(t, dsn, hive)
		refused(t, e.createIn("old", "k0", "nope"), 403, "DELEGATION_DENIED")
		e.enableAll("on", "0")
		hive.add("new")
		refused(t, e.createIn("old", "k0", "nope"), 403, "DELEGATION_DENIED")
		id := createdUUID(t, e.createIn("new", "k1", "first"))
		require.Equal(t, 200, e.archiveIn("new", "a1", id, "k1").Code)

		e.manage("rules/disable", obj{"idempotency_key": "off", "service_principal": "service-flow", "operations": setupGrantOperations})
		require.NoError(t, e.store.Close())
		e = newSetupRoutes(t, dsn, hive)
		id = createdUUID(t, e.createIn("new", "k2", "second"))
		require.Equal(t, 200, e.archiveIn("new", "a2", id, "k2").Code)
		require.Equal(t, 3, strings.Count(e.rest("root", "GET", setupPath+"/grants", "", 200), "SETUP_GRANT_STATE_ACTIVE"))
		hive.add("later")
		refused(t, e.previewIn("later"), 403, "DELEGATION_DENIED")
		refused(t, e.createIn("later", "k3", "third"), 403, "DELEGATION_DENIED")

		e.manage("grants/revoke", obj{"service_principal": "service-flow", "operation": setupGrantOperations[1], "team_id": "new"})
		refused(t, e.createIn("new", "k4", "fourth"), 403, "DELEGATION_DENIED")
		refused(t, e.createIn("new", "k2", "second"), 403, "DELEGATION_DENIED") // a replay is refused as well
		require.Equal(t, 200, e.previewIn("new").Code, "the other grants stay")
		e.enableAll("on-again", "2")
		refused(t, e.createIn("new", "k4", "fourth"), 403, "DELEGATION_DENIED")
		require.JSONEq(t, `{"revoked_count":2}`, e.manage("grants/bulk-revoke", obj{"service_principal": "service-flow", "operations": setupGrantOperations, "all_teams": true}))
		refused(t, e.previewIn("new"), 403, "DELEGATION_DENIED")
		require.False(t, e.exists("third") || e.exists("fourth"))
	})
}

// TestTeamMissingOnGrantRetry: when teams are created between the two reads and
// the team is gone in the second directory, the answer is UNAVAILABLE. The first
// directory, which had the team, issues nothing, and the rule stays on.
func TestTeamMissingOnGrantRetry(t *testing.T) {
	eachSetupDSN(t, func(t *testing.T, dsn string) {
		hive := &historyHive{epoch: "e1"}
		e := newSetupRoutes(t, dsn, hive)
		e.enableAll("on", "0") // no team yet, so that every proof needs a checkpoint
		hive.add("one")
		require.NoError(t, e.dir.Poll(t.Context()))
		first := hive.directory()
		reads := []string{}
		e.provisionEnv.hive.SetHandler(func(w http.ResponseWriter, r *http.Request) {
			reads = append(reads, r.URL.Path)
			switch len(reads) {
			case 1:
				_ = json.NewEncoder(w).Encode(first)
			case 2:
				hive.add("two")
				d := hive.digests()
				_ = json.NewEncoder(w).Encode(obj{"directory_epoch": "e1", "team_creation_watermark": "2", "history_digest": d[0], "team_creation_digest": d[2]})
			default:
				dir := hive.directory()
				dir["teams"] = dir["teams"].([]obj)[1:] // "one" was deleted
				_ = json.NewEncoder(w).Encode(dir)
			}
		})
		refused(t, e.previewIn("one"), 503, "UNAVAILABLE")
		require.Equal(t, []string{"/v1/directory/teams", "/v1/directory/teams/history-checkpoint", "/v1/directory/teams"}, reads)
		require.JSONEq(t, `{}`, e.rest("root", "GET", setupPath+"/grants?include_revoked=true", "", 200))
		require.Equal(t, 3, strings.Count(e.rest("root", "GET", setupPath+"/rules", "", 200), "RULE_STATE_ENABLED"))
	})
}

// TestManualGrantsUnaffectedByAutoSetup: permissions given by hand work before,
// during and after automatic setup grants, next to a revoked one too.
func TestManualGrantsUnaffectedByAutoSetup(t *testing.T) {
	eachSetupDSN(t, func(t *testing.T, dsn string) {
		hive := &historyHive{epoch: "e1"}
		hive.add("old")
		manual := []domain.SetupGrantKey{}
		for _, op := range setupGrantOperations {
			manual = append(manual, domain.SetupGrantKey{ServicePrincipal: "service-flow", Operation: op, TeamID: "old"})
		}
		e := newSetupRoutes(t, dsn, hive, manual...)
		works := func(team, name string) {
			t.Helper()
			id := createdUUID(t, e.createIn(team, "k-"+name, name))
			require.Equal(t, 200, e.archiveIn(team, "a-"+name, id, "k-"+name).Code)
		}
		works("old", "before")
		e.enableAll("on", "0")
		hive.add("new")
		works("old", "enabled")
		works("new", "auto")
		require.NotContains(t, e.rest("root", "GET", setupPath+"/grants", "", 200), `"old"`, "a permission by hand is not listed")
		e.manage("rules/disable", obj{"idempotency_key": "off", "service_principal": "service-flow", "operations": setupGrantOperations})
		works("old", "disabled")
		e.manage("grants/bulk-revoke", obj{"service_principal": "service-flow", "operations": setupGrantOperations, "all_teams": true})
		works("old", "revoked")
		refused(t, e.previewIn("new"), 403, "DELEGATION_DENIED")

		// By hand it can be given back, next to the revoked grant.
		for _, op := range setupGrantOperations {
			manual = append(manual, domain.SetupGrantKey{ServicePrincipal: "service-flow", Operation: op, TeamID: "new"})
		}
		e.setPolicy(setupPolicy(manual...))
		works("new", "by-hand")
		// The permission for every operation and team still works.
		e.setPolicy(provisionPolicy)
		works("new", "delegate")
	})
}

// A call that the person may not make issues no grant, on any route.
func TestSetupGrantNeedsPersonsRights(t *testing.T) {
	eachSetupDSN(t, func(t *testing.T, dsn string) {
		hive := &historyHive{epoch: "e1"}
		e := newSetupRoutes(t, dsn, hive)
		e.enableAll("on", "0")
		hive.add("new")
		hive.add("other")
		create := func(change func(req obj)) *httptest.ResponseRecorder {
			req := obj{"context": e.in("new", executionContext()), "idempotency_key": "k", "expected_audience_digest": "d",
				"channel": obj{"name": "orbit", "project_id": "prj-new", "audience_mode": "CHANNEL_AUDIENCE_MODE_TEAM"}}
			change(req)
			return e.flow(createPath, req)
		}
		refused(t, create(func(r obj) { r["channel"].(obj)["project_id"] = "prj-other" }), 403, "DELEGATION_DENIED")
		refused(t, create(func(r obj) { r["context"].(obj)["actor_subject"] = "uuid-stranger" }), 403, "DELEGATION_DENIED")
		require.NoError(t, e.store.RevokePermission(domain.RoleUser, "create_channel"))
		refused(t, create(func(obj) {}), 403, "DELEGATION_DENIED")
		// A channel that doesn't exist, too.
		refused(t, e.archiveIn("new", "a", "11111111-1111-4111-8111-111111111111", "k"), 403, "DELEGATION_DENIED")
		require.JSONEq(t, `{}`, e.rest("root", "GET", setupPath+"/grants?include_revoked=true", "", 200))
		// With the right, the same call issues one, whatever comes of it later.
		require.NoError(t, e.store.GrantPermission(domain.RoleUser, "create_channel"))
		refused(t, create(func(obj) {}), 409, "CONFIRMATION_REQUIRED")
		require.Contains(t, e.rest("root", "GET", setupPath+"/grants", "", 200), `"operation":"sharkfin:provisioning:channel_create"`)
	})
}

// A caller without any grant is refused before Hive is asked, whatever the team.
func TestSetupGrantFastRefusal(t *testing.T) {
	hive := &historyHive{epoch: "e1"}
	e := newSetupRoutes(t, t.TempDir()+"/sharkfin.db", hive)
	reads := hive.reads
	refused(t, e.previewIn("unknown"), 403, "DELEGATION_DENIED")
	refused(t, e.flow(previewPath, "not even JSON"), 403, "DELEGATION_DENIED")
	refused(t, e.flow(previewPath, obj{"name": "x"}), 400, "INVALID_CONTEXT")
	require.Equal(t, reads, hive.reads)
}

// Only an admin or super admin may look at or change anything. The service itself
// may not.
func TestSetupGrantsAreAdminOnly(t *testing.T) {
	hive := &historyHive{epoch: "e1"}
	e := newSetupRoutes(t, t.TempDir()+"/sharkfin.db", hive)
	for _, who := range []auth.Identity{e.service("service-hive"), e.service("service-flow"), e.identity("person-one")} {
		for _, route := range []string{"GET rules", "GET grants", "POST rules/enable", "POST rules/disable", "POST grants/revoke", "POST grants/bulk-revoke"} {
			method, what, _ := strings.Cut(route, " ")
			req := httptest.NewRequest(method, setupPath+"/"+what, strings.NewReader("{}"))
			rec := httptest.NewRecorder()
			e.mux.ServeHTTP(rec, req.WithContext(auth.ContextWithIdentity(req.Context(), who)))
			require.Equal(t, 403, rec.Code, "%s %s", who.Username, route)
		}
	}
	for _, who := range []auth.Identity{e.service("service-other"), e.identity("root")} {
		for _, what := range []string{"rules", "grants"} {
			req := httptest.NewRequest("GET", setupPath+"/"+what, nil)
			rec := httptest.NewRecorder()
			e.mux.ServeHTTP(rec, req.WithContext(auth.ContextWithIdentity(req.Context(), who)))
			require.Equal(t, 200, rec.Code, "%s %s: %s", who.Username, what, rec.Body)
		}
	}
}

func TestListSetupGrantsPages(t *testing.T) {
	eachSetupDSN(t, func(t *testing.T, dsn string) {
		hive := &historyHive{epoch: "e1"}
		e := newSetupRoutes(t, dsn, hive)
		e.enableAll("on", "0")
		for _, team := range []string{"b", "a", "C"} {
			hive.add(team)
			require.Equal(t, 200, e.previewIn(team).Code)
		}
		var got []string
		token := ""
		for range 3 {
			var page struct {
				Grants []struct {
					TeamID string `json:"team_id"`
				} `json:"grants"`
				Next string `json:"next_page_token"`
			}
			raw := e.rest("root", "GET", setupPath+"/grants?limit=2&page_token="+token, "", 200)
			require.NoError(t, json.Unmarshal([]byte(raw), &page))
			for _, g := range page.Grants {
				got = append(got, g.TeamID)
			}
			if token = page.Next; token == "" {
				break
			}
		}
		require.Equal(t, []string{"C", "a", "b"}, got)
		e.rest("root", "GET", setupPath+"/grants?page_token=x", "", 400)
		require.Contains(t, e.rest("root", "GET", setupPath+"/grants?team_id=a", "", 200), `"team_id":"a"`)
	})
}
