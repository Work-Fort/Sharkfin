// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite/sqlitetest"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// The contract's vectors, testdata/sharkfin_decisions.json, are a copy of
// contract-tests/sharkfin_decisions.json of the Proto release in go.mod.
type decisionPatch struct {
	Identities map[string]json.RawMessage `json:"identities"`
	Channels   map[string]json.RawMessage `json:"channels"`
	Cards      map[string]json.RawMessage `json:"cards"`
}

type decisionRead struct {
	Caller    string   `json:"caller"`
	Scope     string   `json:"scope"`
	IDs       []string `json:"ids"`
	OpenCount int32    `json:"open_count"`
}

type decisionVectors struct {
	Requests []struct {
		ID, Query, Scope, Order string
		Limit                   int
	}
	InvalidRequests []struct{ ID, Query string } `json:"invalid_requests"`
	Cursors         []struct {
		ID       string
		IssuedTo *struct {
			Caller, Scope, Order string
			Legacy               bool
		} `json:"issued_to"`
		Cursor string
		Caller string
		Scope  string
		Order  string
		Status int
	}
	State decisionPatch
	Lists []struct {
		ID, Caller, Scope, Order string
		Limit                    int
		OpenCount                int32 `json:"open_count"`
		Pages                    []struct {
			IDs          []string
			Limit        *int
			ChangeBefore *decisionPatch `json:"change_before"`
			OpenCount    *int32         `json:"open_count"`
		}
	}
	Bindings []struct {
		ID         string
		For        []string
		Targets    []string
		Untargeted bool
	}
	Changes []struct {
		ID       string
		Change   decisionPatch
		Affected []string
		After    []decisionRead
	}
	Withdrawals []struct {
		ID           string
		ChangeBefore decisionPatch `json:"change_before"`
		ChangeDuring decisionPatch `json:"change_during"`
		Caller, Card string
		Status       int
		Responses    []string
		SentBefore   bool `json:"sent_before"`
		SentAfter    bool `json:"sent_after"`
	}
}

type decisionIdentity struct{ Username, Type string }

type decisionChannel struct {
	Name        string
	DisplayName string `json:"display_name"`
	Type        string
	Public      bool
	Members     []string
	Denied      []string
	ReadOnly    []string `json:"read_only"`
	Archived    bool
}

type decisionCard struct {
	Channel   string
	SentAt    string `json:"sent_at"`
	Sender    string
	Kind      string
	For       []string
	Responses []string
	Unticked  int
	ReadBy    []string `json:"read_by"`
}

// decisionsFixture has the contract's state in a store, with the IDs of the
// contract for what the store numbered itself.
type decisionsFixture struct {
	t        *testing.T
	store    domain.Store
	db       *sql.DB
	hub      *Hub
	rest     *RESTHandler
	rel      *policy.Reloader
	idents   map[string]*decisionIdentity
	stored   map[string]string
	channels map[string]*decisionChannel
	chIDs    map[string]int64
	cards    map[string]*decisionCard
	msgIDs   map[string]int64
}

func loadDecisionVectors(t *testing.T) decisionVectors {
	t.Helper()
	raw, err := os.ReadFile("testdata/sharkfin_decisions.json")
	require.NoError(t, err)
	var v decisionVectors
	require.NoError(t, json.Unmarshal(raw, &v))
	require.NotEmpty(t, v.Lists)
	require.NotEmpty(t, v.Changes)
	require.NotEmpty(t, v.Bindings)
	require.NotEmpty(t, v.Withdrawals)
	require.NotEmpty(t, v.Cursors)
	require.NotEmpty(t, v.InvalidRequests)
	return v
}

func decisionsBackends(t *testing.T, run func(t *testing.T, open func(t *testing.T) *decisionsFixture)) {
	t.Run("sqlite", func(t *testing.T) {
		run(t, func(t *testing.T) *decisionsFixture {
			path := filepath.Join(t.TempDir(), "s.db")
			s, err := sqlitetest.OpenAt(path)
			require.NoError(t, err)
			db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
			require.NoError(t, err)
			return newDecisionsFixture(t, s, db)
		})
	})
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("SHARKFIN_DB")
		if !strings.HasPrefix(dsn, "postgres") {
			t.Skip("SHARKFIN_DB is not a Postgres DSN")
		}
		run(t, func(t *testing.T) *decisionsFixture {
			own := postgresSchema(t, dsn)
			s, err := infra.Open(own)
			require.NoError(t, err)
			db, err := sql.Open("pgx", own)
			require.NoError(t, err)
			return newDecisionsFixture(t, s, db)
		})
	})
}

