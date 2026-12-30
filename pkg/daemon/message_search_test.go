// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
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
	"unicode"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/charmbracelet/log"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite/sqlitetest"
	"github.com/Work-Fort/sharkfin/pkg/messagesearch"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

type searchPatch struct {
	Identities map[string]json.RawMessage
	Channels   map[string]json.RawMessage
	Messages   map[string]json.RawMessage
}

type searchRequest struct {
	Q, Channel, From, After, Before string
	Limit                           int
}

// searchVectors are testdata/sharkfin_message_search.json, a copy of
// contract-tests/sharkfin_message_search.json of the Proto release in go.mod.
type searchVectors struct {
	Requests []struct {
		ID, Query string
		Body      json.RawMessage
		Limit     int
	}
	InvalidRequests []struct{ ID, Query string } `json:"invalid_requests"`
	Tokens          []struct {
		ID, Text string
		Tokens   []string
	}
	Matches []struct {
		ID, Q, Body string
		Match       bool
	}
	Snippets []struct {
		ID, Q, Body, Snippet string
		Valid                bool
	}
	State    searchPatch
	Statuses []struct {
		ID     string
		Caller *string
		Query  string
		Status int
	}
	Searches []struct {
		ID, Caller string
		Request    searchRequest
		Pages      []struct {
			IDs          []string
			Limit        int
			ChangeBefore *searchPatch `json:"change_before"`
		}
	}
	Cursors []struct {
		ID       string
		IssuedTo *struct {
			Caller  string
			Request searchRequest
		} `json:"issued_to"`
		Cursor, Caller, Tamper string
		Request                searchRequest
		Status                 int
		ChangeFirst            *searchPatch `json:"change_first"`
		ChangeBefore           *searchPatch `json:"change_before"`
	}
}

func loadSearchVectors(t *testing.T) searchVectors {
	t.Helper()
	raw, err := os.ReadFile("testdata/sharkfin_message_search.json")
	require.NoError(t, err)
	var v searchVectors
	require.NoError(t, json.Unmarshal(raw, &v))
	require.Len(t, v.Searches, 56)
	require.NotEmpty(t, v.Cursors)
	require.NotEmpty(t, v.Statuses)
	require.NotEmpty(t, v.Tokens)
	require.NotEmpty(t, v.Matches)
	require.NotEmpty(t, v.Snippets)
	require.NotEmpty(t, v.InvalidRequests)
	return v
}

type searchChannel struct {
	UUID, Name, Type string
	DisplayName      string `json:"display_name"`
	Public, Archived bool
	Members, Denied  []string
}

type searchMessage struct {
	Channel, From, Body string
	CreatedAt           time.Time `json:"created_at"`
	Metadata            *string
	BodyFor             map[string]string `json:"body_for"`
	Indexed             *string
	Deleted, Redacted   bool
}

// searchFixture has the contract's state in a store, with the contract's IDs.
type searchFixture struct {
	t        *testing.T
	store    domain.Store
	db       *sql.DB
	postgres bool
	// indexed runs the indexer after every change; otherwise it never runs, and
	// SQLite has every message pending and Postgres no index.
	indexed  bool
	rest     *RESTHandler
	rel      *policy.Reloader
	names    map[string]string
	stored   map[string]string
	channels map[string]*searchChannel
	chIDs    map[string]int64
	messages map[string]*searchMessage
}

func searchBackends(t *testing.T, run func(t *testing.T, open func(t *testing.T) *searchFixture)) {
	for _, indexed := range []bool{false, true} {
		t.Run(fmt.Sprintf("sqlite/indexed=%t", indexed), func(t *testing.T) {
			run(t, func(t *testing.T) *searchFixture {
				path := filepath.Join(t.TempDir(), "s.db")
				s, err := sqlitetest.OpenAt(path)
				require.NoError(t, err)
				db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
				require.NoError(t, err)
				return newSearchFixture(t, s, db, false, indexed)
			})
		})
		t.Run(fmt.Sprintf("postgres/indexed=%t", indexed), func(t *testing.T) {
			dsn := os.Getenv("SHARKFIN_DB")
			if !strings.HasPrefix(dsn, "postgres") {
				t.Skip("SHARKFIN_DB is not a Postgres DSN")
			}
			run(t, func(t *testing.T) *searchFixture {
				own := postgresSchema(t, dsn)
				s, err := infra.Open(own)
				require.NoError(t, err)
				db, err := sql.Open("pgx", own)
				require.NoError(t, err)
				return newSearchFixture(t, s, db, true, indexed)
			})
		})
	}
}

