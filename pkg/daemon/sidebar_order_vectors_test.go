// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

type soChannel struct {
	Type        string   `json:"type"`
	Name        string   `json:"name"`
	DisplayName string   `json:"display_name"`
	Parent      string   `json:"parent"`
	Public      bool     `json:"public"`
	Members     []string `json:"members"`
	Denied      []string `json:"denied"`
	Archived    bool     `json:"archived"`
	Unread      int      `json:"unread"`
	Mentions    int      `json:"mentions"`
}

type soVectors struct {
	CacheControl string `json:"cache_control"`
	Requests     []struct {
		ID   string          `json:"id"`
		Body json.RawMessage `json:"body"`
	} `json:"requests"`
	InvalidRequests []struct {
		ID   string          `json:"id"`
		Body json.RawMessage `json:"body"`
	} `json:"invalid_requests"`
	State          json.RawMessage `json:"state"`
	RefusedParents struct {
		Status  int    `json:"status"`
		Caller  string `json:"caller"`
		Parents []struct {
			Why    string `json:"why"`
			Parent string `json:"parent"`
		} `json:"parents"`
	} `json:"refused_parents"`
	RefusedChildren struct {
		Status   int    `json:"status"`
		Caller   string `json:"caller"`
		Parent   string `json:"parent"`
		Children []struct {
			Why   string `json:"why"`
			Child string `json:"child"`
		} `json:"children"`
	} `json:"refused_children"`
	Scenarios []struct {
		ID    string `json:"id"`
		Steps []struct {
			Change map[string]json.RawMessage `json:"change"`
			Caller string                     `json:"caller"`
			Put    *struct {
				Parent string          `json:"parent"`
				Body   json.RawMessage `json:"body"`
			} `json:"put"`
			Status  int             `json:"status"`
			Order   json.RawMessage `json:"order"`
			Parents json.RawMessage `json:"parents"`
		} `json:"steps"`
	} `json:"scenarios"`
}

func loadSidebarVectors(t *testing.T) *soVectors {
	t.Helper()
	dir, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/Work-Fort/Proto").Output()
	require.NoError(t, err)
	raw, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(dir)), "contract-tests", "sharkfin_sidebar_order.json"))
	require.NoError(t, err)
	copied, err := os.ReadFile("../../client/ts/test/fixtures/sharkfin_sidebar_order.json")
	require.NoError(t, err)
	require.True(t, bytes.Equal(raw, copied), "copy the vectors of the Proto version in go.mod to client/ts/test/fixtures")
	v := &soVectors{}
	require.NoError(t, json.Unmarshal(raw, v))
	require.NotEmpty(t, v.Requests)
	require.NotEmpty(t, v.InvalidRequests)
	require.NotEmpty(t, v.RefusedParents.Parents)
	require.NotEmpty(t, v.RefusedChildren.Children)
	require.NotEmpty(t, v.Scenarios)
	return v
}

// soEnv is a server in the state of the vectors, with their channel UUIDs.
type soEnv struct {
	t        *testing.T
	store    domain.Store
	db       *sql.DB
	postgres bool
	rel      *policy.Reloader
	mux      *http.ServeMux
	users    map[string]string
	channels map[string]*soChannel
	ids      map[string]int64
}

// sidebarBackends runs a test on SQLite and, when SHARKFIN_DB names one, on
// Postgres. open starts another server on a new database.
func sidebarBackends(t *testing.T, run func(t *testing.T, open func(t *testing.T) *soEnv)) {
	v := loadSidebarVectors(t)
	start := func(t *testing.T, driver, dsn, dbDSN string) *soEnv {
		t.Helper()
		store, err := infra.Open(dsn)
		require.NoError(t, err)
		db, err := sql.Open(driver, dbDSN)
		require.NoError(t, err)
		t.Cleanup(func() { db.Close(); store.Close() })
		e := &soEnv{
			t: t, store: store, db: db, postgres: driver == "pgx", rel: policy.NewDynamicReloader(nil, nil), mux: http.NewServeMux(),
			users: map[string]string{}, channels: map[string]*soChannel{}, ids: map[string]int64{},
		}
		rest := NewRESTHandler(store, NewHub(nil), nil)
		rest.SetPolicy(e.rel)
		e.mux.HandleFunc("GET /api/v1/channels", rest.handleListChannels)
		e.mux.HandleFunc("GET /api/v1/me/sidebar-order", rest.handleGetSidebarOrder)
		e.mux.HandleFunc("PUT /api/v1/me/sidebar-order/{parent_channel_id}", rest.handleSetSidebarOrder)
		for _, name := range []string{"ana", "bo"} {
			i, err := store.UpsertIdentity("sub-"+name, name, name, "user", "user")
			require.NoError(t, err)
			require.NoError(t, store.SetUserRole(name, "user"))
			e.users[name] = i.ID
		}
		var state map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(v.State, &state))
		e.apply(state)
		return e
	}
	t.Run("sqlite", func(t *testing.T) {
		run(t, func(t *testing.T) *soEnv {
			path := filepath.Join(t.TempDir(), "s.db")
			return start(t, "sqlite", path, path+"?_pragma=busy_timeout(5000)")
		})
	})
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("SHARKFIN_DB")
		if !strings.HasPrefix(dsn, "postgres") {
			t.Skip("SHARKFIN_DB is not a Postgres DSN")
		}
		run(t, func(t *testing.T) *soEnv {
			schema := postgresSchema(t, dsn)
			return start(t, "pgx", schema, schema)
		})
	})
}