func newDecisionsFixture(t *testing.T, store domain.Store, db *sql.DB) *decisionsFixture {
	t.Cleanup(func() { db.Close(); store.Close() })
	hub := NewHub(nil)
	hub.decisions.delay = time.Millisecond
	f := &decisionsFixture{
		t: t, store: store, db: db, hub: hub, rest: NewRESTHandler(store, hub, nil), rel: policy.NewDynamicReloader(nil, nil),
		idents: map[string]*decisionIdentity{}, stored: map[string]string{}, channels: map[string]*decisionChannel{},
		chIDs: map[string]int64{}, cards: map[string]*decisionCard{}, msgIDs: map[string]int64{},
	}
	f.setPolicy()
	f.rest.SetPolicy(f.rel)
	hub.SetPolicy(f.rel)
	f.rel.OnChange(hub.DecisionsChangedForAll)
	return f
}

func (f *decisionsFixture) exec(query string, args ...any) {
	f.t.Helper()
	res, err := f.db.Exec(fmt.Sprintf(query, args...))
	require.NoError(f.t, err)
	n, err := res.RowsAffected()
	require.NoError(f.t, err)
	require.NotZero(f.t, n, query)
}

// setPolicy lets everyone read every channel but those they are denied, and write
// to it unless they may only read.
func (f *decisionsFixture) setPolicy() {
	rules := []map[string]any{}
	for _, id := range sortedKeys(f.channels) {
		ch := f.channels[id]
		read, write := []string{}, []string{}
		for _, who := range sortedKeys(f.idents) {
			if !slices.Contains(ch.Denied, who) {
				read = append(read, "sub-"+who)
				if !slices.Contains(ch.ReadOnly, who) {
					write = append(write, "sub-"+who)
				}
			}
		}
		rules = append(rules, map[string]any{"channel": ch.Name, "read": read, "write": write})
	}
	raw, err := json.Marshal(map[string]any{"channels": rules})
	require.NoError(f.t, err)
	pol, err := policy.Parse(raw)
	require.NoError(f.t, err)
	f.rel.SetPolicy(pol, raw)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, errA := strconv.Atoi(keys[i])
		b, errB := strconv.Atoi(keys[j])
		if errA == nil && errB == nil {
			return a < b
		}
		return keys[i] < keys[j]
	})
	return keys
}

func (f *decisionsFixture) auth(id string) auth.Identity {
	who := f.idents[id]
	return auth.Identity{ID: "sub-" + id, Username: who.Username, DisplayName: who.Username, Type: who.Type}
}

func (f *decisionsFixture) message(card *decisionCard) *string {
	f.t.Helper()
	if card.Kind == "card" {
		raw, err := json.Marshal(map[string]any{"for": card.For, "a2ui_card": map[string]any{"for": card.For}})
		require.NoError(f.t, err)
		s := string(raw)
		return &s
	}
	p := domain.Prompt{Kind: card.Kind, Mode: "single", Question: "Q?", For: card.For, Options: []domain.PromptOption{{ID: "A", Label: "a"}, {ID: "B", Label: "b"}}}
	if card.Kind == domain.PromptKindChecklist {
		// One item more than are open, which is ticked.
		p.Mode, p.Options = "checklist", nil
		for i := range max(card.Unticked, 1) + 1 {
			p.Options = append(p.Options, domain.PromptOption{ID: string(rune('A' + i)), Label: "item"})
		}
	}
	s, err := domain.PromptMetadata(nil, p)
	require.NoError(f.t, err)
	return &s
}