func newSearchFixture(t *testing.T, store domain.Store, db *sql.DB, postgres, indexed bool) *searchFixture {
	t.Cleanup(func() { db.Close(); store.Close() })
	f := &searchFixture{
		t: t, store: store, db: db, postgres: postgres, indexed: indexed, rest: NewRESTHandler(store, NewHub(nil), nil), rel: policy.NewDynamicReloader(nil, nil),
		names: map[string]string{}, stored: map[string]string{}, channels: map[string]*searchChannel{}, chIDs: map[string]int64{}, messages: map[string]*searchMessage{},
	}
	// Roles go by the type of identity: id-4 is an agent, and id-1 a service, which
	// without emoji:use sees no custom emoji.
	require.NoError(t, store.RevokePermission(domain.RoleForIdentityType(domain.IdentityTypeAgent), "history"))
	service := domain.RoleForIdentityType(domain.IdentityTypeService)
	require.NoError(t, store.GrantPermission(service, "history"))
	require.NoError(t, store.RevokePermission(service, "emoji:use"))
	f.setPolicy()
	f.rest.SetPolicy(f.rel)
	f.index()
	return f
}

func searchIdentityType(id string) string {
	switch id {
	case "id-1":
		return domain.IdentityTypeService
	case "id-4":
		return domain.IdentityTypeAgent
	}
	return domain.IdentityTypeUser
}

func (f *searchFixture) exec(query string, args ...any) {
	f.t.Helper()
	if f.postgres {
		for i := range args {
			query = strings.Replace(query, "?", "$"+strconv.Itoa(i+1), 1)
		}
	}
	_, err := f.db.Exec(query, args...)
	require.NoError(f.t, err, query)
}

func (f *searchFixture) index() {
	f.t.Helper()
	for more := f.indexed; more; {
		var err error
		more, err = f.store.IndexMessages(context.Background())
		require.NoError(f.t, err)
	}
}

func (f *searchFixture) setPolicy() {
	rules := []map[string]any{{"channel": "general", "read": []string{"*"}}}
	for _, id := range sortedKeys(f.channels) {
		read := []string{}
		for _, who := range sortedKeys(f.names) {
			if !slices.Contains(f.channels[id].Denied, who) {
				read = append(read, "sub-"+who)
			}
		}
		rules = append(rules, map[string]any{"channel": f.channels[id].Name, "read": read})
	}
	if len(f.channels) > 0 {
		rules = rules[1:]
	}
	raw, err := json.Marshal(map[string]any{"channels": rules})
	require.NoError(f.t, err)
	pol, err := policy.Parse(raw)
	require.NoError(f.t, err)
	f.rel.SetPolicy(pol, raw)
}

