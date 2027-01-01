// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const liveDesignPolicy = `{
	"groups": {"super_admin": ["boss"], "human": ["ann", "bob", "eve", "max"], "agent-build": ["cad-dev", "other-dev"], "services": ["pylon", "nosy"]},
	"channels": [
		{"channel": "*", "read": ["*"], "write": ["*"]},
		{"channel": "studi[o]", "read": ["*"], "write": ["*"], "manage": ["max"]}
	],
	"sharkfin": [{"id": "previews", "principals": ["pylon", "ann", "cad-dev"], "capabilities": ["sharkfin:live_designs:check_access"]}]
}`

// liveDesignServer has the private channel studio, of the agent cad-dev and the
// people ann, bob and max. eve isn't in it.
type liveDesignServer struct {
	*twoIssuerServer
	dsn string
	who map[string]credential
	ids map[string]string
	ch  *domain.Channel
}

func startLiveDesignServer(t *testing.T, dsn string, configure ...configureServer) *liveDesignServer {
	s := &liveDesignServer{dsn: dsn, who: map[string]credential{}, ids: map[string]string{}}
	s.twoIssuerServer = startTwoIssuerServer(t, dsn, liveDesignPolicy, append([]configureServer{withMedia, func(t *testing.T, store domain.Store, _ *pkgdaemon.ServerConfig) {
		_, err := store.UpsertIdentity("sub-owner", "owner", "", "user", "user") // the first one becomes admin
		require.NoError(t, err)
	}}, configure...)...)
	for _, name := range []string{"ann", "bob", "eve", "max", "boss"} {
		token := s.internal.sign(claimsOf("sub-"+name, name))
		s.who[name] = s.as(token)
		s.ids[name] = s.identityOf(token).ID
	}
	for name, kind := range map[string]string{"cad-dev": "agent", "other-dev": "agent", "pylon": "service", "nosy": "service"} {
		s.who[name] = s.keyOf(name, kind)
		ident, err := s.store.GetIdentityByUsername(name)
		require.NoError(t, err)
		s.ids[name] = ident.ID
	}
	id, err := s.store.CreateChannel("studio", false, []string{s.ids["cad-dev"], s.ids["ann"], s.ids["bob"], s.ids["max"]}, "channel")
	require.NoError(t, err)
	s.ch, err = s.store.GetChannelByID(id)
	require.NoError(t, err)
	return s
}

// call sends a request and returns the raw answer.
func (s *liveDesignServer) call(who, method, path, body string, want int) string {
	s.t.Helper()
	code, out, err := s.who[who].do(method, path, body)
	require.NoError(s.t, err)
	require.Equal(s.t, want, code, "%s %s %s %s: %s", who, method, path, body, out)
	return out
}

// design is call for an answer with a session.
func (s *liveDesignServer) design(who, method, path, body string, want int) *sharkfinv1.LiveDesignSession {
	s.t.Helper()
	var d sharkfinv1.LiveDesignSession
	require.NoError(s.t, wire.Unmarshal([]byte(s.call(who, method, path, body, want)), &d))
	return &d
}

func (s *liveDesignServer) startPreview(who, ref string) *sharkfinv1.LiveDesignSession {
	s.t.Helper()
	return s.design(who, "POST", "/api/v1/live-designs", fmt.Sprintf(`{"channel":"studio","title":"Page","kind":"web_preview","preview_ref":%q}`, ref), 201)
}

func (s *liveDesignServer) upload(who, channel string) string {
	s.t.Helper()
	var pic bytes.Buffer
	require.NoError(s.t, png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 4, 4))))
	return s.uploadFile(who, channel, "a.png", "image/png", &pic)
}

func (s *liveDesignServer) uploadFile(who, channel, name, contentType string, file io.Reader) string {
	s.t.Helper()
	req, err := http.NewRequest("POST", "http://"+s.addr+"/api/v1/channels/"+channel+"/attachments?filename="+name, file)
	require.NoError(s.t, err)
	req.Header.Set("Authorization", "Bearer "+s.who[who].token)
	req.Header.Set("Content-Type", contentType)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(s.t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(s.t, err)
	require.Equal(s.t, 201, resp.StatusCode, string(raw))
	var out sharkfinv1.UploadAttachmentResponse
	require.NoError(s.t, wire.Unmarshal(raw, &out))
	return out.Attachment.Id
}

// removeMember takes someone out of studio. No API does that yet.
func (s *liveDesignServer) removeMember(who string) {
	s.t.Helper()
	driver, dsn := "sqlite", s.dsn+"?_pragma=busy_timeout(5000)"
	if strings.HasPrefix(s.dsn, "postgres") {
		driver, dsn = "pgx", s.dsn
	}
	db, err := sql.Open(driver, dsn)
	require.NoError(s.t, err)
	defer db.Close()
	res, err := db.Exec(fmt.Sprintf("DELETE FROM channel_members WHERE channel_id = %d AND identity_id = '%s'", s.ch.ID, s.ids[who]))
	require.NoError(s.t, err)
	n, err := res.RowsAffected()
	require.NoError(s.t, err)
	require.EqualValues(s.t, 1, n)
}

type liveDesignSocket struct {
	t    *testing.T
	conn *websocket.Conn
}

type liveDesignFrame struct {
	Type string          `json:"type"`
	Ref  string          `json:"ref"`
	D    json.RawMessage `json:"d"`
}

func (s *liveDesignServer) socket(who string) *liveDesignSocket {
	s.t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial("ws://"+s.addr+"/ws", http.Header{"Authorization": {"Bearer " + s.who[who].token}})
	require.NoError(s.t, err)
	s.t.Cleanup(func() { conn.Close() })
	c := &liveDesignSocket{s.t, conn}
	c.events() // registered once it answers
	return c
}

// events returns the live design events that arrived. The hub queues them before
// the answer to a ping that is sent after the request that caused them.
func (c *liveDesignSocket) events() []liveDesignFrame {
	c.t.Helper()
	require.NoError(c.t, c.conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"ping","ref":"drain"}`)))
	require.NoError(c.t, c.conn.SetReadDeadline(time.Now().Add(10*time.Second)))
	var out []liveDesignFrame
	for {
		var f liveDesignFrame
		require.NoError(c.t, c.conn.ReadJSON(&f))
		if f.Ref == "drain" {
			return out
		}
		if strings.HasPrefix(f.Type, "live_design.") {
			out = append(out, f)
		}
	}
}