// apply makes a change of the contract. With tell it also calls what tells
// clients about such a change.
func (f *decisionsFixture) apply(p decisionPatch, tell bool) {
	f.t.Helper()
	decode := func(raw json.RawMessage, into any) { require.NoError(f.t, json.Unmarshal(raw, into)) }
	// Names are freed before they are taken: the identities are in order.
	for _, id := range sortedKeys(p.Identities) {
		known := f.idents[id]
		if known != nil {
			decode(p.Identities[id], known)
			f.exec("UPDATE identities SET username = '%s' WHERE id = '%s'", known.Username, f.stored[id])
			continue
		}
		who := &decisionIdentity{}
		decode(p.Identities[id], who)
		f.idents[id] = who
		ident, err := f.store.UpsertIdentity("sub-"+id, who.Username, who.Username, who.Type, domain.RoleUser)
		require.NoError(f.t, err)
		require.NoError(f.t, f.store.MarkDefaultsJoined(ident.ID)) // Only the contract's memberships.
		f.stored[id] = ident.ID
	}
	for _, id := range sortedKeys(p.Channels) {
		ch, known := f.channels[id]
		if !known {
			ch = &decisionChannel{}
			f.channels[id] = ch
		}
		before := *ch
		ch.Members, ch.Denied, ch.ReadOnly = nil, nil, nil
		decode(p.Channels[id], ch)
		var patch map[string]json.RawMessage
		decode(p.Channels[id], &patch)
		if patch["members"] == nil {
			ch.Members = before.Members
		}
		if patch["denied"] == nil {
			ch.Denied = before.Denied
		}
		if patch["read_only"] == nil {
			ch.ReadOnly = before.ReadOnly
		}
		if !known {
			members := make([]string, len(ch.Members))
			for i, m := range ch.Members {
				members[i] = f.stored[m]
			}
			// A new database has a channel "general".
			if existing, err := f.store.GetChannelByName(ch.Name); err == nil {
				f.chIDs[id] = existing.ID
				for _, m := range members {
					require.NoError(f.t, f.store.AddChannelMember(existing.ID, m))
				}
			} else {
				f.chIDs[id], err = f.store.CreateChannel(ch.Name, ch.Public, members, ch.Type)
				require.NoError(f.t, err)
			}
			if ch.DisplayName != "" {
				f.exec("UPDATE channels SET display_name = '%s' WHERE id = %d", ch.DisplayName, f.chIDs[id])
			}
		}
		for _, m := range before.Members {
			if !slices.Contains(ch.Members, m) {
				f.exec("DELETE FROM channel_members WHERE channel_id = %d AND identity_id = '%s'", f.chIDs[id], f.stored[m])
				if tell {
					f.tellMember(id, m)
				}
			}
		}
		for _, m := range ch.Members {
			if known && !slices.Contains(before.Members, m) {
				require.NoError(f.t, f.store.AddChannelMember(f.chIDs[id], f.stored[m]))
				if tell {
					f.tellMember(id, m)
				}
			}
		}
		if ch.Archived != before.Archived {
			got, err := f.store.SetChannelArchived(f.chIDs[id], ch.Archived, "bob")
			require.NoError(f.t, err)
			if tell {
				f.hub.BroadcastChannelArchived(got.ID, got.UUID, got.Access(), got.Name, ch.Archived, got.ArchivedAt, "bob", f.store)
			}
		}
	}
	if len(p.Channels) > 0 || len(p.Identities) > 0 {
		f.setPolicy()
	}
	for _, id := range sortedKeys(p.Cards) {
		card, known := f.cards[id]
		if !known {
			card = &decisionCard{}
			f.cards[id] = card
		}
		decode(p.Cards[id], card)
		ch, err := f.store.GetChannelByID(f.chIDs[card.Channel])
		if !known {
			require.NoError(f.t, err)
			meta := f.message(card)
			sender := f.idents[card.Sender]
			require.NotNil(f.t, sender, id)
			msg, seq, err := f.store.SendMessage(ch.ID, f.stored[card.Sender], "Q?", nil, nil, meta)
			require.NoError(f.t, err)
			f.msgIDs[id] = msg
			at, err := time.Parse(time.RFC3339Nano, card.SentAt)
			require.NoError(f.t, err)
			f.exec("UPDATE messages SET created_at = '%s' WHERE id = %d", at.Format("2006-01-02 15:04:05.000"), msg)
			if tell {
				f.hub.BroadcastMessage(ch.ID, ch.UUID, ch.Name, ch.Type, domain.Message{ID: msg, Seq: seq, From: sender.Username, FromType: sender.Type, Body: "Q?", Metadata: meta, CreatedAt: at}, nil, nil, f.store)
			}
			for _, reader := range card.ReadBy {
				require.NoError(f.t, f.store.MarkRead(f.stored[reader], ch.ID, &msg))
			}
		}
		if card.Kind == domain.PromptKindChecklist {
			// The item that is ticked from the start, and with none left all of them.
			for i := range max(2-card.Unticked, 1) {
				_, err := f.db.Exec(fmt.Sprintf("INSERT INTO message_checklist_items (message_id, item_id, checked) VALUES (%d, '%c', %s) ON CONFLICT DO NOTHING", f.msgIDs[id], 'A'+i, f.yes()))
				require.NoError(f.t, err)
			}
		}
		for _, how := range card.Responses {
			f.exec("INSERT INTO message_prompt_responses (message_id, kind, responder_identity_id, withdrawn) VALUES (%d, '%s', '%s', %t)", f.msgIDs[id], card.Kind, f.stored["id-2"], how == "withdrawn")
			if !tell {
				continue
			}
			ev := domain.PromptRespondedEvent{
				ChannelID: ch.ID, ChannelUUID: ch.UUID, ChannelName: ch.Name, ChannelType: ch.Type, ChannelAccess: ch.Access(), MessageID: f.msgIDs[id],
				Response: domain.PromptResponse{MessageID: f.msgIDs[id], Withdrawn: how == "withdrawn"},
			}
			if how == "withdrawn" {
				f.hub.BroadcastPromptWithdrawn(domain.PromptWithdrawnEvent(ev), f.store)
			} else {
				f.hub.BroadcastPromptResponse(ev, f.store)
			}
		}
	}
}

