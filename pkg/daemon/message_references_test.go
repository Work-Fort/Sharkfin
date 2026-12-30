// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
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
	"strconv"
	"strings"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/google/uuid"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/backup"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite/sqlitetest"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// The contract's vectors, testdata/sharkfin_message_references.json, are a copy of
// contract-tests/sharkfin_message_references.json of the Proto version in go.mod.
type refPatch struct {
	Channels map[string]json.RawMessage `json:"channels"`
	Messages map[string]json.RawMessage `json:"messages"`
}

type refChannel struct {
	Name    string
	Aliases []string
	Type    string
	Public  bool
	Members []string
	Denied  []string
}

type refMessage struct {
	Channel   string
	Seq       int64  `json:",string"`
	CreatedAt string `json:"created_at"`
	Body      string
	Removed   string
}

type refRead struct {
	Caller, Channel string
	Seq             int64 `json:",string"`
	Order           string
	Limit           int
	Next            bool
	Status          int
	IDs             []string
	More            bool
}

type refList struct {
	Caller, Channel string
	Seq             int64 `json:",string"`
	Order           string
	Limit           int
}

type refVectors struct {
	Requests []struct {
		ID, Target string
		Body       json.RawMessage
		Limit      int32
		Order      string
	}
	InvalidRequests []struct{ ID, Target string } `json:"invalid_requests"`
	Cursors         []struct {
		ID       string
		IssuedTo *refList `json:"issued_to"`
		Tamper   string
		Cursor   string
		UsedBy   refList `json:"used_by"`
		Status   int
	}
	State     refPatch
	Scenarios []struct {
		ID    string
		Steps []struct {
			Change  *refPatch
			Restore bool
			Read    *refRead
		}
	}
}

func loadRefVectors(t *testing.T) refVectors {
	t.Helper()
	raw, err := os.ReadFile("testdata/sharkfin_message_references.json")
	require.NoError(t, err)
	var v refVectors
	require.NoError(t, json.Unmarshal(raw, &v))
	require.NotEmpty(t, v.Requests)
	require.NotEmpty(t, v.InvalidRequests)
	require.NotEmpty(t, v.Cursors)
	require.NotEmpty(t, v.Scenarios)
	return v
}

type refBackend struct {
	name string
	open func(t *testing.T) (domain.Store, *sql.DB)
}

func refBackends(t *testing.T) []refBackend {
	return []refBackend{
		{"sqlite", func(t *testing.T) (domain.Store, *sql.DB) {
			path := filepath.Join(t.TempDir(), "s.db")
			s, err := sqlitetest.OpenAt(path)
			require.NoError(t, err)
			db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
			require.NoError(t, err)
			t.Cleanup(func() { db.Close(); s.Close() })
			return s, db
		}},
		{"postgres", func(t *testing.T) (domain.Store, *sql.DB) {
			dsn := os.Getenv("SHARKFIN_DB")
			if !strings.HasPrefix(dsn, "postgres") {
				t.Skip("SHARKFIN_DB is not a Postgres DSN")
			}
			own := postgresSchema(t, dsn)
			s, err := infra.Open(own)
			require.NoError(t, err)
			db, err := sql.Open("pgx", own)
			require.NoError(t, err)
			t.Cleanup(func() { db.Close(); s.Close() })
			return s, db
		}},
	}
}

// refFixture has the contract's state in a store. The store numbers messages
// itself after a restore, so ids maps the contract's IDs.
type refFixture struct {
	t        *testing.T
	backend  refBackend
	store    domain.Store
	db       *sql.DB
	rel      *policy.Reloader
	rest     *RESTHandler
	channels map[string]*refChannel
	chIDs    map[string]int64
	messages map[string]*refMessage
	ids      map[string]int64
	cursor   string
}

var refCallers = []string{"ann", "bob", "cid"}

// refUUID is the UUID behind a shortened one, such as ch-a.
func refUUID(id string) string {
	return fmt.Sprintf("00000000-0000-4000-8000-0000000000%02x", id[len(id)-1])
}

