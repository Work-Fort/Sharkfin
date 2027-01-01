// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/charmbracelet/log"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite/sqlitetest"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

type cwIdentity struct {
	Username     string   `json:"username"`
	Type         string   `json:"type"`
	External     bool     `json:"external"`
	Deactivated  bool     `json:"deactivated"`
	Online       bool     `json:"online"`
	HoldTarget   string   `json:"hold_target"`
	Capabilities []string `json:"capabilities"`
	HiddenFrom   []string `json:"hidden_from"`
}

type cwChannel struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Public   bool     `json:"public"`
	Members  []string `json:"members"`
	Denied   []string `json:"denied"`
	Archived bool     `json:"archived"`
}

type cwState struct {
	Identities map[string]*cwIdentity `json:"identities"`
	Channels   map[string]*cwChannel  `json:"channels"`
	Policy     struct {
		Active      bool     `json:"active"`
		Callers     []string `json:"callers"`
		Targets     []string `json:"targets"`
		Subscribers []string `json:"subscribers"`
	} `json:"policy"`
}

type cwOptIn struct {
	Channel   string    `json:"channel"`
	Identity  string    `json:"identity"`
	CreatedAt time.Time `json:"created_at"`
}

type cwAudit struct {
	Actor    string `json:"actor"`
	Channel  string `json:"channel"`
	Identity string `json:"identity"`
	On       bool   `json:"on"`
}

type cwPost struct {
	MessageID string `json:"message_id"`
	Channel   string `json:"channel"`
	From      string `json:"from"`
	FromType  string `json:"from_type"`
	Body      string `json:"body"`
	Direct    []struct {
		Target string `json:"target"`
		Handle string `json:"handle"`
	} `json:"direct"`
}

type cwEvent struct {
	Event          string `json:"event"`
	TargetID       string `json:"target_id"`
	ResolvedHandle string `json:"resolved_handle"`
}

type cwVectors struct {
	CacheControl      string          `json:"cache_control"`
	CheckCacheControl string          `json:"check_cache_control"`
	Now               time.Time       `json:"now"`
	State             json.RawMessage `json:"state"`
	Posts             []struct {
		ID     string          `json:"id"`
		Change json.RawMessage `json:"change"`
		OptIns []cwOptIn       `json:"opt_ins"`
		Post   cwPost          `json:"post"`
		Events []cwEvent       `json:"events"`
	} `json:"posts"`
	Scenarios []struct {
		ID     string    `json:"id"`
		OptIns []cwOptIn `json:"opt_ins"`
		Steps  []struct {
			Change    json.RawMessage `json:"change"`
			Caller    string          `json:"caller"`
			Method    string          `json:"method"`
			Path      string          `json:"path"`
			UseCursor bool            `json:"use_cursor"`
			Status    int             `json:"status"`
			Body      json.RawMessage `json:"body"`
			More      bool            `json:"more"`
			Audit     *cwAudit        `json:"audit"`
		} `json:"steps"`
	} `json:"opt_in_scenarios"`
	CheckTarget []struct {
		ID     string        `json:"id"`
		OptIns []cwOptIn     `json:"opt_ins"`
		Steps  []cwCheckStep `json:"steps"`
	} `json:"check_target"`
}

func loadChannelWakeVectors(t *testing.T) *cwVectors {
	t.Helper()
	dir, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/Work-Fort/Proto").Output()
	require.NoError(t, err)
	raw, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(dir)), "contract-tests", "sharkfin_channel_wake_v1.json"))
	require.NoError(t, err)
	copied, err := os.ReadFile("../../client/ts/test/fixtures/sharkfin_channel_wake_v1.json")
	require.NoError(t, err)
	require.True(t, bytes.Equal(raw, copied), "copy the vectors of the Proto version in go.mod to client/ts/test/fixtures")
	v := &cwVectors{}
	require.NoError(t, json.Unmarshal(raw, v))
	require.NotEmpty(t, v.Posts)
	require.NotEmpty(t, v.Scenarios)
	require.NotEmpty(t, v.CheckTarget)
	return v
}