func (f *decisionsFixture) yes() string {
	var typ string
	if f.db.QueryRow("SELECT data_type FROM information_schema.columns WHERE table_name = 'message_checklist_items' AND column_name = 'checked' LIMIT 1").Scan(&typ) == nil && typ == "boolean" {
		return "TRUE"
	}
	return "1"
}

func (f *decisionsFixture) tellMember(channel, identity string) {
	ch, err := f.store.GetChannelByID(f.chIDs[channel])
	require.NoError(f.t, err)
	f.hub.BroadcastChannelUpdatedToIdentity(f.stored[identity], ch, f.store)
}

func (f *decisionsFixture) get(caller, rawQuery string) *httptest.ResponseRecorder {
	f.t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/me/decisions?"+rawQuery, nil)
	req = req.WithContext(auth.ContextWithIdentity(req.Context(), f.auth(caller)))
	rec := httptest.NewRecorder()
	f.rest.handleListMyDecisions(rec, req)
	require.Equal(f.t, "private, no-store", rec.Header().Get("Cache-Control"))
	return rec
}

func (f *decisionsFixture) list(caller, scope, order string, limit int, cursor string) *sharkfinv1.ListMyDecisionsResponse {
	f.t.Helper()
	q := url.Values{}
	if scope != "" {
		q.Set("scope", scope)
	}
	if order != "" {
		q.Set("order", order)
	}
	if limit != 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	rec := f.get(caller, q.Encode())
	require.Equal(f.t, http.StatusOK, rec.Code, rec.Body.String())
	out := &sharkfinv1.ListMyDecisionsResponse{}
	require.NoError(f.t, wire.Unmarshal(rec.Body.Bytes(), out))
	return out
}

func (f *decisionsFixture) ids(list *sharkfinv1.ListMyDecisionsResponse) []string {
	f.t.Helper()
	byMessage := map[int64]string{}
	for id, msg := range f.msgIDs {
		byMessage[msg] = id
	}
	ids := []string{}
	for _, d := range list.Decisions {
		id := byMessage[d.Message.Id]
		ids = append(ids, id)
		ch := f.channels[f.cards[id].Channel]
		require.Equal(f.t, ch.Name, d.Message.Channel)
		require.Equal(f.t, ch.Type, d.Message.GetChannelType())
		require.Equal(f.t, ch.DisplayName, d.ChannelDisplayName)
		require.NotEmpty(f.t, d.ChannelUuid)
		require.NotZero(f.t, d.Message.Seq)
	}
	return ids
}