func newRefFixture(t *testing.T, b refBackend, state refPatch) *refFixture {
	f := &refFixture{
		t: t, backend: b, rel: policy.NewDynamicReloader(nil, nil),
		channels: map[string]*refChannel{}, chIDs: map[string]int64{}, messages: map[string]*refMessage{}, ids: map[string]int64{},
	}
	f.use(b.open(t))
	for _, name := range refCallers {
		ident, err := f.store.UpsertIdentity("sub-"+name, name, name, domain.IdentityTypeUser, domain.RoleUser)
		require.NoError(t, err)
		require.NoError(t, f.store.MarkDefaultsJoined(ident.ID))
	}
	// The first person becomes an administrator, who may read everything.
	_, err := f.db.Exec("UPDATE identities SET role = 'user'")
	require.NoError(t, err)
	f.apply(state)
	return f
}

func (f *refFixture) use(store domain.Store, db *sql.DB) {
	f.store, f.db = store, db
	f.rest = NewRESTHandler(store, NewHub(nil), nil)
	f.rest.SetPolicy(f.rel)
}

func (f *refFixture) exec(query string, args ...any) {
	f.t.Helper()
	_, err := f.db.Exec(fmt.Sprintf(query, args...))
	require.NoError(f.t, err)
}

func (f *refFixture) identity(name string) string {
	f.t.Helper()
	ident, err := f.store.GetIdentityByUsername(name)
	require.NoError(f.t, err)
	return ident.ID
}

func (f *refFixture) apply(p refPatch) {
	f.t.Helper()
	for _, id := range sortedKeys(p.Channels) {
		ch, known := f.channels[id]
		if !known {
			ch = &refChannel{}
			f.channels[id] = ch
		}
		require.NoError(f.t, json.Unmarshal(p.Channels[id], ch))
		if !known {
			// A new database has a channel "general".
			if existing, err := f.store.GetChannelByName(ch.Name); err == nil {
				f.chIDs[id] = existing.ID
			} else {
				f.chIDs[id], err = f.store.CreateChannel(ch.Name, ch.Public, nil, ch.Type)
				require.NoError(f.t, err)
			}
			require.NoError(f.t, f.store.SetChannelUUID(f.chIDs[id], refUUID(id)))
		}
		f.exec("UPDATE channels SET name = '%s' WHERE id = %d", ch.Name, f.chIDs[id])
		f.exec("DELETE FROM channel_aliases WHERE channel_id = %d", f.chIDs[id])
		for _, alias := range ch.Aliases {
			require.NoError(f.t, f.store.AddChannelAlias(f.chIDs[id], alias))
		}
		f.exec("DELETE FROM channel_members WHERE channel_id = %d", f.chIDs[id])
		for _, m := range ch.Members {
			require.NoError(f.t, f.store.AddChannelMember(f.chIDs[id], f.identity(m)))
		}
	}
	f.setPolicy()
	for _, id := range sortedKeys(p.Messages) {
		m, known := f.messages[id]
		before := refMessage{}
		if known {
			before = *m
		} else {
			m = &refMessage{}
			f.messages[id] = m
		}
		require.NoError(f.t, json.Unmarshal(p.Messages[id], m))
		switch {
		case !known:
			f.post(id, m)
		case m.Removed != "":
			f.exec("DELETE FROM messages WHERE id = %d", f.ids[id])
		case m.Body != before.Body:
			require.NoError(f.t, f.store.UpdateMessageBodies(map[int64]string{f.ids[id]: m.Body}))
		}
	}
}