// cwEnv is a server in the state of the vectors, with their IDs.
type cwEnv struct {
	t     *testing.T
	path  string
	store domain.Store
	db    *sql.DB
	hub   *Hub
	rest  *RESTHandler
	rel   *policy.Reloader
	mux   *http.ServeMux
	state cwState
	// offline undoes TrackWatcher, by identity.
	offline map[string]func()
}

func newCWEnv(t *testing.T, v *cwVectors, optIns []cwOptIn) *cwEnv {
	t.Helper()
	e := &cwEnv{t: t, path: filepath.Join(t.TempDir(), "s.db")}
	e.start()
	t.Cleanup(e.stop)
	store := e.store
	require.NoError(t, json.Unmarshal(v.State, &e.state))
	for id, i := range e.state.Identities {
		stored, err := store.UpsertIdentity("sub-"+id, i.Username, i.Username, i.Type, "user")
		require.NoError(t, err)
		e.exec("UPDATE identities SET id = ? WHERE id = ?", id, stored.ID)
	}
	for id, ch := range e.state.Channels {
		num, err := store.CreateChannel(ch.Name, ch.Public, nil, ch.Type)
		require.NoError(t, err)
		e.exec("UPDATE channels SET uuid = ? WHERE id = ?", id, num)
	}
	// Whoever isn't hidden from alice shares this channel with her.
	_, err := store.CreateChannel("mates", false, nil, "channel")
	require.NoError(t, err)
	for _, o := range optIns {
		_, _, err := store.SetChannelWake(e.channel(o.Channel).ID, o.Identity, o.CreatedAt)
		require.NoError(t, err)
	}
	e.apply(nil)
	return e
}

// start runs a server on the stored state.
func (e *cwEnv) start() {
	e.t.Helper()
	open := sqlitetest.OpenAt
	if _, err := os.Stat(e.path); err == nil {
		open = func(path string) (domain.BackupStore, error) { return sqlite.Open(path) } // a restart
	}
	store, err := open(e.path)
	require.NoError(e.t, err)
	db, err := sql.Open("sqlite", e.path+"?_pragma=busy_timeout(5000)")
	require.NoError(e.t, err)
	bus := domain.NewEventBus()
	e.store, e.db, e.hub, e.rel = store, db, NewHub(bus), policy.NewDynamicReloader(nil, nil)
	e.mux, e.offline = http.NewServeMux(), map[string]func(){}
	e.hub.SetPolicy(e.rel)
	e.rest = NewRESTHandler(store, e.hub, bus)
	e.rest.SetPolicy(e.rel)
	e.rest.SetPresence(NewPresenceHandler(20 * time.Second))
	e.mux.HandleFunc("GET /api/v1/me/wake-channels", e.rest.handleListWakeChannels)
	e.mux.HandleFunc("PUT /api/v1/me/wake-channels/{channel}", e.rest.handleSetWakeChannel)
	e.mux.HandleFunc("DELETE /api/v1/me/wake-channels/{channel}", e.rest.handleRemoveWakeChannel)
	e.mux.HandleFunc("GET /api/v1/channels/{channel}/wake-agents", e.rest.handleListWakeAgents)
	e.mux.HandleFunc("PUT /api/v1/channels/{channel}/wake-agents/{username}", e.rest.handleSetWakeAgent)
	e.mux.HandleFunc("DELETE /api/v1/channels/{channel}/wake-agents/{username}", e.rest.handleRemoveWakeAgent)
	e.mux.Handle("POST /api/v1/wake/check-target", withCacheControl("no-store", http.HandlerFunc(e.rest.handleCheckWakeTarget)))
}

func (e *cwEnv) stop() {
	e.db.Close()
	e.store.Close()
}

func (e *cwEnv) exec(q string, args ...any) {
	e.t.Helper()
	_, err := e.db.Exec(q, args...)
	require.NoError(e.t, err, q)
}

func (e *cwEnv) channel(ref string) *domain.Channel {
	e.t.Helper()
	ch, err := e.store.GetChannelByRef(ref)
	require.NoError(e.t, err)
	return ch
}

func subs(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, "sub-"+id)
	}
	return out
}