func TestDecisionsContract(t *testing.T) {
	v := loadDecisionVectors(t)
	for _, r := range v.Requests {
		if strings.Contains(r.Query, "cursor=") {
			continue // It stands for any text that the server issued.
		}
		q, err := parseDecisionsRequest(r.Query, "i")
		require.NoError(t, err, r.ID)
		require.Equal(t, r.Scope, string(q.Scope), r.ID)
		require.Equal(t, r.Order, string(q.Order), r.ID)
		require.Equal(t, r.Limit, q.Limit, r.ID)
	}

	decisionsBackends(t, func(t *testing.T, open func(t *testing.T) *decisionsFixture) {
		t.Run("requests", func(t *testing.T) {
			f := open(t)
			f.apply(v.State, false)
			for _, r := range v.InvalidRequests {
				require.Equal(t, http.StatusBadRequest, f.get("id-1", r.Query).Code, r.ID)
			}
			for _, c := range v.Cursors {
				cursor := c.Cursor
				if c.IssuedTo != nil {
					cursor = f.list(c.IssuedTo.Caller, c.IssuedTo.Scope, c.IssuedTo.Order, 1, "").NextCursor
					require.NotEmpty(t, cursor, c.ID)
					if c.IssuedTo.Legacy {
						cursor = withoutOrder(t, cursor)
					}
				}
				q := url.Values{"cursor": {cursor}}
				if c.Scope != "" {
					q.Set("scope", c.Scope)
				}
				if c.Order != "" {
					q.Set("order", c.Order)
				}
				require.Equal(t, c.Status, f.get(c.Caller, q.Encode()).Code, c.ID)
			}
			for _, b := range v.Bindings {
				msg, _, err := f.store.SendMessage(f.chIDs["c-general"], f.stored["id-2"], "Q?", nil, nil, f.message(&decisionCard{Kind: "question", For: b.For}))
				require.NoError(t, err)
				targets, err := f.store.ListPromptTargets(msg)
				require.NoError(t, err)
				require.Equal(t, b.Untargeted, len(targets) == 0, b.ID)
				got := map[string]bool{}
				for _, target := range targets {
					if target.IdentityID != "" {
						got[target.IdentityID] = true
					}
				}
				require.Len(t, got, len(b.Targets), b.ID)
				for _, id := range b.Targets {
					require.True(t, got[f.stored[id]], b.ID)
				}
			}
		})
		for _, c := range v.Lists {
			t.Run("list "+c.ID, func(t *testing.T) {
				t.Parallel()
				f := open(t)
				f.apply(v.State, false)
				cursor := ""
				for i, page := range c.Pages {
					if page.ChangeBefore != nil {
						f.apply(*page.ChangeBefore, false)
					}
					limit := c.Limit
					if page.Limit != nil {
						limit = *page.Limit
					}
					got := f.list(c.Caller, c.Scope, c.Order, limit, cursor)
					require.Equal(t, page.IDs, f.ids(got), "page %d", i)
					want := c.OpenCount
					if page.OpenCount != nil {
						want = *page.OpenCount
					}
					require.Equal(t, want, got.OpenCount, "page %d", i)
					cursor = got.NextCursor
					require.Equal(t, i == len(c.Pages)-1, cursor == "", "page %d", i)
				}
			})
		}
		for _, c := range v.Changes {
			t.Run("change "+c.ID, func(t *testing.T) {
				t.Parallel()
				f := open(t)
				f.apply(v.State, false)
				time.Sleep(20 * time.Millisecond) // The state's own events go to nobody.
				conns := map[string]*WSClient{}
				for id, who := range f.idents {
					conns[id] = &WSClient{username: who.Username, identityID: f.stored[id], identityType: who.Type, authIdentity: f.auth(id), send: make(chan []byte, 64), hub: f.hub}
					f.hub.Register(conns[id])
				}
				f.apply(c.Change, true)
				if len(c.Change.Identities) == 0 && len(c.Change.Channels) == 0 {
					// Events about one card are sent at once: one to each who is affected, none to others.
					for id, conn := range conns {
						want := 0
						if slices.Contains(c.Affected, id) {
							want = 1
						}
						require.Equal(t, want, decisionsChangedEvents(t, conn), id)
					}
					c.Affected = nil
				}
				for _, id := range c.Affected {
					require.Eventually(t, func() bool {
						for {
							select {
							case frame := <-conns[id].send:
								if strings.Contains(string(frame), domain.EventDecisionsChanged) {
									require.JSONEq(t, `{"type":"decisions.changed","d":{}}`, string(frame))
									return true
								}
							default:
								return false
							}
						}
					}, 2*time.Second, time.Millisecond, id)
				}
				for _, r := range c.After {
					got := f.list(r.Caller, r.Scope, "", 0, "")
					require.Equal(t, r.IDs, f.ids(got), "%s %s", r.Caller, r.Scope)
					require.Equal(t, r.OpenCount, got.OpenCount)
				}
			})
		}
		for _, c := range v.Withdrawals {
			t.Run("withdrawal "+c.ID, func(t *testing.T) {
				t.Parallel()
				f := open(t)
				f.apply(v.State, false)
				f.apply(c.ChangeBefore, false)
				sent := func() bool { return slices.Contains(f.ids(f.list(c.Caller, "sent", "", 0, "")), c.Card) }
				require.Equal(t, c.SentBefore, sent())
				rest := NewRESTHandler(beforeResolve{f.store, func() { f.apply(c.ChangeDuring, false) }}, f.hub, nil)
				rest.SetPolicy(f.rel)
				req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"withdrawn":true}`))
				req.SetPathValue("id", strconv.FormatInt(f.msgIDs[c.Card], 10))
				req = req.WithContext(auth.ContextWithIdentity(req.Context(), f.auth(c.Caller)))
				rec := httptest.NewRecorder()
				rest.handleResolvePrompt(rec, req)
				require.Equal(t, c.Status, rec.Code, rec.Body.String())
				require.Equal(t, c.SentAfter, sent())
				msg, err := f.store.GetMessageByID(f.msgIDs[c.Card])
				require.NoError(t, err)
				require.Len(t, msg.PromptResponses, len(c.Responses))
				for i, how := range c.Responses {
					require.Equal(t, how == "withdrawn", msg.PromptResponses[i].Withdrawn)
				}
			})
		}
	})
}

// withoutOrder makes a cursor one from before the list had an order.
func withoutOrder(t *testing.T, cursor string) string {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	require.NoError(t, err)
	var c map[string]any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	require.NoError(t, d.Decode(&c))
	require.Contains(t, c, "o")
	delete(c, "o")
	raw, err = json.Marshal(c)
	require.NoError(t, err)
	return base64.RawURLEncoding.EncodeToString(raw)
}

// beforeResolve is a store in which something else happens after a request to
// close a card passed its checks and before its response is stored.
type beforeResolve struct {
	domain.Store
	change func()
}

func (s beforeResolve) ResolvePrompt(answer domain.NewPromptAnswer, reply *domain.NewMessage) (domain.PromptResponse, *domain.SendResult, error) {
	s.change()
	return s.Store.ResolvePrompt(answer, reply)
}

// decisionsChangedEvents takes the frames sent to conn so far and counts the
// events, which must say nothing.
func decisionsChangedEvents(t *testing.T, conn *WSClient) (n int) {
	t.Helper()
	for len(conn.send) > 0 {
		if frame := <-conn.send; strings.Contains(string(frame), domain.EventDecisionsChanged) {
			require.JSONEq(t, `{"type":"decisions.changed","d":{}}`, string(frame))
			n++
		}
	}
	return n
}

func TestDecisionsNotSignedIn(t *testing.T) {
	store := openStatsSQLite(t)
	defer store.Close()
	rec := httptest.NewRecorder()
	NewRESTHandler(store, NewHub(nil), nil).handleListMyDecisions(rec, httptest.NewRequest(http.MethodGet, "/api/v1/me/decisions", nil))
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}

// Reading the list leaves what is unread as it was.
func TestDecisionsMarkNothingRead(t *testing.T) {
	v := loadDecisionVectors(t)
	decisionsBackends(t, func(t *testing.T, open func(t *testing.T) *decisionsFixture) {
		f := open(t)
		f.apply(v.State, false)
		before, err := f.store.GetUnreadCounts(f.stored["id-1"])
		require.NoError(t, err)
		require.NotEmpty(t, before)
		f.list("id-1", "", "", 0, "")
		f.list("id-1", "untargeted", "", 0, "")
		f.list("id-1", "sent", "", 0, "")
		after, err := f.store.GetUnreadCounts(f.stored["id-1"])
		require.NoError(t, err)
		require.Equal(t, before, after)
	})
}

// The person whom a card named may answer it under a new name, and whoever has
// the old name now may not.
func TestDecisionsAnswerFollowsIdentity(t *testing.T) {
	v := loadDecisionVectors(t)
	decisionsBackends(t, func(t *testing.T, open func(t *testing.T) *decisionsFixture) {
		f := open(t)
		f.apply(v.State, false)
		f.apply(decisionPatch{Identities: map[string]json.RawMessage{
			"id-1": json.RawMessage(`{"username":"alicia"}`), "id-4": json.RawMessage(`{"username":"alice","type":"user"}`),
		}}, false)
		require.NoError(t, f.store.AddChannelMember(f.chIDs["c-general"], f.stored["id-4"]))
		answer := func(who string) int {
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"choices":["A"]}`))
			req.SetPathValue("id", strconv.FormatInt(f.msgIDs["9"], 10))
			req = req.WithContext(auth.ContextWithIdentity(req.Context(), f.auth(who)))
			rec := httptest.NewRecorder()
			f.rest.handleAnswer(rec, req)
			return rec.Code
		}
		require.Equal(t, http.StatusForbidden, answer("id-4"))
		require.Less(t, answer("id-1"), 300)
		require.NotContains(t, f.ids(f.list("id-1", "", "", 0, "")), "9")
	})
}