func (e *soEnv) exec(q string, args ...any) {
	e.t.Helper()
	if e.postgres {
		for i := range args {
			q = strings.Replace(q, "?", "$"+strconv.Itoa(i+1), 1)
		}
	}
	_, err := e.db.Exec(q, args...)
	require.NoError(e.t, err, q)
}

// apply merges change into the channels and writes them all to the server.
func (e *soEnv) apply(change map[string]json.RawMessage) {
	t := e.t
	t.Helper()
	for uuid, raw := range change {
		if e.channels[uuid] == nil {
			ch := &soChannel{}
			require.NoError(t, json.Unmarshal(raw, ch))
			var id int64
			if seeded, err := e.store.GetChannelByName(ch.Name); err == nil {
				id = seeded.ID // general
			} else {
				id, err = e.store.CreateChannel(ch.Name, ch.Public, nil, ch.Type)
				require.NoError(t, err)
			}
			e.exec("UPDATE channels SET uuid = ? WHERE id = ?", uuid, id)
			e.channels[uuid], e.ids[uuid] = ch, id
			continue
		}
		require.NoError(t, json.Unmarshal(raw, e.channels[uuid]))
	}
	rules := []map[string]any{}
	for uuid, ch := range e.channels {
		id := e.ids[uuid]
		var parent, archived any
		if ch.Parent != "" {
			parent = e.ids[ch.Parent]
		}
		if ch.Archived {
			archived = time.Now().UTC()
		}
		e.exec("UPDATE channels SET name = ?, display_name = ?, parent_id = ?, public = ?, archived_at = ? WHERE id = ?",
			ch.Name, ch.DisplayName, parent, ch.Public, archived, id)
		e.exec("DELETE FROM channel_members WHERE channel_id = ?", id)
		for _, m := range ch.Members {
			require.NoError(t, e.store.AddChannelMember(id, e.users[m]))
		}
		for i := range ch.Unread + ch.Mentions {
			var mentions []string
			if i < ch.Mentions {
				mentions = []string{e.users["ana"]}
			}
			_, _, err := e.store.SendMessage(id, e.users["bo"], "hello", nil, mentions, nil)
			require.NoError(t, err)
		}
		if ch.Type != "dm" {
			readers := []string{}
			for name := range e.users {
				if !strings.Contains(strings.Join(ch.Denied, ","), name) {
					readers = append(readers, "sub-"+name)
				}
			}
			rules = append(rules, map[string]any{"channel": uuid, "read": readers})
		}
	}
	raw, err := json.Marshal(map[string]any{"channels": rules})
	require.NoError(t, err)
	pol, err := policy.Parse(raw)
	require.NoError(t, err)
	e.rel.SetPolicy(pol, raw)
}

func (e *soEnv) call(caller, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if caller != "" {
		r = r.WithContext(auth.ContextWithIdentity(r.Context(), auth.Identity{ID: "sub-" + caller, Username: caller, DisplayName: caller, Type: "user"}))
	}
	w := httptest.NewRecorder()
	e.mux.ServeHTTP(w, r)
	return w
}

func (e *soEnv) get(caller string) string {
	e.t.Helper()
	w := e.call(caller, http.MethodGet, "/api/v1/me/sidebar-order", "")
	require.Equal(e.t, http.StatusOK, w.Code, w.Body)
	return w.Body.String()
}

func (e *soEnv) put(caller, parent, body string) *httptest.ResponseRecorder {
	return e.call(caller, http.MethodPut, "/api/v1/me/sidebar-order/"+parent, body)
}