// apply merges change into the state and writes the state to the server.
func (e *cwEnv) apply(change json.RawMessage) {
	t := e.t
	t.Helper()
	if change != nil {
		var c struct {
			Identities map[string]json.RawMessage `json:"identities"`
			Channels   map[string]json.RawMessage `json:"channels"`
			Policy     json.RawMessage            `json:"policy"`
		}
		require.NoError(t, json.Unmarshal(change, &c))
		for id, raw := range c.Identities {
			if e.state.Identities[id] == nil {
				i := &cwIdentity{}
				require.NoError(t, json.Unmarshal(raw, i))
				stored, err := e.store.UpsertIdentity("sub-"+id, i.Username+"-new", i.Username, i.Type, "user")
				require.NoError(t, err)
				e.exec("UPDATE identities SET id = ? WHERE id = ?", id, stored.ID)
				e.state.Identities[id] = i
				continue
			}
			require.NoError(t, json.Unmarshal(raw, e.state.Identities[id]))
		}
		for id, raw := range c.Channels {
			require.NoError(t, json.Unmarshal(raw, e.state.Channels[id]))
		}
		if c.Policy != nil {
			require.NoError(t, json.Unmarshal(c.Policy, &e.state.Policy))
		}
	}
	// Names can move from one identity to another.
	for id := range e.state.Identities {
		e.exec("UPDATE identities SET username = ? WHERE id = ?", "tmp-"+id, id)
	}
	e.exec("DELETE FROM channel_members")
	var operators, everyone []string
	mates := e.channel("mates").ID
	for id, i := range e.state.Identities {
		everyone = append(everyone, id)
		var gone, meta any
		if i.Deactivated {
			gone = time.Now().UTC()
		}
		if i.HoldTarget != "" {
			meta = fmt.Sprintf(`{"hold_target":%q}`, i.HoldTarget)
		}
		role := domain.RoleForIdentityType(i.Type)
		if len(i.Capabilities) > 0 {
			operators = append(operators, id)
		}
		e.exec("UPDATE identities SET username = ?, type = ?, external = ?, deactivated_at = ?, metadata = ?, role = ? WHERE id = ?",
			i.Username, i.Type, i.External, gone, meta, role, id)
		if len(i.HiddenFrom) == 0 {
			require.NoError(t, e.store.AddChannelMember(mates, id))
		}
		if undo := e.offline[id]; undo != nil {
			undo()
			delete(e.offline, id)
		}
		if i.Online {
			e.offline[id] = e.hub.TrackWatcher(i.Username)
		}
	}
	rules := []map[string]any{{"channel": "mates", "read": subs(everyone)}}
	for id, ch := range e.state.Channels {
		stored := e.channel(id)
		var archived any
		if ch.Archived {
			archived = time.Now().UTC()
		}
		e.exec("UPDATE channels SET archived_at = ?, name = ?, public = ? WHERE id = ?", archived, ch.Name, ch.Public, stored.ID)
		for _, m := range ch.Members {
			require.NoError(t, e.store.AddChannelMember(stored.ID, m))
		}
		if ch.Type != "dm" {
			readers := slices.DeleteFunc(slices.Clone(everyone), func(id string) bool { return slices.Contains(ch.Denied, id) })
			rules = append(rules, map[string]any{"channel": id, "read": subs(readers)})
		}
	}
	if !e.state.Policy.Active {
		e.rel.SetPolicy(nil, nil)
		return
	}
	// The operators of the vectors may be unable to read a channel, which no admin
	// is. So they get manage_roles from a database role, while the policy's rules
	// aren't active: these groups choose between the roles agent and user.
	require.NoError(e.t, e.store.GrantPermission(domain.RoleAgent, "manage_roles"))
	others := slices.DeleteFunc(slices.Clone(everyone), func(id string) bool { return slices.Contains(operators, id) })
	raw, err := json.Marshal(map[string]any{
		"groups":          map[string]any{"agent-operations": subs(operators), "human": subs(others)},
		"public_channels": map[string]any{"read": subs(everyone)},
		"directory":       map[string]any{"read": []string{"sub-nobody"}},
		"channels":        rules,
		"wake":            map[string]any{"callers": subs(e.state.Policy.Callers), "targets": subs(e.state.Policy.Targets), "subscribers": subs(e.state.Policy.Subscribers)},
	})
	require.NoError(t, err)
	pol, err := policy.Parse(raw)
	require.NoError(t, err)
	e.rel.SetPolicy(pol, raw)
}