// changed returns the only event, which must be live_design.changed.
func (c *liveDesignSocket) changed() *sharkfinv1.LiveDesignSession {
	c.t.Helper()
	got := c.events()
	require.Len(c.t, got, 1)
	require.Equal(c.t, "live_design.changed", got[0].Type)
	var ev sharkfinv1.LiveDesignChanged
	require.NoError(c.t, wire.Unmarshal(got[0].D, &ev))
	return ev.Session
}

// requireSameDesign compares the design itself: can_write is about the caller, and
// only in the answer to a GET.
func requireSameDesign(t *testing.T, want, got *sharkfinv1.LiveDesignSession) {
	t.Helper()
	want, got = proto.CloneOf(want), proto.CloneOf(got)
	want.CanWrite, got.CanWrite = false, false
	require.True(t, proto.Equal(want, got), "want %v\ngot  %v", want, got)
}

func TestLiveDesignLateRevisionCannotReplaceNewer(t *testing.T) {
	forEachDSN(t, func(t *testing.T, dsn string) {
		s := startLiveDesignServer(t, dsn)
		files := []string{s.upload("cad-dev", "studio"), s.upload("cad-dev", "studio"), s.upload("cad-dev", "studio"), s.upload("cad-dev", "studio")}
		d := s.design("cad-dev", "POST", "/api/v1/live-designs", fmt.Sprintf(`{"channel":"#studio","title":"Bracket","kind":"artifact","attachment_id":%q}`, files[0]), 201)
		require.EqualValues(t, 1, d.Revision)
		path := "/api/v1/live-designs/" + d.Id
		ann := s.socket("ann")

		// Revision 5 overtakes 3.
		newer := s.design("cad-dev", "PATCH", path, fmt.Sprintf(`{"revision":"5","title":"Thicker","attachment_id":%q}`, files[1]), 200)
		require.EqualValues(t, 5, newer.Revision)
		require.Equal(t, files[1], newer.GetAttachmentId())
		requireSameDesign(t, newer, ann.changed())
		unchanged := func(want *sharkfinv1.LiveDesignSession) {
			t.Helper()
			requireSameDesign(t, want, s.design("ann", "GET", path, "", 200))
			require.Empty(t, ann.events())
		}
		for _, late := range []string{"3", "5", "0", "-1"} {
			s.call("cad-dev", "PATCH", path, fmt.Sprintf(`{"revision":%s,"title":"Late","attachment_id":%q}`, late, files[2]), 409)
			unchanged(newer)
		}
		rows, err := s.store.GetAttachments([]string{files[2]})
		require.NoError(t, err)
		require.Equal(t, domain.AttachmentPending, rows[0].Status, "a refused file isn't shown")

		// Without a number it is the next one. Every file that was shown can be read.
		next := s.design("cad-dev", "PATCH", path, `{}`, 200)
		require.EqualValues(t, 6, next.Revision)
		require.Equal(t, "Thicker", next.Title)
		require.Equal(t, files[1], next.GetAttachmentId())
		requireSameDesign(t, next, ann.changed())
		s.call("ann", "GET", "/api/v1/attachments/"+files[0], "", 200)
		s.call("ann", "GET", "/api/v1/attachments/"+files[1], "", 200)

		// Of revisions sent at the same time, the highest stays.
		var wg sync.WaitGroup
		for i := range 12 {
			wg.Go(func() {
				_, _, _ = s.who["cad-dev"].do("PATCH", path, fmt.Sprintf(`{"revision":%d,"title":"R%d"}`, 10+i, 10+i))
			})
		}
		wg.Wait()
		last := s.design("ann", "GET", path, "", 200)
		require.EqualValues(t, 21, last.Revision)
		require.Equal(t, "R21", last.Title)
		ann.events()

		// Only the owner publishes, and nobody after the end.
		s.call("ann", "PATCH", path, `{"title":"Mine"}`, 403)
		s.call("boss", "PATCH", path, `{"title":"Mine"}`, 403)
		s.call("other-dev", "PATCH", path, `{"title":"Mine"}`, 404)
		unchanged(last)
		ended := s.design("cad-dev", "POST", path+"/end", "", 200)
		require.Equal(t, "ended", ended.Status)
		require.NotEmpty(t, ended.EndedAt)
		require.EqualValues(t, 21, ended.Revision)
		requireSameDesign(t, ended, ann.changed())
		for _, body := range []string{`{}`, `{"revision":100}`, fmt.Sprintf(`{"attachment_id":%q}`, files[3]), `{"title":"Back"}`} {
			s.call("cad-dev", "PATCH", path, body, 409)
		}
		s.call("cad-dev", "POST", path+"/end", `{}`, 409)
		unchanged(ended)

		// No number comes after the highest.
		top := s.startPreview("cad-dev", "pvw_top")
		s.design("cad-dev", "PATCH", "/api/v1/live-designs/"+top.Id, fmt.Sprintf(`{"revision":"%d"}`, int64(math.MaxInt64)), 200)
		s.call("cad-dev", "PATCH", "/api/v1/live-designs/"+top.Id, `{}`, 409)
	})
}