func (f *searchFixture) apply(p *searchPatch) {
	f.t.Helper()
	if p == nil {
		return
	}
	decode := func(raw json.RawMessage, into any) { require.NoError(f.t, json.Unmarshal(raw, into)) }
	for _, id := range sortedKeys(p.Identities) {
		var who struct {
			Username  string
			NoHistory bool `json:"no_history"`
		}
		decode(p.Identities[id], &who)
		if f.names[id] == "" {
			typ := searchIdentityType(id)
			ident, err := f.store.UpsertIdentity("sub-"+id, who.Username, who.Username, typ, domain.RoleForIdentityType(typ))
			require.NoError(f.t, err)
			require.NoError(f.t, f.store.MarkDefaultsJoined(ident.ID)) // Only the contract's memberships.
			f.stored[id] = ident.ID
			require.Equal(f.t, who.NoHistory, typ == domain.IdentityTypeAgent)
		}
		f.names[id] = who.Username
		f.exec("UPDATE identities SET username = ? WHERE id = ?", who.Username, f.stored[id])
	}
	for _, id := range sortedKeys(p.Channels) {
		ch, known := f.channels[id]
		if !known {
			ch = &searchChannel{}
			f.channels[id] = ch
		}
		oldName := ch.Name
		// Decoding into a slice reuses it.
		ch.Members, ch.Denied = slices.Clone(ch.Members), slices.Clone(ch.Denied)
		decode(p.Channels[id], ch)
		if !known {
			if existing, err := f.store.GetChannelByName(ch.Name); err == nil {
				f.chIDs[id] = existing.ID // A new database has a channel "general".
			} else {
				f.chIDs[id], err = f.store.CreateChannel(ch.Name, ch.Public, nil, ch.Type)
				require.NoError(f.t, err)
			}
			f.exec("UPDATE channels SET uuid = ?, display_name = ? WHERE id = ?", ch.UUID, ch.DisplayName, f.chIDs[id])
			if ch.Archived {
				_, err := f.store.SetChannelArchived(f.chIDs[id], true, "bob")
				require.NoError(f.t, err)
			}
		} else if ch.Name != oldName {
			f.exec("UPDATE channels SET name = ? WHERE id = ?", ch.Name, f.chIDs[id])
			f.exec("INSERT INTO channel_aliases (alias, channel_id) VALUES (?, ?)", oldName, f.chIDs[id]) // as a rename does
		}
		f.exec("DELETE FROM channel_members WHERE channel_id = ?", f.chIDs[id])
		for _, m := range ch.Members {
			require.NoError(f.t, f.store.AddChannelMember(f.chIDs[id], f.stored[m]))
		}
	}
	if len(p.Channels) > 0 || len(p.Identities) > 0 {
		f.setPolicy()
	}
	for _, id := range sortedKeys(p.Messages) {
		m, known := f.messages[id]
		if !known {
			m = &searchMessage{}
			f.messages[id] = m
		}
		decode(p.Messages[id], m)
		n, err := strconv.ParseInt(id, 10, 64)
		require.NoError(f.t, err)
		if !known {
			body := m.Body
			if m.Indexed != nil {
				body = *m.Indexed
			}
			var at any = m.CreatedAt
			if !f.postgres {
				// The ways that SQLite databases have the time in.
				at = m.CreatedAt.Format([]string{"2006-01-02 15:04:05.999999999", "2006-01-02 15:04:05.999999999 -0700 MST", "2006-01-02T15:04:05.000Z"}[n%3])
			}
			f.exec("INSERT INTO messages (id, seq, channel_id, identity_id, body, metadata, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)", n, n, f.chIDs[m.Channel], f.stored[m.From], body, m.Metadata, at)
			f.index()
			if m.BodyFor != nil {
				start := strings.Index(m.Body, ":shipit:")
				require.Positive(f.t, start)
				f.customMedia("shipit", domain.CustomMediaEmoji)
				f.exec("INSERT INTO message_custom_emojis (message_id, start_offset, end_offset, media_id, fallback_name) VALUES (?, ?, ?, 'cm-shipit', 'shipit')", n, start, start+len(":shipit:"))
			}
		}
		body := m.Body
		if m.Redacted {
			body = ""
		}
		f.exec("UPDATE messages SET body = ? WHERE id = ?", body, n)
		if m.Deleted {
			f.exec("DELETE FROM messages WHERE id = ?", n)
		}
	}
	f.index()
}

func (f *searchFixture) customMedia(name, kind string) {
	f.t.Helper()
	require.NoError(f.t, f.store.CreateCustomMedia(&domain.CustomMedia{
		ID: "cm-" + name, Kind: kind, Scope: domain.CustomMediaScopeFort, Name: name, Width: 1, Height: 1, Bytes: 1,
		SHA256: name, ObjectKey: name, CreatedByID: f.stored["id-2"], CreatedAt: time.Now(),
	}))
}