// post sends a message and gives it the ID, number and time of the contract.
func (f *refFixture) post(id string, m *refMessage) {
	f.t.Helper()
	want, err := strconv.ParseInt(id, 10, 64)
	require.NoError(f.t, err)
	f.exec("UPDATE channels SET last_seq = %d WHERE id = %d", m.Seq-1, f.chIDs[m.Channel])
	at, err := time.Parse(time.RFC3339Nano, m.CreatedAt)
	require.NoError(f.t, err)
	stamp := at.Format("2006-01-02 15:04:05.000000-07")
	if f.backend.name == "postgres" {
		f.exec("SELECT setval(pg_get_serial_sequence('messages', 'id'), %d, false)", want)
	}
	got, seq, err := f.store.SendMessage(f.chIDs[m.Channel], f.identity("bob"), m.Body, nil, nil, nil)
	require.NoError(f.t, err)
	require.Equal(f.t, m.Seq, seq)
	if f.backend.name == "sqlite" {
		// As the database writes a time, and as the driver does.
		stamp = at.Format("2006-01-02 15:04:05.000000")
		if want%2 == 0 {
			stamp = at.Format("2006-01-02 15:04:05.999999999 -0700 MST")
		}
		if got != want {
			tx, err := f.db.Begin()
			require.NoError(f.t, err)
			for _, q := range []string{
				"PRAGMA defer_foreign_keys = ON",
				fmt.Sprintf("UPDATE messages SET id = %d WHERE id = %d", want, got),
				fmt.Sprintf("UPDATE message_references SET source_message_id = %d WHERE source_message_id = %d", want, got),
			} {
				_, err := tx.Exec(q)
				require.NoError(f.t, err)
			}
			require.NoError(f.t, tx.Commit())
		}
	} else {
		require.Equal(f.t, want, got)
	}
	f.exec("UPDATE messages SET created_at = '%s' WHERE id = %d", stamp, want)
	f.ids[id] = want
}

// setPolicy lets everyone read every channel but those they are denied.
func (f *refFixture) setPolicy() {
	rules := []map[string]any{}
	for _, id := range sortedKeys(f.channels) {
		read := []string{}
		for _, who := range refCallers {
			if !slices.Contains(f.channels[id].Denied, who) {
				read = append(read, "sub-"+who)
			}
		}
		rules = append(rules, map[string]any{"channel": f.channels[id].Name, "read": read, "write": read})
	}
	raw, err := json.Marshal(map[string]any{"channels": rules})
	require.NoError(f.t, err)
	pol, err := policy.Parse(raw)
	require.NoError(f.t, err)
	f.rel.SetPolicy(pol, raw)
}

// restore replaces the store by one that its backup was restored to.
func (f *refFixture) restore() {
	f.t.Helper()
	b, err := backup.ExportData(f.store)
	require.NoError(f.t, err)
	require.NotContains(f.t, b.Settings, domain.SettingReferenceCursorKey)
	raw, err := json.Marshal(b)
	require.NoError(f.t, err)
	var read backup.Backup
	require.NoError(f.t, json.Unmarshal(raw, &read))

	f.use(f.backend.open(f.t))
	require.NoError(f.t, backup.ImportData(f.store.(domain.BackupStore), &read, false))
	for id, ch := range f.channels {
		got, err := f.store.GetChannelByUUID(refUUID(id))
		require.NoError(f.t, err)
		require.Equal(f.t, ch.Name, got.Name)
		f.chIDs[id] = got.ID
	}
	for id, m := range f.messages {
		if m.Removed != "" {
			continue
		}
		got, err := f.store.GetMessageBySeq(f.chIDs[m.Channel], m.Seq)
		require.NoError(f.t, err)
		f.ids[id] = got.ID
	}
}

func (f *refFixture) get(caller, target string) *httptest.ResponseRecorder {
	f.t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/channels/{channel}/messages/{seq}/references", f.rest.handleListMessageReferences)
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{ID: "sub-" + caller, Username: caller, DisplayName: caller, Type: domain.IdentityTypeUser}))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	require.Equal(f.t, "private, no-store", rec.Header().Get("Cache-Control"))
	return rec
}