func (e *cwEnv) call(caller, method, target, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	if i := e.state.Identities[caller]; i != nil {
		r = r.WithContext(auth.ContextWithIdentity(r.Context(), auth.Identity{
			ID: "sub-" + caller, Username: i.Username, DisplayName: i.Username, Type: i.Type, External: i.External,
		}))
	}
	w := httptest.NewRecorder()
	e.mux.ServeHTTP(w, r)
	return w
}

// post stores a post and returns it with what it wakes.
func (e *cwEnv) post(p cwPost, at time.Time) domain.MessageEvent {
	t := e.t
	t.Helper()
	ch := e.channel(p.Channel)
	from, author := "nobody", "id-alice"
	if i := e.state.Identities[p.From]; i != nil {
		from, author = i.Username, p.From
	}
	id, seq, err := e.store.SendMessage(ch.ID, author, p.Body, nil, nil, nil)
	require.NoError(t, err)
	msg := domain.MessageEvent{
		ChannelUUID: ch.UUID, ChannelName: ch.Name, ChannelType: ch.Type, ChannelAccess: ch.Access(),
		From: from, FromType: p.FromType, FromSubject: "sub-" + p.From, Body: p.Body, MessageID: id, MessageSeq: seq,
		SentAt: at, MentionsExplicit: true,
	}
	for _, d := range p.Direct {
		name := e.state.Identities[d.Target].Username
		if d.Handle != "" {
			_, err := e.store.CreateMentionGroupWithMode(d.Handle, d.Target, domain.MentionGroupModeExclusive)
			require.NoError(t, err)
			_, _, err = e.store.ClaimHandle(d.Handle, d.Target)
			require.NoError(t, err)
			name = d.Handle
		}
		msg.Mentions = append(msg.Mentions, name)
		msg.MentionIdentityIDs = append(msg.MentionIdentityIDs, d.Target)
	}
	msg.ChannelWakes = e.rest.channelWakesFor(ch.ID, p.FromType, msg)
	return msg
}

func TestChannelWakeVectors_Posts(t *testing.T) {
	v := loadChannelWakeVectors(t)
	for _, c := range v.Posts {
		t.Run(c.ID, func(t *testing.T) {
			t.Parallel()
			e := newCWEnv(t, v, c.OptIns)
			e.apply(c.Change)
			msg := e.post(c.Post, v.Now)
			ch := e.channel(c.Post.Channel)
			got := e.rest.wakeEventsFor(e.rel.Current(), msg)
			slices.SortFunc(got, func(a, b WakeEvent) int { return strings.Compare(a.TargetID, b.TargetID) })
			require.Len(t, got, len(c.Events))
			for i, want := range c.Events {
				ev := got[i]
				require.Equal(t, want.Event, ev.Event)
				require.Equal(t, want.TargetID, ev.TargetID)
				require.Equal(t, want.ResolvedHandle, ev.ResolvedHandle)
				require.Equal(t, e.state.Identities[want.TargetID].Username, ev.Target)
				if ev.Event != wakeEventOfflineChannelMessage {
					require.Equal(t, c.Post.Body, ev.Body)
					continue
				}
				require.Equal(t, WakeEvent{
					Event: ev.Event, Target: ev.Target, TargetID: ev.TargetID, TargetType: "agent", From: msg.From, FromType: "user",
					Channel: ch.Name, ChannelUUID: ch.UUID, ChannelType: "channel", Seq: msg.MessageSeq, MessageID: msg.MessageID, SentAt: ev.SentAt,
				}, ev)
				recorded, err := e.store.HasChannelWakeDelivery(msg.MessageID, ev.TargetID)
				require.NoError(t, err)
				require.True(t, recorded)
			}
		})
	}
}