func (f *searchFixture) get(caller, rawQuery string) *httptest.ResponseRecorder {
	f.t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/messages/search?"+rawQuery, nil)
	if caller != "" {
		name := f.names[caller]
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{ID: "sub-" + caller, Username: name, DisplayName: name, Type: searchIdentityType(caller)}))
	}
	rec := httptest.NewRecorder()
	f.rest.handleSearchMessages(rec, req)
	require.Equal(f.t, "private, no-store", rec.Header().Get("Cache-Control"))
	return rec
}

func (r searchRequest) query(limit int, cursor string) string {
	q := url.Values{}
	for name, v := range map[string]string{"q": r.Q, "channel": r.Channel, "from": r.From, "after": r.After, "before": r.Before, "cursor": cursor} {
		if v != "" {
			q.Set(name, v)
		}
	}
	if limit == 0 {
		limit = r.Limit
	}
	if limit != 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	return q.Encode()
}

// page is a search that must work. It checks what holds for every answer.
func (f *searchFixture) page(caller string, r searchRequest, limit int, cursor string) ([]string, string) {
	f.t.Helper()
	rec := f.get(caller, r.query(limit, cursor))
	require.Equal(f.t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(f.t, rec.Body.String(), `"results":[`)
	out := &sharkfinv1.SearchMessagesResponse{}
	require.NoError(f.t, wire.Unmarshal(rec.Body.Bytes(), out))
	ids := []string{}
	for _, hit := range out.Results {
		id := strconv.FormatInt(hit.Message.Id, 10)
		ids = append(ids, id)
		m := f.messages[id]
		ch := f.channels[m.Channel]
		require.Equal(f.t, ch.UUID, hit.ChannelUuid)
		require.Equal(f.t, ch.DisplayName, hit.ChannelDisplayName)
		require.Equal(f.t, ch.Name, hit.Message.Channel)
		require.Equal(f.t, ch.Type, hit.Message.ChannelType)
		require.Equal(f.t, f.names[m.From], hit.Message.From)
		require.Equal(f.t, hit.Message.Id, hit.Message.Seq)
		require.True(f.t, validSnippet(r.Q, hit.Message.Body, hit.Snippet), "%q of %q", hit.Snippet, hit.Message.Body)
	}
	return ids, out.NextCursor
}

// validSnippet checks a snippet by the contract, not by how it is made.
func validSnippet(q, body, snippet string) bool {
	text := " " + strings.Join(strings.Fields(nfc(body)), " ") + " "
	piece := snippet
	cutStart, cutEnd := false, false
	if !strings.Contains(text, " "+snippet+" ") || strings.TrimSpace(text) != snippet {
		piece, cutStart = strings.CutPrefix(piece, "…")
		piece, cutEnd = strings.CutSuffix(piece, "…")
		if !cutStart && !cutEnd {
			return false
		}
	}
	full := []rune(strings.TrimSpace(text))
	if n := len([]rune(snippet)); n > messagesearch.MaxSnippet || piece == "" {
		return false
	}
	p := []rune(piece)
	for at := 0; at+len(p) <= len(full); at++ {
		if string(full[at:at+len(p)]) != piece || (at > 0) != cutStart || (at+len(p) < len(full)) != cutEnd {
			continue
		}
		// A word of the query, whole in the text too.
		solid := func(i int) bool {
			return i >= 0 && i < len(full) && unicode.In(full[i], unicode.L, unicode.M, unicode.N)
		}
		for _, w := range messagesearch.Tokens(q) {
			n := len([]rune(w))
			for i := at; i+n <= at+len(p); i++ {
				if !solid(i-1) && !solid(i+n) && slices.Equal(messagesearch.Tokens(string(full[i:i+n])), []string{w}) {
					return true
				}
			}
		}
		for _, w := range messagesearch.Tokens(q) {
			if len([]rune(w)) > messagesearch.MaxSnippet-2 && strings.HasPrefix(w, messagesearch.Tokens(piece)[0]) {
				return true
			}
		}
	}
	return false
}

func nfc(s string) string {
	req, _ := checkSearch(&sharkfinv1.SearchMessagesRequest{Q: s})
	return req.q
}

func TestSearchVectorsText(t *testing.T) {
	v := loadSearchVectors(t)
	for _, c := range v.Tokens {
		require.Equal(t, c.Tokens, append([]string{}, messagesearch.Tokens(c.Text)...), c.ID)
	}
	for _, c := range v.Matches {
		require.Equal(t, c.Match, messagesearch.Matches(messagesearch.Tokens(c.Q), c.Body), c.ID)
	}
	for _, c := range v.Snippets {
		require.Equal(t, c.Valid, validSnippet(c.Q, c.Body, c.Snippet), c.ID)
		made := messagesearch.Snippet(messagesearch.Tokens(c.Q), c.Body)
		require.True(t, validSnippet(c.Q, c.Body, made), "%s: %q", c.ID, made)
	}
	// Every place of the word, and every length of the text around it.
	for _, unit := range []string{"x", "ab ", "é, "} {
		for before := 0; before < 300; before += 7 {
			for after := 0; after < 300; after += 7 {
				body := strings.Repeat(unit, before) + " deploy " + strings.Repeat(unit, after)
				made := messagesearch.Snippet([]string{"deploy"}, body)
				require.True(t, validSnippet("deploy", body, made), "%q of %q", made, body)
			}
		}
	}
}

func TestSearchVectorsRequests(t *testing.T) {
	v := loadSearchVectors(t)
	for _, c := range v.Requests {
		req, err := parseSearchQuery(c.Query)
		require.NoError(t, err, c.ID)
		want := &sharkfinv1.SearchMessagesRequest{}
		require.NoError(t, wire.Unmarshal(c.Body, want), c.ID)
		require.Equal(t, want.String(), req.String(), c.ID)
		s, err := checkSearch(req)
		require.NoError(t, err, c.ID)
		require.Equal(t, c.Limit, s.limit, c.ID)
	}
	for _, c := range v.InvalidRequests {
		req, err := parseSearchQuery(c.Query)
		if err == nil {
			_, err = checkSearch(req)
		}
		var refused searchRefusal
		require.ErrorAs(t, err, &refused, c.ID)
	}
}

func TestSearchVectors(t *testing.T) {
	v := loadSearchVectors(t)
	searchBackends(t, func(t *testing.T, open func(t *testing.T) *searchFixture) {
		same := open(t)
		same.apply(&v.State)
		t.Run("statuses", func(t *testing.T) {
			for _, c := range v.Statuses {
				caller := ""
				if c.Caller != nil {
					caller = *c.Caller
				}
				require.Equal(t, c.Status, same.get(caller, c.Query).Code, c.ID)
			}
			for _, c := range v.InvalidRequests {
				require.Equal(t, http.StatusBadRequest, same.get("id-1", c.Query).Code, c.ID)
			}
			empty := same.get("id-1", "q=deploy&channel=nowhere").Body.String()
			require.Equal(t, `{"results":[]}`, empty)
			for _, q := range []string{"q=deploy&channel=hidden", "q=deploy&from=nobody", "q=%3F%21", "q=deploy&from=a%00", "q=deploy&channel=a%00"} {
				require.Equal(t, empty, same.get("id-1", q).Body.String(), q)
			}
		})
		for _, c := range v.Searches {
			t.Run(c.ID, func(t *testing.T) {
				f := same
				for _, p := range c.Pages {
					if p.ChangeBefore != nil {
						f = open(t) // The change is for this case only.
						f.apply(&v.State)
						break
					}
				}
				f.t = t
				cursor := ""
				for i, p := range c.Pages {
					f.apply(p.ChangeBefore)
					var ids []string
					ids, cursor = f.page(c.Caller, c.Request, p.Limit, cursor)
					require.Equal(t, p.IDs, ids, "page %d", i)
					require.Equal(t, i < len(c.Pages)-1, cursor != "", "cursor after page %d", i)
				}
			})
		}
		for _, c := range v.Cursors {
			t.Run("cursor/"+c.ID, func(t *testing.T) {
				f := same
				if c.ChangeFirst != nil || c.ChangeBefore != nil {
					f = open(t)
					f.apply(&v.State)
				}
				f.t = t
				cursor := c.Cursor
				f.apply(c.ChangeFirst)
				if c.IssuedTo != nil {
					_, cursor = f.page(c.IssuedTo.Caller, c.IssuedTo.Request, 0, "")
					require.NotEmpty(t, cursor)
					cursor = f.tamper(c.Tamper, cursor, c.IssuedTo.Caller, c.IssuedTo.Request)
				}
				f.apply(c.ChangeBefore)
				require.Equal(t, c.Status, f.get(c.Caller, c.Request.query(0, cursor)).Code)
			})
		}
	})
}

func (f *searchFixture) tamper(how, cursor, caller string, r searchRequest) string {
	f.t.Helper()
	content, signature, ok := strings.Cut(cursor, ".")
	require.True(f.t, ok)
	s, err := checkSearch(&sharkfinv1.SearchMessagesRequest{Q: r.Q, Channel: r.Channel, From: r.From, After: r.After, Before: r.Before})
	require.NoError(f.t, err)
	key, err := secretKey(f.store, domain.SettingSearchCursorKey)
	require.NoError(f.t, err)
	require.Equal(f.t, signature, s.sign(key, f.stored[caller], content))
	switch how {
	case "":
		return cursor
	case "position":
		raw, err := json.Marshal(searchPlace{CreatedAt: time.Now(), ID: 1 << 40})
		require.NoError(f.t, err)
		return base64.RawURLEncoding.EncodeToString(raw) + "." + signature
	case "caller":
		// The content doesn't have the caller: the signature is what tells.
		return content + "." + s.sign(key, f.stored["id-2"], content)
	case "signature":
		return content + "." + strings.ToUpper(signature[:len(signature)/2]) + strings.ToLower(signature[len(signature)/2:])
	case "no-signature":
		return content
	case "truncated":
		return cursor[:len(cursor)-4]
	case "other-key":
		return content + "." + s.sign(bytes.Repeat([]byte{7}, secretKeyBytes), f.stored[caller], content)
	case "other-route":
		return decisionsCursorFor(f.t, f.stored[caller])
	}
	f.t.Fatalf("unknown tampering %q", how)
	return ""
}

func decisionsCursorFor(t *testing.T, caller string) string {
	raw, err := json.Marshal(decisionsCursor{Caller: caller, Scope: domain.DecisionsForMe, Order: domain.DecisionsOldestFirst, SentAt: "2026-12-01T09:00:00Z", ID: 9})
	require.NoError(t, err)
	return base64.RawURLEncoding.EncodeToString(raw)
}

// The index must never leave out a message that matches.
func TestSearchIndexKeepsEveryMatch(t *testing.T) {
	v := loadSearchVectors(t)
	searchBackends(t, func(t *testing.T, open func(t *testing.T) *searchFixture) {
		f := open(t)
		f.apply(&searchPatch{Identities: v.State.Identities, Channels: v.State.Channels})
		add := func(id int, body string) {
			raw, err := json.Marshal(map[string]any{"channel": "c-general", "from": "id-2", "created_at": time.Unix(int64(1_700_000_000+id), 0).UTC(), "body": body})
			require.NoError(t, err)
			f.apply(&searchPatch{Messages: map[string]json.RawMessage{strconv.Itoa(id): raw}})
		}
		bodies := map[int]string{}
		for i, c := range v.Matches {
			bodies[100+i] = c.Body
		}
		for i, body := range []string{
			"https://example.com/a?b=c me@example.com /usr/local/bin v1.2.3 1e5abc 0x1F -17 3.14",
			"ΟΔΟΣ Straße ẞ İstanbul Привет ЁЖ ǅ Ⱥ Ꭰ", "你好世界。再见 東京 한국어 ひらがな カタカナ", "שלום مرحبا नमस्ते ไทย ٣٤ x²",
			"foo—bar…baz“qux” ship🚀it ❤️ok a\u200db", "x\u0301y A\u030angstrom K Ω", "wi_12ab #general#17 (re-run)",
		} {
			bodies[200+i] = body
		}
		for _, id := range sortedKeys(func() map[string]bool {
			m := map[string]bool{}
			for id := range bodies {
				m[strconv.Itoa(id)] = true
			}
			return m
		}()) {
			n, _ := strconv.Atoi(id)
			if f.postgres || !strings.Contains(bodies[n], "\x00") {
				add(n, bodies[n])
			}
		}
		queries := []string{}
		for _, c := range v.Matches {
			queries = append(queries, c.Q)
		}
		for id := 200; id <= 206; id++ {
			for _, w := range messagesearch.Tokens(bodies[id]) {
				queries = append(queries, w, strings.ToUpper(w))
			}
		}
		for _, q := range queries {
			want := []string{}
			for id := 300; id > 0; id-- {
				if body, ok := bodies[id]; ok && messagesearch.Matches(messagesearch.Tokens(q), body) {
					want = append(want, strconv.Itoa(id))
				}
			}
			got, _ := f.page("id-1", searchRequest{Q: q, Limit: 100}, 0, "")
			require.Equal(t, want, got, q)
		}
	})
}

// Postgres can't index texts this long, but must store and find them.
func TestSearchFindsLongTexts(t *testing.T) {
	v := loadSearchVectors(t)
	searchBackends(t, func(t *testing.T, open func(t *testing.T) *searchFixture) {
		f := open(t)
		f.apply(&searchPatch{Identities: v.State.Identities, Channels: v.State.Channels})
		for id, body := range map[int]string{1: strings.Repeat("lorem ipsum ", 50_000) + "needle", 2: strings.Repeat("я", 200_000) + " needle"} {
			f.exec("INSERT INTO messages (id, seq, channel_id, identity_id, body, created_at) VALUES (?, ?, ?, ?, ?, '2026-12-01 09:00:00')", id, id, f.chIDs["c-general"], f.stored["id-2"], body)
		}
		f.index()
		rec := f.get("id-1", "q=needle")
		require.Equal(t, http.StatusOK, rec.Code)
		out := &sharkfinv1.SearchMessagesResponse{}
		require.NoError(t, wire.Unmarshal(rec.Body.Bytes(), out))
		require.Len(t, out.Results, 2)
		require.Contains(t, out.Results[0].Snippet, "needle")
	})
}

// A redacted body has words that the stored one doesn't.
func TestSearchFindsRedactedText(t *testing.T) {
	v := loadSearchVectors(t)
	searchBackends(t, func(t *testing.T, open func(t *testing.T) *searchFixture) {
		f := open(t)
		f.apply(&v.State)
		f.customMedia("wave", domain.CustomMediaSticker)
		f.apply(&searchPatch{Messages: map[string]json.RawMessage{"50": json.RawMessage(`{"channel":"c-general","from":"id-2","created_at":"2026-12-01T12:00:00Z","body":":wave:"}`)}})
		f.exec("INSERT INTO message_stickers (message_id, media_id) VALUES (50, 'cm-wave')")
		for _, c := range []struct {
			caller, q string
			ids       []string
		}{
			{"id-1", "emoji", []string{"22"}}, {"id-1", "party emoji", []string{"22"}}, {"id-1", "sticker", []string{"50"}}, {"id-1", "wave", []string{}},
			{"id-2", "emoji", []string{}}, {"id-2", "sticker", []string{}}, {"id-2", "wave", []string{"50"}},
		} {
			ids, _ := f.page(c.caller, searchRequest{Q: c.q}, 0, "")
			require.Equal(t, c.ids, ids, "%s: %s", c.caller, c.q)
		}
	})
}

// More messages than are read at once, most of which the index can't rule out.
func TestSearchReadsOn(t *testing.T) {
	v := loadSearchVectors(t)
	searchBackends(t, func(t *testing.T, open func(t *testing.T) *searchFixture) {
		f := open(t)
		f.apply(&searchPatch{Identities: v.State.Identities, Channels: v.State.Channels})
		tx, err := f.db.Begin()
		require.NoError(t, err)
		for id := 1; id <= 1500; id++ {
			body := "ไทย"
			if id%500 == 1 {
				body = "ภาษา"
			}
			_, err := tx.Exec(fmt.Sprintf("INSERT INTO messages (id, seq, channel_id, identity_id, body, created_at) VALUES (%d, %d, %d, '%s', '%s', '2026-12-01 09:00:00')", id, id, f.chIDs["c-general"], f.stored["id-2"], body))
			require.NoError(t, err)
			f.messages[strconv.Itoa(id)] = &searchMessage{Channel: "c-general", From: "id-2"}
		}
		require.NoError(t, tx.Commit())
		f.index()
		ids, cursor := f.page("id-1", searchRequest{Q: "ภาษา", Limit: 2}, 0, "")
		require.Equal(t, []string{"1001", "501"}, ids)
		ids, cursor = f.page("id-1", searchRequest{Q: "ภาษา", Limit: 2}, 0, cursor)
		require.Equal(t, []string{"1"}, ids)
		require.Empty(t, cursor)
	})
}

func TestSearchMCPAndSideEffects(t *testing.T) {
	v := loadSearchVectors(t)
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	searchBackends(t, func(t *testing.T, open func(t *testing.T) *searchFixture) {
		f := open(t)
		f.apply(&v.State)
		s := NewSharkfinMCP(f.store, NewHub(nil), nil, "test")
		s.SetPolicy(f.rel)
		require.Equal(t, "history", toolPermissions["search_messages"])
		call := func(args map[string]any) *mcp.CallToolResult {
			ctx := context.WithValue(t.Context(), usernameKey, "alice")
			ctx = context.WithValue(ctx, callerKey, auth.Identity{ID: "sub-id-1", Username: "alice", Type: domain.IdentityTypeService})
			req := mcp.CallToolRequest{}
			req.Params.Name, req.Params.Arguments = "search_messages", args
			out, err := s.handleSearchMessages(ctx, req)
			require.NoError(t, err)
			return out
		}
		text := func(r *mcp.CallToolResult) string { return r.Content[0].(mcp.TextContent).Text }
		var page struct {
			Results    []struct{ Message struct{ ID string } }
			NextCursor string `json:"next_cursor"`
		}
		require.NoError(t, json.Unmarshal([]byte(text(call(map[string]any{"q": "deploy", "limit": 2, "channel": "#private"}))), &page))
		require.Len(t, page.Results, 2)
		require.NoError(t, json.Unmarshal([]byte(text(call(map[string]any{"q": "deploy", "limit": 2}))), &page))
		rec := f.get("id-1", searchRequest{Q: "deploy"}.query(100, page.NextCursor))
		require.Equal(t, http.StatusOK, rec.Code, "a cursor is good for REST and MCP")
		require.Equal(t, `{"results":[]}`, text(call(map[string]any{"q": "deploy", "channel": "hidden"})))
		require.True(t, call(map[string]any{"q": " "}).IsError)
		require.True(t, call(map[string]any{"q": "a", "limit": 1000}).IsError)

		var cursors int
		require.NoError(t, f.db.QueryRow("SELECT COUNT(*) FROM read_cursors").Scan(&cursors))
		require.Zero(t, cursors)
		require.True(t, domain.IsSecretSetting(domain.SettingSearchCursorKey))
	})
	require.NotContains(t, logged.String(), "deploy")
}

func TestMessageIndexer(t *testing.T) {
	v := loadSearchVectors(t)
	searchBackends(t, func(t *testing.T, open func(t *testing.T) *searchFixture) {
		f := open(t)
		f.apply(&v.State)
		x := newMessageIndexer(f.store, time.Hour)
		done := "SELECT NOT EXISTS (SELECT 1 FROM message_search_pending)"
		if f.postgres {
			done = "SELECT COALESCE((SELECT indisvalid FROM pg_index WHERE indexrelid = to_regclass('idx_messages_search')), FALSE)"
		}
		require.Eventually(t, func() bool {
			var ok bool
			return f.db.QueryRow(done).Scan(&ok) == nil && ok
		}, 10*time.Second, 10*time.Millisecond)
		x.Close()
	})
}