func TestSidebarOrderVectors_Scenarios(t *testing.T) {
	v := loadSidebarVectors(t)
	sidebarBackends(t, func(t *testing.T, open func(t *testing.T) *soEnv) {
		for _, c := range v.Scenarios {
			t.Run(c.ID, func(t *testing.T) {
				t.Parallel()
				e := open(t)
				for n, step := range c.Steps {
					where := fmt.Sprintf("step %d", n+1)
					if step.Change != nil {
						e.apply(step.Change)
					}
					var w *httptest.ResponseRecorder
					want := string(step.Order)
					if step.Put != nil {
						w = e.put(step.Caller, step.Put.Parent, string(step.Put.Body))
					} else {
						w = e.call(step.Caller, http.MethodGet, "/api/v1/me/sidebar-order", "")
						want = `{"parents":` + string(step.Parents) + `}`
					}
					require.Equal(t, step.Status, w.Code, "%s: %s", where, w.Body)
					require.Equal(t, v.CacheControl, w.Header().Get("Cache-Control"), where)
					if step.Status == http.StatusOK {
						require.JSONEq(t, want, w.Body.String(), where)
					}
				}
			})
		}
	})
}

// TestSidebarOrderVectors_Refusals checks that all refusals of a group are the
// same answer, so that none tells whether a channel exists.
func TestSidebarOrderVectors_Refusals(t *testing.T) {
	v := loadSidebarVectors(t)
	sidebarBackends(t, func(t *testing.T, open func(t *testing.T) *soEnv) {
		e := open(t)
		before := e.get("ana")
		same := func(group string, status int, first **httptest.ResponseRecorder, w *httptest.ResponseRecorder) {
			t.Helper()
			require.Equal(t, status, w.Code, "%s: %s", group, w.Body)
			require.Equal(t, v.CacheControl, w.Header().Get("Cache-Control"))
			if *first == nil {
				*first = w
			}
			require.Equal(t, (*first).Body.String(), w.Body.String(), group)
			require.Equal(t, (*first).Header(), w.Header(), group)
			require.Equal(t, before, e.get("ana"), group)
		}
		var parent, child *httptest.ResponseRecorder
		for _, c := range v.RefusedParents.Parents {
			same(c.Why, v.RefusedParents.Status, &parent, e.put(v.RefusedParents.Caller, c.Parent, `{"expected_revision":"0"}`))
		}
		for _, c := range v.RefusedChildren.Children {
			body := fmt.Sprintf(`{"expected_revision":"0","child_channel_uuids":[%q]}`, c.Child)
			same(c.Why, v.RefusedChildren.Status, &child, e.put(v.RefusedChildren.Caller, v.RefusedChildren.Parent, body))
		}
		for _, c := range v.InvalidRequests {
			// Before anything else: the parent doesn't matter.
			for _, parent := range []string{v.RefusedChildren.Parent, v.RefusedParents.Parents[0].Parent} {
				w := e.put("ana", parent, string(c.Body))
				require.Equal(t, http.StatusBadRequest, w.Code, "%s: %s", c.ID, w.Body)
			}
		}
		require.Equal(t, before, e.get("ana"))
		require.Equal(t, http.StatusUnauthorized, e.call("", http.MethodGet, "/api/v1/me/sidebar-order", "").Code)
		require.Equal(t, http.StatusUnauthorized, e.put("", v.RefusedChildren.Parent, `{"expected_revision":"0"}`).Code)
	})
}

// TestSidebarOrder_OneWriterWins sends the same change several times at once.
func TestSidebarOrder_OneWriterWins(t *testing.T) {
	v := loadSidebarVectors(t)
	sidebarBackends(t, func(t *testing.T, open func(t *testing.T) *soEnv) {
		e := open(t)
		codes := make([]int, 6)
		var wg sync.WaitGroup
		for i := range codes {
			wg.Go(func() { codes[i] = e.put("ana", v.RefusedChildren.Parent, string(v.Requests[0].Body)).Code })
		}
		wg.Wait()
		count := map[int]int{}
		for _, code := range codes {
			count[code]++
		}
		require.Equal(t, map[int]int{http.StatusOK: 1, http.StatusConflict: len(codes) - 1}, count)
	})
}

// TestSidebarOrder_WithoutChannelList has no visible channels, like the list of
// channels for such a caller.
func TestSidebarOrder_WithoutChannelList(t *testing.T) {
	v := loadSidebarVectors(t)
	sidebarBackends(t, func(t *testing.T, open func(t *testing.T) *soEnv) {
		e := open(t)
		require.NoError(t, e.store.RevokePermission("user", "channel_list"))
		require.Equal(t, http.StatusForbidden, e.call("ana", http.MethodGet, "/api/v1/channels", "").Code)
		require.JSONEq(t, `{}`, e.get("ana"))
		require.Equal(t, http.StatusNotFound, e.put("ana", v.RefusedChildren.Parent, `{"expected_revision":"0"}`).Code)
	})
}