func TestChannelWakeVectors_OptIns(t *testing.T) {
	v := loadChannelWakeVectors(t)
	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)
	for _, c := range v.Scenarios {
		t.Run(c.ID, func(t *testing.T) {
			e := newCWEnv(t, v, c.OptIns)
			cursor := ""
			refusals := map[string]string{}
			for n, step := range c.Steps {
				where := fmt.Sprintf("step %d: %s %s as %s", n+1, step.Method, step.Path, step.Caller)
				e.apply(step.Change)
				target := step.Path
				if step.UseCursor {
					sep := "?"
					if strings.Contains(target, "?") {
						sep = "&"
					}
					target += sep + "cursor=" + url.QueryEscape(cursor)
				}
				logs.Reset()
				w := e.call(step.Caller, step.Method, target, "")
				require.Equal(t, step.Status, w.Code, "%s: %s", where, w.Body)
				audits := strings.Count(logs.String(), "audit: channel wake")
				if step.Audit == nil {
					require.Zero(t, audits, where)
				} else {
					require.Equal(t, 1, audits, where)
					for _, want := range []string{"actor=" + step.Audit.Actor, "channel=" + step.Audit.Channel, "identity=" + step.Audit.Identity, fmt.Sprintf("on=%v", step.Audit.On)} {
						require.Contains(t, logs.String(), want, where)
					}
				}
				if step.Status != http.StatusUnauthorized {
					require.Equal(t, v.CacheControl, w.Header().Get("Cache-Control"), where)
				}
				if step.Status == http.StatusNotFound {
					kind := "channel"
					if strings.Contains(w.Body.String(), "user") {
						kind = "user"
					}
					if refusals[kind] == "" {
						refusals[kind] = w.Body.String()
					}
					require.Equal(t, refusals[kind], w.Body.String(), where)
				}
				if step.Body == nil {
					if step.Status == http.StatusNoContent {
						require.Empty(t, w.Body.String(), where)
					}
					continue
				}
				got, want := cwMessages(step.Method, step.Path)
				require.NoError(t, wire.Unmarshal(w.Body.Bytes(), got), where)
				require.NoError(t, wire.Unmarshal(step.Body, want), where)
				next := ""
				switch m := got.(type) {
				case *sharkfinv1.ListWakeChannelsResponse:
					next, m.NextCursor = m.NextCursor, ""
					for _, ch := range m.Channels {
						ch.CreatedAt = v.clock(ch.CreatedAt)
					}
				case *sharkfinv1.ListWakeAgentsResponse:
					next, m.NextCursor = m.NextCursor, ""
					for _, a := range m.Agents {
						a.CreatedAt = v.clock(a.CreatedAt)
					}
				case *sharkfinv1.WakeChannel:
					m.CreatedAt = v.clock(m.CreatedAt)
				case *sharkfinv1.WakeAgent:
					m.CreatedAt = v.clock(m.CreatedAt)
				}
				require.Equal(t, step.More, next != "", where)
				if next != "" {
					cursor = next
				}
				require.True(t, proto.Equal(want, got), "%s:\n got %s\nwant %s", where, w.Body, step.Body)
			}
		})
	}
}

// clock turns the time of an opt-in made during the test into the vectors' now.
func (v *cwVectors) clock(at *timestamppb.Timestamp) *timestamppb.Timestamp {
	if d := time.Since(at.AsTime()); d >= 0 && d < time.Minute {
		return timestamppb.New(v.Now)
	}
	return at
}

func cwMessages(method, path string) (got, want proto.Message) {
	path, _, _ = strings.Cut(path, "?")
	self := strings.HasPrefix(path, "/api/v1/me/")
	switch {
	case self && method == http.MethodGet:
		return &sharkfinv1.ListWakeChannelsResponse{}, &sharkfinv1.ListWakeChannelsResponse{}
	case self:
		return &sharkfinv1.WakeChannel{}, &sharkfinv1.WakeChannel{}
	case method == http.MethodGet:
		return &sharkfinv1.ListWakeAgentsResponse{}, &sharkfinv1.ListWakeAgentsResponse{}
	}
	return &sharkfinv1.WakeAgent{}, &sharkfinv1.WakeAgent{}
}