// Of a card that names nobody, only the people in its channel and its sender hear:
// nobody else has it in a list, and only its sender when it is in a direct message.
func TestDecisionsChangedUntargeted(t *testing.T) {
	decisionsBackends(t, func(t *testing.T, open func(t *testing.T) *decisionsFixture) {
		f := open(t)
		f.apply(decisionPatch{
			Identities: map[string]json.RawMessage{
				"id-1": json.RawMessage(`{"username":"alice","type":"user"}`),
				"id-2": json.RawMessage(`{"username":"bob","type":"user"}`),
				"id-3": json.RawMessage(`{"username":"robot","type":"agent"}`),
				"id-4": json.RawMessage(`{"username":"ci","type":"service"}`),
				"id-5": json.RawMessage(`{"username":"carol","type":"user"}`),
			},
			Channels: map[string]json.RawMessage{
				"c-team": json.RawMessage(`{"name":"team","type":"channel","public":true,"members":["id-1","id-2","id-3","id-4"]}`),
				"c-dm":   json.RawMessage(`{"name":"dm-1","type":"dm","members":["id-1","id-2"]}`),
				"c-bot":  json.RawMessage(`{"name":"dm-2","type":"dm","members":["id-2","id-3"]}`),
			},
		}, false)
		time.Sleep(50 * time.Millisecond) // The state's own events go to nobody.
		conns := map[string]*WSClient{}
		for id, who := range f.idents {
			conns[id] = &WSClient{username: who.Username, identityID: f.stored[id], identityType: who.Type, authIdentity: f.auth(id), send: make(chan []byte, 64), hub: f.hub}
			f.hub.Register(conns[id])
		}
		for _, c := range []struct {
			name, channel string
			names, want   []string
		}{
			{"nobody named, channel", "c-team", nil, []string{"id-1", "id-2"}},
			{"nobody named, direct message", "c-dm", nil, []string{"id-2"}},
			{"nobody named, direct message with an agent", "c-bot", nil, []string{"id-2"}},
			{"agent named, channel", "c-team", []string{"robot"}, []string{"id-2", "id-3"}},
			{"person named, direct message", "c-dm", []string{"alice"}, []string{"id-1", "id-2"}},
		} {
			msg, _, err := f.store.SendMessage(f.chIDs[c.channel], f.stored["id-2"], "Q?", nil, nil, f.message(&decisionCard{Kind: "question", For: c.names}))
			require.NoError(t, err, c.name)
			f.hub.DecisionsChangedForCard(msg, f.chIDs[c.channel], f.store)
			var got []string
			for _, id := range sortedKeys(conns) {
				for range decisionsChangedEvents(t, conns[id]) {
					got = append(got, id)
				}
			}
			require.Equal(t, c.want, got, c.name)
		}
	})
}