func TestLiveDesignErrorOnlyReachesOwner(t *testing.T) {
	forEachDSN(t, func(t *testing.T, dsn string) {
		s := startLiveDesignServer(t, dsn)
		d := s.startPreview("cad-dev", "pvw_1")
		path := "/api/v1/live-designs/" + d.Id + "/errors"
		const report = `{"revision":1,"code":"model_unreadable","message":"The model has no faces"}`

		// Nobody hears it while the owner is away.
		require.Equal(t, `{}`, s.call("ann", "POST", path, report, 202))

		owner := []*liveDesignSocket{s.socket("cad-dev"), s.socket("cad-dev")}
		others := map[string]*liveDesignSocket{}
		for _, name := range []string{"ann", "bob", "max", "eve", "boss", "other-dev"} {
			others[name] = s.socket(name)
		}
		require.Equal(t, `{"recorded":true}`, s.call("ann", "POST", path, report, 202))
		for _, c := range owner {
			got := c.events()
			require.Len(t, got, 1)
			require.Equal(t, "live_design.error", got[0].Type)
			require.JSONEq(t, fmt.Sprintf(`{"session_id":%q,"revision":"1","code":"model_unreadable","message":"The model has no faces"}`, d.Id), string(got[0].D))
		}
		for name, c := range others {
			require.Empty(t, c.events(), name)
		}

		// Whoever can't read the channel can't report, or learn that it exists.
		s.call("eve", "POST", path, report, 404)
		for _, body := range []string{`{"revision":2,"code":"x"}`, `{"code":"x"}`, `{"revision":1}`, `{"revision":1,"code":"a b"}`, `{"revision":1,"code":"x","message":"` + strings.Repeat("m", 2001) + `"}`} {
			s.call("ann", "POST", path, body, 400)
		}
		// An owner who left the channel gets nothing from it any more.
		s.removeMember("cad-dev")
		require.Equal(t, `{}`, s.call("ann", "POST", path, report, 202))
		for _, c := range owner {
			require.Empty(t, c.events())
		}
		s.call("cad-dev", "PATCH", "/api/v1/live-designs/"+d.Id, `{"title":"Still here"}`, 403)
		s.call("cad-dev", "GET", "/api/v1/live-designs/"+d.Id, "", 404)
		s.call("cad-dev", "POST", "/api/v1/live-designs/"+d.Id+"/end", "", 200)
		s.call("ann", "POST", path, report, 409)
	})
}