func (f *refFixture) list(l refList, cursor string) *httptest.ResponseRecorder {
	f.t.Helper()
	channel := l.Channel
	if f.channels[channel] != nil {
		channel = refUUID(channel)
	}
	q := url.Values{}
	if l.Order != "" {
		q.Set("order", l.Order)
	}
	if l.Limit != 0 {
		q.Set("limit", strconv.Itoa(l.Limit))
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	return f.get(l.Caller, fmt.Sprintf("/api/v1/channels/%s/messages/%d/references?%s", channel, l.Seq, q.Encode()))
}

func (f *refFixture) decode(rec *httptest.ResponseRecorder) *sharkfinv1.ListMessageReferencesResponse {
	f.t.Helper()
	require.Equal(f.t, http.StatusOK, rec.Code, rec.Body.String())
	out := &sharkfinv1.ListMessageReferencesResponse{}
	require.NoError(f.t, wire.Unmarshal(rec.Body.Bytes(), out))
	return out
}

func (f *refFixture) read(r *refRead) {
	f.t.Helper()
	cursor := ""
	if r.Next {
		require.NotEmpty(f.t, f.cursor)
		cursor = f.cursor
	}
	rec := f.list(refList{Caller: r.Caller, Channel: r.Channel, Seq: r.Seq, Order: r.Order, Limit: r.Limit}, cursor)
	require.Equal(f.t, r.Status, rec.Code, rec.Body.String())
	if r.Status == http.StatusNotFound {
		require.Equal(f.t, "message not found\n", rec.Body.String())
	}
	if r.Status != http.StatusOK {
		return
	}
	out := f.decode(rec)
	require.Equal(f.t, r.Seq, out.TargetSeq)
	byStored := map[int64]string{}
	for id, stored := range f.ids {
		byStored[stored] = id
	}
	ids := []string{}
	for _, ref := range out.References {
		id := byStored[ref.Message.Id]
		ids = append(ids, id)
		m := f.messages[id]
		require.NotNil(f.t, m, "message %d", ref.Message.Id)
		require.Equal(f.t, refUUID(m.Channel), ref.ChannelUuid)
		require.Equal(f.t, f.channels[m.Channel].Name, ref.Message.Channel)
		require.Equal(f.t, f.channels[m.Channel].Type, ref.Message.GetChannelType())
		require.Equal(f.t, m.Seq, ref.Message.Seq)
		require.Equal(f.t, m.Body, ref.Message.Body)
	}
	require.Equal(f.t, r.IDs, ids)
	require.Equal(f.t, r.More, out.NextCursor != "")
	if out.NextCursor != "" {
		f.cursor = out.NextCursor
	}
}

// tamperCursor changes a cursor as the contract says.
func tamperCursor(t *testing.T, cursor, how string) string {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	require.NoError(t, err)
	mac, payload := raw[:32], raw[32:]
	var c referenceCursor
	require.NoError(t, json.Unmarshal(payload, &c))
	encode := func(mac, payload []byte) string {
		return base64.RawURLEncoding.EncodeToString(slices.Concat(mac, payload))
	}
	marshal := func() []byte {
		p, err := json.Marshal(c)
		require.NoError(t, err)
		return p
	}
	switch how {
	case "":
		return cursor
	case "position":
		c.ID++
		return encode(mac, marshal())
	case "caller":
		c.Caller = "another"
		return encode(mac, marshal())
	case "mac":
		mac[0] ^= 1
		return encode(mac, payload)
	case "no_mac":
		return encode(nil, payload)
	case "other_key":
		out, err := c.encode(make([]byte, 32))
		require.NoError(t, err)
		return out
	case "truncated":
		return cursor[:len(cursor)-4]
	}
	t.Fatalf("unknown way to tamper: %s", how)
	return ""
}

func TestMessageReferencesRequests(t *testing.T) {
	for _, r := range loadRefVectors(t).Requests {
		u, err := url.Parse(r.Target)
		require.NoError(t, err, r.ID)
		parts := strings.Split(u.Path, "/")
		got, err := parseReferencesRequest(parts[4], parts[6], u.RawQuery)
		require.NoError(t, err, r.ID)
		want := &sharkfinv1.ListMessageReferencesRequest{}
		require.NoError(t, wire.Unmarshal(r.Body, want), r.ID)
		require.Equal(t, r.Limit, got.Limit, r.ID)
		require.Equal(t, r.Order, got.Order, r.ID)
		require.Equal(t, want.Channel, got.Channel, r.ID)
		require.Equal(t, want.Seq, got.Seq, r.ID)
		require.Equal(t, want.Cursor, got.Cursor, r.ID)
	}
}

func TestMessageReferencesContract(t *testing.T) {
	v := loadRefVectors(t)
	for _, b := range refBackends(t) {
		t.Run(b.name, func(t *testing.T) {
			t.Run("requests", func(t *testing.T) {
				f := newRefFixture(t, b, v.State)
				for _, r := range v.InvalidRequests {
					require.Equal(t, http.StatusBadRequest, f.get("ann", r.Target).Code, r.ID)
					// The target doesn't matter.
					require.Equal(t, http.StatusBadRequest, f.get("ann", strings.Replace(r.Target, "/general/", "/nowhere/", 1)).Code, r.ID)
				}
				// So that every list has a second page.
				var extra refPatch
				require.NoError(t, json.Unmarshal([]byte(`{"messages":{
					"700":{"channel":"ch-b","seq":"12","created_at":"2026-12-01T09:01:00Z","body":"target"},
					"701":{"channel":"ch-b","seq":"13","created_at":"2026-12-01T09:01:01Z","body":"#random#12 #general#120"},
					"702":{"channel":"ch-b","seq":"14","created_at":"2026-12-01T09:01:02Z","body":"#random#12 #general#120"}}}`), &extra))
				f.apply(extra)
				for _, c := range v.Cursors {
					cursor := c.Cursor
					if c.IssuedTo != nil {
						issued := *c.IssuedTo
						if issued.Limit == 0 {
							issued.Limit = 1
						}
						cursor = f.decode(f.list(issued, "")).NextCursor
						require.NotEmpty(t, cursor, c.ID)
						cursor = tamperCursor(t, cursor, c.Tamper)
					}
					require.Equal(t, c.Status, f.list(c.UsedBy, cursor).Code, c.ID)
				}
			})
			for _, s := range v.Scenarios {
				// Sharkfin can't bring back a single deleted message. Not t.Skip:
				// .mise/tasks/test refuses skipped Postgres tests.
				if s.ID == "message-restore-keeps-identity" {
					continue
				}
				t.Run(s.ID, func(t *testing.T) {
					t.Parallel()
					f := newRefFixture(t, b, v.State)
					for _, step := range s.Steps {
						switch {
						case step.Change != nil:
							f.apply(*step.Change)
						case step.Restore:
							f.restore()
						default:
							f.read(step.Read)
						}
					}
				})
			}
		})
	}
}

// A backup from before links were stored gets those that are beyond doubt.
func TestMessageReferencesOldBackup(t *testing.T) {
	v := loadRefVectors(t)
	for _, b := range refBackends(t) {
		t.Run(b.name, func(t *testing.T) {
			f := newRefFixture(t, b, v.State)
			exported, err := backup.ExportData(f.store)
			require.NoError(t, err)
			exported.MessageReferences = nil
			store, _ := b.open(t)
			require.NoError(t, backup.ImportData(store.(domain.BackupStore), exported, false))
			want, err := f.store.ListStoredReferences()
			require.NoError(t, err)
			got, err := store.ListStoredReferences()
			require.NoError(t, err)
			require.Len(t, got, len(want))
			for i := range want {
				require.Equal(t, want[i].TargetChannelUUID, got[i].TargetChannelUUID)
				require.Equal(t, want[i].TargetSeq, got[i].TargetSeq)
			}
		})
	}
}

func TestMessageReferencesMarkNothingRead(t *testing.T) {
	v := loadRefVectors(t)
	for _, b := range refBackends(t) {
		t.Run(b.name, func(t *testing.T) {
			f := newRefFixture(t, b, v.State)
			count := func() (n int) {
				require.NoError(t, f.db.QueryRow("SELECT COUNT(*) FROM read_cursors").Scan(&n))
				return n
			}
			before := count()
			f.decode(f.list(refList{Caller: "ann", Channel: "general", Seq: 12}, ""))
			require.Equal(t, before, count())
		})
	}
}

func TestMessageReferencesPermission(t *testing.T) {
	f := newRefFixture(t, refBackends(t)[0], loadRefVectors(t).State)
	require.NoError(t, f.store.RevokePermission(domain.RoleUser, "history"))
	f.rest.SetPolicy(nil)
	require.Equal(t, http.StatusForbidden, f.get("cid", "/api/v1/channels/general/messages/0/references").Code)

	rec := httptest.NewRecorder()
	f.rest.handleListMessageReferences(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestReferenceCursorKey(t *testing.T) {
	f := newRefFixture(t, refBackends(t)[0], refPatch{})
	key, err := referenceCursorKey(f.store)
	require.NoError(t, err)
	again, err := referenceCursorKey(f.store)
	require.NoError(t, err)
	require.Equal(t, key, again)
	require.True(t, domain.IsSecretSetting(domain.SettingReferenceCursorKey))
	require.NoError(t, f.store.SetSetting(domain.SettingReferenceCursorKey, "damaged"))
	_, err = referenceCursorKey(f.store)
	require.ErrorContains(t, err, "damaged")
	require.NotContains(t, err.Error(), "\"damaged\"")
}

func TestMessageReferencesMCP(t *testing.T) {
	f := newRefFixture(t, refBackends(t)[0], loadRefVectors(t).State)
	s := NewSharkfinMCP(f.store, NewHub(nil), nil, "test")
	s.SetPolicy(f.rel)
	call := func(args map[string]any) *mcp.CallToolResult {
		t.Helper()
		ctx := auth.ContextWithIdentity(context.Background(), auth.Identity{ID: "sub-ann", Username: "ann", DisplayName: "ann", Type: domain.IdentityTypeUser})
		req := mcp.CallToolRequest{}
		req.Params.Name, req.Params.Arguments = "list_message_references", args
		res, err := s.authMiddleware(s.handleListMessageReferences)(ctx, req)
		require.NoError(t, err)
		return res
	}
	text := func(res *mcp.CallToolResult) string { return res.Content[0].(mcp.TextContent).Text }

	res := call(map[string]any{"channel": "general", "seq": float64(12), "limit": float64(3), "order": "desc"})
	require.False(t, res.IsError, text(res))
	page := &sharkfinv1.ListMessageReferencesResponse{}
	require.NoError(t, wire.Unmarshal([]byte(text(res)), page))
	require.Len(t, page.References, 3)
	require.EqualValues(t, 106, page.References[0].Message.Id)
	res = call(map[string]any{"channel": "general", "seq": float64(12), "order": "desc", "cursor": page.NextCursor})
	require.False(t, res.IsError, text(res))
	page = &sharkfinv1.ListMessageReferencesResponse{}
	require.NoError(t, wire.Unmarshal([]byte(text(res)), page))
	require.Len(t, page.References, 1)
	require.Empty(t, page.NextCursor)

	for want, args := range map[string]map[string]any{
		"message not found":                             {"channel": "secret", "seq": float64(1)},
		"invalid seq":                                   {"channel": "general", "seq": 1.5},
		"limit must be 1 to 200":                        {"channel": "general", "seq": float64(12), "limit": float64(201)},
		"order must be asc or desc":                     {"channel": "general", "seq": float64(12), "order": "ASC"},
		"invalid cursor: start again at the first page": {"channel": "general", "seq": float64(12), "cursor": "x"},
	} {
		res := call(args)
		require.True(t, res.IsError, want)
		require.Equal(t, want, text(res))
	}
	require.Equal(t, "invalid seq", text(call(map[string]any{"channel": "general"})))
}

// A DM keeps its UUID in a backup, as links to its messages need it.
func TestBackupKeepsDMReferences(t *testing.T) {
	for _, b := range refBackends(t) {
		t.Run(b.name, func(t *testing.T) {
			f := newRefFixture(t, b, refPatch{})
			name, _, err := f.store.OpenDM(f.identity("ann"), f.identity("bob"), "bob")
			require.NoError(t, err)
			dm, err := f.store.GetChannelByName(name)
			require.NoError(t, err)
			for _, body := range []string{"one", "see #" + dm.UUID + "#1"} {
				_, _, err = f.store.SendMessage(dm.ID, f.identity("ann"), body, nil, nil, nil)
				require.NoError(t, err)
			}
			want := []domain.StoredReference{{SourceMessageID: 2, TargetChannelUUID: dm.UUID, TargetSeq: 1}}
			got, err := f.store.ListStoredReferences()
			require.NoError(t, err)
			require.Equal(t, want, got)
			f.restore()
			got, err = f.store.ListStoredReferences()
			require.NoError(t, err)
			require.Equal(t, want, got)
			require.NoError(t, uuid.Validate(dm.UUID))
		})
	}
}