// checkLiveDesign asks for the access of a person and returns the status and body.
func (s *liveDesignServer) checkLiveDesign(who, body string) (int, string) {
	s.t.Helper()
	req, err := http.NewRequest("POST", "http://"+s.addr+"/api/v1/live-designs/access-check", strings.NewReader(body))
	require.NoError(s.t, err)
	if who != "" {
		req.Header.Set("Authorization", "Bearer "+s.who[who].token)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(s.t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(s.t, err)
	require.Equal(s.t, "private, no-store", resp.Header.Get("Cache-Control"), "status %d", resp.StatusCode)
	return resp.StatusCode, string(raw)
}

func TestLiveDesignChannelAccessAndEndRevokesWS(t *testing.T) {
	forEachDSN(t, func(t *testing.T, dsn string) {
		s := startLiveDesignServer(t, dsn)
		ann, bob, eve := s.socket("ann"), s.socket("bob"), s.socket("eve")
		d := s.startPreview("cad-dev", "pvw_1")
		path := "/api/v1/live-designs/" + d.Id
		const list = "/api/v1/channels/studio/live-designs"
		requireSameDesign(t, d, ann.changed())
		requireSameDesign(t, d, bob.changed())

		// Someone outside the channel can't read, write or hear it.
		require.Empty(t, eve.events())
		s.call("eve", "GET", path, "", 404)
		require.Equal(t, s.call("eve", "GET", "/api/v1/live-designs/ld_none", "", 404), s.call("eve", "GET", path, "", 404))
		s.call("eve", "GET", list, "", 403)
		s.call("eve", "PATCH", path, `{}`, 404)
		s.call("eve", "POST", path+"/end", "", 404)
		s.call("eve", "POST", "/api/v1/live-designs", `{"channel":"studio","title":"x","kind":"web_preview","preview_ref":"pvw_eve"}`, 403)

		check := func(issuer, subject, ref string) string {
			t.Helper()
			body, err := json.Marshal(map[string]string{"issuer": issuer, "subject": subject, "preview_ref": ref})
			require.NoError(t, err)
			code, out := s.checkLiveDesign("pylon", string(body))
			require.Equal(t, 200, code, out)
			return out
		}
		allowed := fmt.Sprintf(`{"allowed":true,"status":"live","session_id":%q}`, d.Id)
		require.JSONEq(t, allowed, check(s.internal.URL, "sub-ann", "pvw_1"))
		require.JSONEq(t, allowed, check(s.internal.URL, "sub-bob", "pvw_1"))

		// Every no is the same.
		for name, q := range map[string][3]string{
			"not in the channel":   {s.internal.URL, "sub-eve", "pvw_1"},
			"super admin outside":  {s.internal.URL, "sub-boss", "pvw_1"},
			"unknown subject":      {s.internal.URL, "sub-nobody", "pvw_1"},
			"other issuer":         {s.testers.URL, "sub-ann", "pvw_1"},
			"unknown issuer":       {"https://id.example.com", "sub-ann", "pvw_1"},
			"issuer with a slash":  {s.internal.URL + "/", "sub-ann", "pvw_1"},
			"identity ID":          {s.internal.URL, s.ids["ann"], "pvw_1"},
			"username":             {s.internal.URL, "ann", "pvw_1"},
			"agent":                {s.internal.URL, "key:cad-dev", "pvw_1"},
			"unknown preview":      {s.internal.URL, "sub-ann", "pvw_2"},
			"session ID as a ref":  {s.internal.URL, "sub-ann", d.Id},
			"address as a preview": {s.internal.URL, "sub-ann", "https://example.com/"},
		} {
			require.Equal(t, `{}`, check(q[0], q[1], q[2]), name)
		}

		// Only a service with the grant may ask. The others get the same answer to anything.
		valid := fmt.Sprintf(`{"issuer":%q,"subject":"sub-ann","preview_ref":"pvw_1"}`, s.internal.URL)
		for who, want := range map[string]int{"": 401, "nosy": 403, "ann": 403, "cad-dev": 403, "boss": 403} {
			code, out := s.checkLiveDesign(who, valid)
			require.Equal(t, want, code, "%s: %s", who, out)
			again, same := s.checkLiveDesign(who, `{`)
			require.Equal(t, []any{code, out}, []any{again, same}, who)
		}
		for _, body := range []string{`{`, `{}`, strings.Replace(valid, "sub-ann", "", 1), strings.Replace(valid, "pvw_1", "", 1), strings.Replace(valid, "{", `{"identity_id":"x",`, 1)} {
			code, out := s.checkLiveDesign("pylon", body)
			require.Equal(t, 400, code, "%s: %s", body, out)
		}

		// Out of the channel, its events and its previews stop.
		s.removeMember("bob")
		next := s.design("cad-dev", "PATCH", path, `{"preview_ref":"pvw_2"}`, 200)
		requireSameDesign(t, next, ann.changed())
		require.Empty(t, bob.events())
		s.call("bob", "GET", path, "", 404)
		require.Equal(t, `{}`, check(s.internal.URL, "sub-bob", "pvw_2"))
		require.JSONEq(t, allowed, check(s.internal.URL, "sub-ann", "pvw_2"))
		require.Equal(t, `{}`, check(s.internal.URL, "sub-ann", "pvw_1"), "a replaced preview")

		// A member who isn't an admin can't end it; whoever manages the channel can.
		s.call("ann", "POST", path+"/end", "", 403)
		still := s.upload("max", "studio")
		ended := s.design("max", "POST", path+"/end", fmt.Sprintf(`{"ended_snapshot_attachment_id":%q}`, still), 200)
		require.Equal(t, still, ended.EndedSnapshotAttachmentId)
		requireSameDesign(t, ended, ann.changed())
		require.Empty(t, bob.events())
		require.Empty(t, eve.events())
		require.Equal(t, `{}`, check(s.internal.URL, "sub-ann", "pvw_2"))
		s.call("ann", "GET", "/api/v1/attachments/"+still, "", 200)

		// Live ones first, then ended ones, the last updated first.
		a, b := s.startPreview("cad-dev", "pvw_a"), s.startPreview("ann", "pvw_b")
		s.call("cad-dev", "PATCH", "/api/v1/live-designs/"+a.Id, `{}`, 200)
		c := s.startPreview("cad-dev", "pvw_c")
		s.call("boss", "POST", "/api/v1/live-designs/"+c.Id+"/end", "", 200)
		var got sharkfinv1.ListLiveDesignsResponse
		require.NoError(t, wire.Unmarshal([]byte(s.call("ann", "GET", list, "", 200)), &got))
		var order []string
		for _, d := range got.Sessions {
			order = append(order, d.Id)
		}
		require.Equal(t, []string{a.Id, b.Id, c.Id, d.Id}, order)
	})
}

func TestLiveDesignSources(t *testing.T) {
	forEachDSN(t, func(t *testing.T, dsn string) {
		s := startLiveDesignServer(t, dsn)
		_, err := s.store.CreateChannel("elsewhere", false, []string{s.ids["cad-dev"]}, "channel")
		require.NoError(t, err)
		mine, theirs, other := s.upload("cad-dev", "studio"), s.upload("ann", "studio"), s.upload("cad-dev", "elsewhere")
		start := func(body string, want int) string {
			t.Helper()
			return s.call("cad-dev", "POST", "/api/v1/live-designs", strings.Replace(body, "{", `{"channel":"studio","title":"T",`, 1), want)
		}
		for name, body := range map[string]string{
			"no kind":              `{"preview_ref":"p"}`,
			"unknown kind":         `{"kind":"video","preview_ref":"p"}`,
			"no attachment":        `{"kind":"artifact"}`,
			"no preview":           `{"kind":"cad_live"}`,
			"both":                 fmt.Sprintf(`{"kind":"artifact","attachment_id":%q,"preview_ref":"p"}`, mine),
			"preview of artifact":  `{"kind":"artifact","preview_ref":"p"}`,
			"file of a preview":    fmt.Sprintf(`{"kind":"web_preview","attachment_id":%q}`, mine),
			"address":              `{"kind":"web_preview","preview_ref":"https://example.com/x"}`,
			"host":                 `{"kind":"web_preview","preview_ref":"example.com"}`,
			"signed token":         `{"kind":"web_preview","preview_ref":"aaaa.bbbb.cccc"}`,
			"key":                  `{"kind":"web_preview","preview_ref":"sfk_0123456789"}`,
			"unknown field":        `{"kind":"web_preview","preview_ref":"p","preview_url":"https://example.com"}`,
			"someone else's file":  fmt.Sprintf(`{"kind":"artifact","attachment_id":%q}`, theirs),
			"file of elsewhere":    fmt.Sprintf(`{"kind":"artifact","attachment_id":%q}`, other),
			"file that isn't":      `{"kind":"artifact","attachment_id":"att_00000000000000000000000000000001"}`,
			"not an attachment ID": `{"kind":"artifact","attachment_id":"/media/x?sig=1"}`,
		} {
			t.Log(name)
			start(body, 400)
		}
		s.call("cad-dev", "POST", "/api/v1/live-designs", `{"channel":"studio","title":" ","kind":"web_preview","preview_ref":"p"}`, 400)
		s.call("cad-dev", "POST", "/api/v1/live-designs", `{"channel":"nowhere","title":"T","kind":"web_preview","preview_ref":"p"}`, 404)
		before, err := s.store.GetMessages(s.ch.ID, nil, nil, 50, nil)
		require.NoError(t, err)
		require.Empty(t, before, "a refused start posts nothing")

		// The message carries the file and the reference to the design.
		var d sharkfinv1.LiveDesignSession
		require.NoError(t, wire.Unmarshal([]byte(start(fmt.Sprintf(`{"kind":"artifact","attachment_id":%q,"message_body":"First version"}`, mine), 201)), &d))
		require.Equal(t, s.ids["cad-dev"], d.OwnerIdentityId)
		require.Equal(t, s.ch.UUID, d.ChannelId)
		require.Equal(t, "agent", d.OwnerType)
		msg, err := s.store.GetMessageByID(d.MessageId)
		require.NoError(t, err)
		require.Equal(t, "First version", msg.Body)
		require.Contains(t, *msg.Metadata, fmt.Sprintf(`"live_design":{"session_id":%q}`, d.Id))
		require.Len(t, msg.Attachments, 1)
		require.Equal(t, mine, msg.Attachments[0].ID)
		s.call("ann", "POST", "/api/v1/channels/studio/messages", fmt.Sprintf(`{"body":"x","metadata":{"live_design":{"session_id":%q}}}`, d.Id), 400)

		// A source of the other kind is refused, also in a revision.
		path := "/api/v1/live-designs/" + d.Id
		for _, body := range []string{`{"preview_ref":"p"}`, `{"attachment_id":""}`, `{"title":""}`, fmt.Sprintf(`{"attachment_id":%q}`, other), fmt.Sprintf(`{"attachment_id":%q}`, theirs)} {
			s.call("cad-dev", "PATCH", path, body, 400)
		}
		s.call("cad-dev", "POST", path+"/end", fmt.Sprintf(`{"ended_snapshot_attachment_id":%q}`, mine), 400)

		// Both kinds of preview can leave a last picture: the ender's own, of this channel.
		text := s.uploadFile("cad-dev", "studio", "a.txt", "text/plain", strings.NewReader("not a picture"))
		for _, kind := range []string{"web_preview", "cad_live"} {
			p := s.design("cad-dev", "POST", "/api/v1/live-designs", fmt.Sprintf(`{"channel":"studio","title":"T","kind":%q,"preview_ref":%q}`, kind, "pvw_end_"+kind), 201)
			path := "/api/v1/live-designs/" + p.Id
			for _, id := range []string{text, theirs, other} {
				s.call("cad-dev", "POST", path+"/end", fmt.Sprintf(`{"ended_snapshot_attachment_id":%q}`, id), 400)
			}
			require.Equal(t, "live", s.design("cad-dev", "GET", path, "", 200).Status, "a refused end changes nothing")
			ended := s.design("cad-dev", "POST", path+"/end", fmt.Sprintf(`{"ended_snapshot_attachment_id":%q}`, mine), 200)
			require.Equal(t, mine, ended.EndedSnapshotAttachmentId, kind)
			requireSameDesign(t, ended, s.design("cad-dev", "GET", path, "", 200))
		}

		// A preview belongs to one design, also after its end.
		p := s.startPreview("cad-dev", "pvw_1")
		start(`{"kind":"cad_live","preview_ref":"pvw_1"}`, 409)
		s.call("cad-dev", "POST", "/api/v1/live-designs/"+p.Id+"/end", "", 200)
		start(`{"kind":"cad_live","preview_ref":"pvw_1"}`, 409)
		msgs, err := s.store.GetMessages(s.ch.ID, nil, nil, 50, nil)
		require.NoError(t, err)
		require.Len(t, msgs, 4, "a refused start posts nothing")

		// A restore into this server starts by deleting everything.
		require.NoError(t, s.store.(domain.BackupStore).WipeAll())
		_, err = s.store.GetLiveDesign(d.Id)
		require.ErrorIs(t, err, domain.ErrLiveDesignNotFound)
	})
}
