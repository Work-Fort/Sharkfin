// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra"
	"github.com/Work-Fort/sharkfin/pkg/media"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// teamByUsername puts users in teams by ID.
type teamByUsername map[string]string

func (m teamByUsername) InTeam(string, string, string) bool { return false }
func (m teamByUsername) InTeamID(id, _, username string) bool {
	return id != "" && m[username] == id
}
func (m teamByUsername) ShareTeam(_, a, _, b string) bool { return m[a] != "" && m[a] == m[b] }

// profileEnv has the people sam, ana, boss (admin) and root (super admin) and
// the agent bot. sam is in team t1, ana in t2. The hub's clock only moves with
// pass.
type profileEnv struct {
	t      *testing.T
	store  domain.Store
	hub    *Hub
	rest   *RESTHandler
	srv    *httptest.Server
	ids    map[string]*domain.Identity
	offset atomic.Int64
}

func profileBackends(t *testing.T, blobs func(t *testing.T) media.Store, run func(t *testing.T, e *profileEnv)) {
	start := func(t *testing.T, dsn string) {
		store, err := infra.Open(dsn)
		require.NoError(t, err)
		t.Cleanup(func() { store.Close() })
		e := &profileEnv{t: t, store: store, hub: NewHub(nil), ids: map[string]*domain.Identity{}}
		for name, role := range map[string]string{"sam": "user", "ana": "user", "boss": "admin", "root": "super_admin", "bot": "agent"} {
			typ := "user"
			if name == "bot" {
				typ = "agent"
			}
			_, err := store.UpsertIdentity("uuid-"+name, name, name, typ, role)
			require.NoError(t, err)
			require.NoError(t, store.SetUserRole(name, role))
			e.ids[name], err = store.GetIdentityByUsername(name)
			require.NoError(t, err)
		}
		pol := policy.NewDynamicReloader(nil, nil)
		pol.SetTeams(teamByUsername{"sam": "t1", "ana": "t2"})
		base := time.Now()
		e.hub.now = func() time.Time { return base.Add(time.Duration(e.offset.Load())) }
		e.hub.startedAt = base.Add(-time.Hour)
		e.hub.SetPolicy(pol)
		e.hub.SetDirectory(store)
		presence := NewPresenceHandler(20 * time.Second)
		presence.SetHub(e.hub)
		ws := NewWSHandler(store, e.hub, presence, 20*time.Second, "test")
		ws.SetPolicy(pol)
		e.rest = NewRESTHandler(store, e.hub, nil)
		e.rest.SetPolicy(pol)
		e.rest.SetPresence(presence)
		if blobs != nil {
			svc, err := NewMediaService(store, MediaConfig{Store: blobs(t), S3Proxy: true})
			require.NoError(t, err)
			e.rest.SetMedia(svc)
		}
		mux := http.NewServeMux()
		mux.Handle("GET /ws", ws)
		for pattern, h := range map[string]http.HandlerFunc{
			"PUT /api/v1/me/avatar": e.rest.handlePutMyAvatar, "DELETE /api/v1/me/avatar": e.rest.handleDeleteMyAvatar,
			"GET /api/v1/avatars/{avatar_ref}": e.rest.handleGetAvatar,
			"GET /api/v1/me/status":            e.rest.handleGetMyStatus, "PUT /api/v1/me/status": e.rest.handleSetMyStatus,
			"DELETE /api/v1/me/status": e.rest.handleDeleteMyStatus, "GET /api/v1/auto-away-policy": e.rest.handleGetAutoAwayPolicy,
			"PUT /api/v1/auto-away-policy": e.rest.handleSetAutoAwayPolicy, "GET /api/v1/me/auto-away": e.rest.handleGetMyAutoAway,
			"PUT /api/v1/me/auto-away": e.rest.handleSetMyAutoAway, "PUT /api/v1/me/state": e.rest.handleSetMyState,
			"GET /api/v1/presence": e.rest.handleListPresence, "GET /api/v1/presence/{target}": e.rest.handleGetPresence,
			"GET /api/v1/handles/{slug}": e.rest.handleGetHandle,
			"GET /api/v1/me/preferences": e.rest.handleGetMyPreferences, "PATCH /api/v1/me/preferences": e.rest.handleUpdateMyPreferences,
		} {
			mux.HandleFunc(pattern, h)
		}
		e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if name := r.Header.Get("Test-User"); name != "" {
				id := auth.Identity{ID: "uuid-" + name, Username: name, DisplayName: name, Type: e.ids[name].Type}
				r = r.WithContext(auth.ContextWithIdentity(r.Context(), id))
			}
			mux.ServeHTTP(w, r)
		}))
		t.Cleanup(e.srv.Close)
		run(t, e)
	}
	t.Run("sqlite", func(t *testing.T) { start(t, t.TempDir()+"/sharkfin.db") })
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("SHARKFIN_DB")
		if !strings.HasPrefix(dsn, "postgres") {
			t.Skip("SHARKFIN_DB is not a Postgres DSN")
		}
		start(t, postgresSchema(t, dsn))
	})
}

// pass moves the hub's clock and does what the sweeper does.
func (e *profileEnv) pass(d time.Duration) {
	e.offset.Add(int64(d))
	e.hub.refreshAll()
}

func (e *profileEnv) do(user, method, path, contentType string, body []byte) (*http.Response, []byte) {
	e.t.Helper()
	req, err := http.NewRequest(method, e.srv.URL+path, bytes.NewReader(body))
	require.NoError(e.t, err)
	req.Header.Set("Test-User", user)
	req.Header.Set("Content-Type", contentType)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	require.NoError(e.t, err)
	defer res.Body.Close()
	out, err := io.ReadAll(res.Body)
	require.NoError(e.t, err)
	return res, out
}

// call sends a JSON request that must be answered with status.
func (e *profileEnv) call(user, method, path, body string, status int, out proto.Message) string {
	e.t.Helper()
	res, raw := e.do(user, method, path, "application/json", []byte(body))
	require.Equal(e.t, status, res.StatusCode, "%s", raw)
	if out != nil {
		requireProtoAnswer(e.t, raw, out)
	}
	return string(raw)
}

func (e *profileEnv) upload(user, contentType string, file []byte) (*http.Response, []byte) {
	e.t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	part, err := mw.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {`form-data; name="file"; filename="me"`}, "Content-Type": {contentType},
	})
	require.NoError(e.t, err)
	_, _ = part.Write(file)
	require.NoError(e.t, mw.Close())
	return e.do(user, http.MethodPut, "/api/v1/me/avatar", mw.FormDataContentType(), b.Bytes())
}

func (e *profileEnv) setAvatar(user, contentType string, file []byte) string {
	e.t.Helper()
	res, raw := e.upload(user, contentType, file)
	require.Equal(e.t, http.StatusOK, res.StatusCode, "%s", raw)
	var out sharkfinv1.MyAvatarResponse
	requireProtoAnswer(e.t, raw, &out)
	require.Regexp(e.t, `^av_[0-9a-f]{32}$`, out.AvatarRef)
	return out.AvatarRef
}

func (e *profileEnv) dial(user, query string) *websocket.Conn {
	e.t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial(wsURL(e.srv)+"/ws"+query, http.Header{"Test-User": {user}})
	require.NoError(e.t, err)
	e.t.Cleanup(func() { conn.Close() })
	e.events(conn) // it is registered once it answers
	return conn
}

func (e *profileEnv) hangUp(user string, conn *websocket.Conn) {
	e.t.Helper()
	before := e.hub.PresenceSnapshot(user, false).Connections.WS
	conn.Close()
	require.Eventually(e.t, func() bool { return e.hub.PresenceSnapshot(user, false).Connections.WS < before }, 5*time.Second, 2*time.Millisecond)
}

// events returns what the connection got until now.
func (e *profileEnv) events(conn *websocket.Conn) (out []wsEnvelope) {
	e.t.Helper()
	require.NoError(e.t, conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"ping","ref":"events"}`)))
	for {
		env := readWSEnvelope(e.t, conn)
		if env.Ref == "events" {
			return out
		}
		out = append(out, env)
	}
}

// told returns the presence events about user, as "status state", and the
// user_profile.updated events, as JSON.
func (e *profileEnv) told(conn *websocket.Conn, user string) (presence, profile []string) {
	e.t.Helper()
	for _, env := range e.events(conn) {
		d, _ := env.D.(map[string]any)
		raw, _ := json.Marshal(d)
		require.NotContains(e.t, string(raw), "appear_offline")
		if d["username"] != user {
			continue
		}
		switch env.Type {
		case "presence":
			s, _ := d["status"].(string)
			if state, ok := d["state"].(string); ok {
				s += " " + state
			}
			presence = append(presence, s)
		case eventUserProfileUpdated:
			profile = append(profile, string(raw))
		}
	}
	return presence, profile
}

func (e *profileEnv) input(conn *websocket.Conn) bool {
	e.t.Helper()
	res := wsReq(e.t, conn, "ui_activity", map[string]any{}, "input")
	require.NotNil(e.t, res.OK)
	return *res.OK
}

func (e *profileEnv) see(reader, user string) *sharkfinv1.UserPresence {
	e.t.Helper()
	var out sharkfinv1.UserPresence
	raw := e.call(reader, http.MethodGet, "/api/v1/presence/"+user, "", http.StatusOK, &out)
	require.NotContains(e.t, raw, "appear_offline")
	return &out
}

func (e *profileEnv) userList(conn *websocket.Conn, user string) *sharkfinv1.ChatUser {
	e.t.Helper()
	raw, _ := json.Marshal(wsReq(e.t, conn, "user_list", map[string]any{}, "users").D)
	require.NotContains(e.t, string(raw), "appear_offline")
	for _, u := range decodeUserList(e.t, string(raw)) {
		if u.Username == user {
			return u
		}
	}
	e.t.Fatalf("%s is not in user_list", user)
	return nil
}

func (e *profileEnv) emoji(name, team string) *domain.CustomMedia {
	e.t.Helper()
	m := &domain.CustomMedia{ID: domain.NewCustomMediaID(), Kind: domain.CustomMediaEmoji, Scope: domain.CustomMediaScopeFort, Name: name,
		AltText: name, Width: 1, Height: 1, Bytes: 1, SHA256: "x", ObjectKey: "custom-media/" + name, CreatedByID: e.ids["root"].ID}
	if team != "" {
		m.Scope, m.TeamID = domain.CustomMediaScopeTeam, team
	}
	require.NoError(e.t, e.store.CreateCustomMedia(m))
	return m
}

// photo is a JPEG with a location in its EXIF data, taken with the camera
// rotated: upright, its left half is red.
func photo(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 32))
	for y := range 32 {
		for x := range 64 {
			img.Set(x, y, color.RGBA{B: 255, A: 255})
			if y >= 16 {
				img.Set(x, y, color.RGBA{R: 255, A: 255})
			}
		}
	}
	var b bytes.Buffer
	require.NoError(t, jpeg.Encode(&b, img, nil))
	exif := []byte("Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00SECRET-GPS 48.8584N 2.2945E")
	head := binary.BigEndian.AppendUint16([]byte{0xff, 0xd8, 0xff, 0xe1}, uint16(len(exif)+2))
	return append(append(head, exif...), b.Bytes()[2:]...)
}

func pngOf(t *testing.T, w, h int, c color.Color) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, img))
	return b.Bytes()
}

func TestAvatarSelfOnlyReplaceRemoveAndRefresh(t *testing.T) {
	var blobs *memStore
	s3 := func(*testing.T) media.Store { blobs = newMemStore(); return presigningMemStore{blobs} }
	profileBackends(t, s3, func(t *testing.T, e *profileEnv) {
		ana := e.dial("ana", "")
		first := e.setAvatar("sam", "image/jpeg", photo(t))
		_, profile := e.told(ana, "sam")
		require.Len(t, profile, 1)
		require.JSONEq(t, `{"username":"sam","avatar_ref":"`+first+`"}`, profile[0])
		require.Equal(t, first, e.see("ana", "sam").AvatarRef)
		require.Equal(t, first, e.userList(ana, "sam").AvatarRef)

		// Only the pixels are left, turned upright.
		stored := blobs.blobs["avatars/"+first]
		require.NotEmpty(t, stored)
		require.NotContains(t, string(stored), "Exif")
		require.NotContains(t, string(stored), "SECRET")
		img, err := jpeg.Decode(bytes.NewReader(stored))
		require.NoError(t, err)
		require.Equal(t, image.Pt(32, 64), img.Bounds().Size())
		r, _, b, _ := img.At(4, 32).RGBA()
		require.True(t, r > 0xe000 && b < 0x2000, "the left half is red")

		// Every read redirects straight to the storage, even with S3Proxy.
		for range 2 {
			res, body := e.do("ana", http.MethodGet, "/api/v1/avatars/"+first, "", nil)
			require.Equal(t, http.StatusFound, res.StatusCode)
			require.Equal(t, "https://cdn.example.test/avatars/"+first, res.Header.Get("Location"))
			require.Equal(t, "no-store", res.Header.Get("Cache-Control"))
			require.Empty(t, body)
		}
		res, _ := e.do("", http.MethodGet, "/api/v1/avatars/"+first, "", nil)
		require.Equal(t, http.StatusUnauthorized, res.StatusCode)

		// Not images, whatever they say they are.
		svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
		html := []byte(`<!DOCTYPE html><html><script>alert(1)</script></html>`)
		valid := pngOf(t, 8, 8, color.NRGBA{G: 255, A: 255})
		for name, up := range map[string]struct {
			contentType string
			file        []byte
			status      int
		}{
			"svg": {"image/svg+xml", svg, 415}, "svg as png": {"image/png", svg, 415}, "html": {"text/html", html, 415},
			"html as png": {"image/png", html, 415}, "png as svg": {"image/svg+xml", valid, 415}, "cut off": {"image/png", valid[:40], 415},
			"too wide": {"image/png", pngOf(t, media.AvatarMaxDimension+1, 1, color.Black), 400},
			"too big":  {"image/png", append(bytes.Clone(valid), make([]byte, media.AvatarMaxBytes)...), 413},
		} {
			res, raw := e.upload("sam", up.contentType, up.file)
			require.Equal(t, up.status, res.StatusCode, "%s: %s", name, raw)
		}
		require.Equal(t, first, e.see("ana", "sam").AvatarRef)
		require.Len(t, blobs.blobs, 1)

		// A new one replaces the file. Transparency and size limits hold.
		second := e.setAvatar("sam", "image/png", append(pngOf(t, 1024, 256, color.NRGBA{R: 255, A: 128}), "TRAILING"...))
		require.NotEqual(t, first, second)
		require.Len(t, blobs.blobs, 1)
		require.NotContains(t, string(blobs.blobs["avatars/"+second]), "TRAILING")
		cfg, err := png.DecodeConfig(bytes.NewReader(blobs.blobs["avatars/"+second]))
		require.NoError(t, err)
		require.Equal(t, []int{512, 128}, []int{cfg.Width, cfg.Height})
		res, _ = e.do("ana", http.MethodGet, "/api/v1/avatars/"+first, "", nil)
		require.Equal(t, http.StatusNotFound, res.StatusCode)

		// Removing is about the caller only.
		e.call("ana", http.MethodDelete, "/api/v1/me/avatar", "", http.StatusNoContent, nil)
		require.Equal(t, second, e.see("ana", "sam").AvatarRef)
		e.events(ana)
		e.call("sam", http.MethodDelete, "/api/v1/me/avatar", "", http.StatusNoContent, nil)
		_, profile = e.told(ana, "sam")
		require.Equal(t, []string{`{"username":"sam"}`}, profile)
		require.Empty(t, blobs.blobs)
		require.Empty(t, e.see("ana", "sam").AvatarRef)
		res, _ = e.do("sam", http.MethodGet, "/api/v1/avatars/"+second, "", nil)
		require.Equal(t, http.StatusNotFound, res.StatusCode)
	})
}

func TestEmbeddedAvatarWithoutS3(t *testing.T) {
	local := func(t *testing.T) media.Store {
		s, err := media.NewFSStore(t.TempDir())
		require.NoError(t, err)
		return s
	}
	profileBackends(t, local, func(t *testing.T, e *profileEnv) {
		ref := e.setAvatar("sam", "image/png", pngOf(t, 8, 8, color.NRGBA{G: 255, A: 100}))
		res, body := e.do("ana", http.MethodGet, "/api/v1/avatars/"+ref, "", nil)
		require.Equal(t, http.StatusOK, res.StatusCode, "%s", body)
		require.Equal(t, "image/png", res.Header.Get("Content-Type"))
		require.Equal(t, "nosniff", res.Header.Get("X-Content-Type-Options"))
		require.Equal(t, "private, no-cache", res.Header.Get("Cache-Control"))
		_, err := png.Decode(bytes.NewReader(body))
		require.NoError(t, err)
		res, _ = e.do("", http.MethodGet, "/api/v1/avatars/"+ref, "", nil)
		require.Equal(t, http.StatusUnauthorized, res.StatusCode)

		e.call("sam", http.MethodDelete, "/api/v1/me/avatar", "", http.StatusNoContent, nil)
		_, err = e.rest.media.cfg.Store.(media.SeekOpener).Open(t.Context(), "avatars/"+ref)
		require.ErrorIs(t, err, media.ErrNotFound)
	})
}

// requireOffline checks that sam looks to ana as someone who isn't connected.
func (e *profileEnv) requireOffline(ana *websocket.Conn, offline bool) {
	t := e.t
	t.Helper()
	p, u := e.see("ana", "sam"), e.userList(ana, "sam")
	require.Equal(t, !offline, p.Online)
	require.Equal(t, !offline, u.Online)
	var list sharkfinv1.ListUserPresenceResponse
	e.call("ana", http.MethodGet, "/api/v1/presence?online=true", "", http.StatusOK, &list)
	online := false
	for _, u := range list.Users {
		online = online || u.Username == "sam"
	}
	require.Equal(t, !offline, online)
	if offline {
		for _, s := range []string{p.State, p.WorkItem, u.State, u.WorkItem} {
			require.Empty(t, s)
		}
		require.Nil(t, p.LastSeen)
		require.Nil(t, u.LastSeen)
		require.True(t, proto.Equal(&sharkfinv1.PresenceConnections{}, p.Connections))
	}
}

func TestAppearOfflineMasksPresenceNotDelivery(t *testing.T) {
	profileBackends(t, nil, func(t *testing.T, e *profileEnv) {
		ana, sam := e.dial("ana", ""), e.dial("sam", "")
		require.True(t, e.input(sam))
		e.requireOffline(ana, false)
		e.events(ana)

		var mine sharkfinv1.MyStatus
		e.call("sam", http.MethodPut, "/api/v1/me/status", `{"appear_offline":true}`, http.StatusOK, &mine)
		require.True(t, mine.AppearOffline)
		require.Nil(t, mine.Status)
		presence, profile := e.told(ana, "sam")
		require.Equal(t, []string{"offline"}, presence)
		require.Empty(t, profile, "it would tell that sam did something")
		e.requireOffline(ana, true)

		// Nothing sam does shows, and sam sees the truth.
		e.call("sam", http.MethodPut, "/api/v1/me/state", `{"state":"working","work_item":"wi_1"}`, http.StatusOK, nil)
		e.call("sam", http.MethodPut, "/api/v1/me/status", `{"appear_offline":true}`, http.StatusOK, nil)
		require.True(t, e.input(sam))
		second := e.dial("sam", "")
		e.hangUp("sam", second)
		e.hangUp("sam", sam)
		sam = e.dial("sam", "")
		e.pass(time.Hour)
		require.True(t, e.input(sam))
		presence, _ = e.told(ana, "sam")
		require.Empty(t, presence)
		e.requireOffline(ana, true)
		require.True(t, e.see("sam", "sam").Online)
		require.True(t, e.userList(sam, "sam").Online)

		// Messages still arrive, and sam counts as listening for deliveries.
		_, err := e.store.CreateChannel("eng", true, []string{e.ids["sam"].ID, e.ids["ana"].ID}, "channel")
		require.NoError(t, err)
		require.True(t, *wsReq(t, ana, "send_message", map[string]any{"channel": "eng", "body": "hi @sam"}, "m").OK)
		require.Contains(t, wsData(t, readNewMessage(t, sam).D), "hi @sam")
		require.True(t, e.rest.handles().listening("sam"))

		// The holder of a handle: a person's presence is hidden, an agent's isn't.
		for user, online := range map[string]bool{"sam": false, "bot": true} {
			e.dial(user, "")
			_, _, err = e.store.ClaimHandle(user+"-handle", e.ids[user].ID)
			require.NoError(t, err)
			var handle sharkfinv1.Handle
			e.call("ana", http.MethodGet, "/api/v1/handles/"+user+"-handle", "", http.StatusOK, &handle)
			require.Equal(t, user, handle.Holder)
			require.Equal(t, online, handle.HolderOnline)
		}

		// A new status, without appear_offline, doesn't end it; false does.
		e.events(ana)
		e.call("sam", http.MethodPut, "/api/v1/me/status", `{"text":"Focus"}`, http.StatusOK, &mine)
		require.True(t, mine.AppearOffline)
		presence, profile = e.told(ana, "sam")
		require.Empty(t, presence)
		require.Equal(t, []string{`{"status":{"text":"Focus"},"username":"sam"}`}, profile)
		e.requireOffline(ana, true)
		require.Equal(t, "Focus", e.see("ana", "sam").Status.GetText())
		e.call("sam", http.MethodPut, "/api/v1/me/status", `{"text":"Focus","appear_offline":false}`, http.StatusOK, &mine)
		require.False(t, mine.AppearOffline)
		presence, _ = e.told(ana, "sam")
		require.Len(t, presence, 1)
		require.True(t, strings.HasPrefix(presence[0], "online"))
		e.requireOffline(ana, false)
	})
}

func TestStatusExpiryAcrossReconnectAndWorkerPresence(t *testing.T) {
	profileBackends(t, nil, func(t *testing.T, e *profileEnv) {
		team, fort, other := e.emoji("ship", "t1"), e.emoji("fort", ""), e.emoji("theirs", "t2")
		ana, sam := e.dial("ana", ""), e.dial("sam", "")
		set := func(req *sharkfinv1.SetMyStatusRequest, status int) *sharkfinv1.MyStatus {
			t.Helper()
			raw, err := json.Marshal(clientValue(req))
			require.NoError(t, err)
			out := &sharkfinv1.MyStatus{}
			if status != http.StatusOK {
				e.call("sam", http.MethodPut, "/api/v1/me/status", string(raw), status, nil)
				return nil
			}
			e.call("sam", http.MethodPut, "/api/v1/me/status", string(raw), status, out)
			return out
		}
		hide, soon := true, timestamppb.New(time.Now().Add(time.Hour).Truncate(time.Second))
		for _, bad := range []*sharkfinv1.SetMyStatusRequest{
			{Emoji: "🎧", CustomEmojiId: fort.ID},
			{Text: "x", ExpiresAt: timestamppb.New(time.Now().Add(-time.Second))},
			{Text: strings.Repeat("é", 101)}, {Text: "a\nb"}, {Emoji: "smile"},
		} {
			set(bad, http.StatusBadRequest)
		}
		// Another team's emoji looks like one that doesn't exist.
		set(&sharkfinv1.SetMyStatusRequest{CustomEmojiId: other.ID}, http.StatusNotFound)
		set(&sharkfinv1.SetMyStatusRequest{CustomEmojiId: "cm_none"}, http.StatusNotFound)

		// Only those who may see the custom emoji get its ID.
		e.events(ana)
		e.events(sam)
		require.Equal(t, team.ID, set(&sharkfinv1.SetMyStatusRequest{Text: "Shipping", CustomEmojiId: team.ID, ExpiresAt: soon, AppearOffline: &hide}, 200).Status.CustomEmojiId)
		_, profile := e.told(ana, "sam")
		require.Len(t, profile, 1)
		require.NotContains(t, profile[0], team.ID)
		_, profile = e.told(sam, "sam")
		require.Contains(t, profile[0], team.ID)
		require.Empty(t, e.see("ana", "sam").Status.CustomEmojiId)
		require.Equal(t, "Shipping", e.see("ana", "sam").Status.Text)
		require.True(t, soon.AsTime().Equal(e.see("ana", "sam").Status.ExpiresAt.AsTime()))

		// A retired one is left out for everyone, and can't be set.
		require.Equal(t, fort.ID, set(&sharkfinv1.SetMyStatusRequest{Text: "Hi", CustomEmojiId: fort.ID}, 200).Status.CustomEmojiId)
		require.Equal(t, fort.ID, e.see("ana", "sam").Status.CustomEmojiId)
		_, _, err := e.store.RetireCustomMedia(fort.ID, e.ids["root"].ID)
		require.NoError(t, err)
		require.True(t, proto.Equal(&sharkfinv1.UserStatus{Text: "Hi"}, e.see("ana", "sam").Status))
		require.True(t, proto.Equal(&sharkfinv1.UserStatus{Text: "Hi"}, e.userList(ana, "sam").Status))
		set(&sharkfinv1.SetMyStatusRequest{CustomEmojiId: fort.ID}, http.StatusGone)

		// It expires without a client: reads know at once, the sweep tells others.
		// sam stays hidden.
		mine := func() *sharkfinv1.MyStatus {
			t.Helper()
			out := &sharkfinv1.MyStatus{}
			e.call("sam", http.MethodGet, "/api/v1/me/status", "", http.StatusOK, out)
			return out
		}
		e.hangUp("sam", sam)
		past := time.Now().Add(-time.Millisecond)
		require.NoError(t, e.store.SetUserStatus(e.ids["sam"].ID, domain.UserStatus{Text: "Lunch", Emoji: "🍜", ExpiresAt: &past}, nil))
		require.True(t, proto.Equal(&sharkfinv1.MyStatus{AppearOffline: true}, mine()))
		require.Nil(t, e.see("ana", "sam").Status)
		e.events(ana)
		e.pass(time.Minute)
		e.hub.expireStatuses(e.store)
		_, profile = e.told(ana, "sam")
		require.Equal(t, []string{`{"username":"sam"}`}, profile)
		u, err := e.store.GetUserProfile(e.ids["sam"].ID)
		require.NoError(t, err)
		require.Equal(t, domain.UserStatus{}, u.Status)
		require.True(t, u.AppearOffline)
		e.hub.expireStatuses(e.store)
		_, profile = e.told(ana, "sam")
		require.Empty(t, profile, "it expires once")
		e.dial("sam", "")
		require.True(t, proto.Equal(&sharkfinv1.MyStatus{AppearOffline: true}, mine()))
		require.False(t, e.see("ana", "sam").Online)

		// So does clearing it.
		set(&sharkfinv1.SetMyStatusRequest{Text: "Back later", Emoji: "🎧", ExpiresAt: soon}, 200)
		cleared := &sharkfinv1.MyStatus{}
		e.call("sam", http.MethodDelete, "/api/v1/me/status", "", http.StatusOK, cleared)
		require.True(t, proto.Equal(&sharkfinv1.MyStatus{AppearOffline: true}, cleared))
		require.False(t, e.see("ana", "sam").Online)

		// A worker's status expires too, and its state is its own.
		e.dial("bot", "")
		e.call("bot", http.MethodPut, "/api/v1/me/state", `{"state":"working","work_item":"wi_1"}`, http.StatusOK, nil)
		require.NoError(t, e.store.SetUserStatus(e.ids["bot"].ID, domain.UserStatus{Text: "Building", ExpiresAt: &past}, nil))
		e.hub.expireStatuses(e.store)
		bot := e.see("ana", "bot")
		require.Nil(t, bot.Status)
		require.Equal(t, []string{"working", "wi_1"}, []string{bot.State, bot.WorkItem})
	})
}

func TestAutoAwayPolicyLockAndOverride(t *testing.T) {
	profileBackends(t, nil, func(t *testing.T, e *profileEnv) {
		ana, sam, boss := e.dial("ana", ""), e.dial("sam", ""), e.dial("boss", "")
		pol := &sharkfinv1.AutoAwayPolicy{}
		raw := e.call("ana", http.MethodGet, "/api/v1/auto-away-policy", "", http.StatusOK, pol)
		require.JSONEq(t, `{"default_timeout_seconds":300}`, raw)
		for _, user := range []string{"sam", "bot"} {
			e.call(user, http.MethodPut, "/api/v1/auto-away-policy", `{"default_timeout_seconds":60}`, http.StatusForbidden, nil)
		}
		pref := func(user, body string, status int) *sharkfinv1.MyAutoAwayResponse {
			t.Helper()
			out := &sharkfinv1.MyAutoAwayResponse{}
			if status != http.StatusOK {
				out = nil
				e.call(user, http.MethodPut, "/api/v1/me/auto-away", body, status, nil)
				return out
			}
			e.call(user, http.MethodPut, "/api/v1/me/auto-away", body, status, out)
			return out
		}
		setPolicy := func(user, body string) {
			t.Helper()
			require.NotContains(t, e.call(user, http.MethodPut, "/api/v1/auto-away-policy", body, http.StatusOK, pol), "updated_by")
			require.NotNil(t, pol.UpdatedAt)
		}

		// Absent inherits, 0 is never, and there is no upper limit.
		require.EqualValues(t, 300, pref("sam", `{}`, 200).EffectiveTimeoutSeconds)
		require.EqualValues(t, 4294967295, pref("sam", `{"timeout_seconds":4294967295}`, 200).EffectiveTimeoutSeconds)
		got := pref("sam", `{"timeout_seconds":0}`, 200)
		require.NotNil(t, got.Preference.TimeoutSeconds)
		require.Zero(t, got.EffectiveTimeoutSeconds)
		pref("boss", `{"timeout_seconds":7200}`, 200)

		require.True(t, e.input(sam))
		require.True(t, e.input(boss))
		e.pass(time.Hour)
		require.Equal(t, "active", e.see("ana", "sam").State)
		require.Equal(t, "active", e.see("ana", "boss").State)
		e.events(ana)

		// Locking applies the default to everyone at once, admins too.
		setPolicy("boss", `{"default_timeout_seconds":600,"locked":true}`)
		require.True(t, pol.Locked)
		for _, user := range []string{"sam", "boss"} {
			require.Equal(t, "idle", e.see("ana", user).State)
		}
		presence, _ := e.told(ana, "sam")
		require.Equal(t, []string{"online idle"}, presence)
		for _, user := range []string{"sam", "boss", "root"} {
			pref(user, `{"timeout_seconds":0}`, http.StatusForbidden)
			pref(user, `{}`, http.StatusForbidden)
			own := &sharkfinv1.MyAutoAwayResponse{}
			e.call(user, http.MethodGet, "/api/v1/me/auto-away", "", http.StatusOK, own)
			require.EqualValues(t, 600, own.EffectiveTimeoutSeconds)
		}

		// A longer default moves the deadline of people who are away already, and
		// never means never for everyone.
		setPolicy("root", `{"default_timeout_seconds":3601,"locked":true}`)
		presence, _ = e.told(ana, "sam")
		require.Equal(t, []string{"online active"}, presence)
		e.pass(time.Second)
		require.Equal(t, "idle", e.see("ana", "sam").State)
		setPolicy("root", `{"locked":true}`)
		e.pass(1000 * time.Hour)
		require.Equal(t, "active", e.see("ana", "sam").State)

		// The preferences come back with the lock gone, also after a reconnect.
		setPolicy("root", `{"default_timeout_seconds":60}`)
		require.Equal(t, "active", e.see("ana", "sam").State)
		require.Equal(t, "idle", e.see("ana", "boss").State)
		e.hangUp("sam", sam)
		e.dial("sam", "")
		require.Equal(t, "active", e.see("ana", "sam").State)
	})
}

func TestAutoAwayAcrossDevicesAndExpiry(t *testing.T) {
	profileBackends(t, nil, func(t *testing.T, e *profileEnv) {
		ana, laptop, phone := e.dial("ana", ""), e.dial("sam", ""), e.dial("sam", "")
		require.True(t, e.input(laptop))
		e.pass(4 * time.Minute)
		require.True(t, e.input(phone))
		e.events(ana)
		// The laptop has been idle for 8 minutes, the phone for 4.
		e.pass(4 * time.Minute)
		require.Equal(t, "active", e.see("ana", "sam").State)
		// The laptop says it is idle; the phone still counts.
		require.True(t, *wsReq(t, laptop, "set_state", map[string]any{"state": "idle"}, "idle").OK)
		presence, _ := e.told(ana, "sam")
		require.NotContains(t, presence, "online idle")
		// The phone leaves. Its input still counts, until the deadline.
		e.hangUp("sam", phone)
		e.pass(time.Minute - time.Second)
		require.Equal(t, "active", e.see("ana", "sam").State)
		e.events(ana)
		e.pass(time.Second)
		presence, _ = e.told(ana, "sam")
		require.Equal(t, []string{"online idle"}, presence)
		require.True(t, e.see("ana", "sam").Online)
		require.Equal(t, "idle", e.userList(ana, "sam").State)
		// A frozen client that said it is active doesn't change that.
		require.True(t, *wsReq(t, laptop, "set_state", map[string]any{"state": "active"}, "active").OK)
		require.Equal(t, "idle", e.see("ana", "sam").State)
		e.events(ana)
		require.True(t, e.input(laptop))
		presence, _ = e.told(ana, "sam")
		require.Equal(t, []string{"online active"}, presence)

		// The sweeper does it without anyone asking.
		e.offset.Add(int64(5 * time.Minute))
		s := newProfileSweeper(e.hub, e.store)
		defer s.Close()
		require.Eventually(t, func() bool {
			presence, _ := e.told(ana, "sam")
			return len(presence) == 1 && presence[0] == "online idle"
		}, 5*time.Second, 50*time.Millisecond)
	})
}

func TestEmbeddedScopeSwitchAndMobileBackground(t *testing.T) {
	profileBackends(t, nil, func(t *testing.T, e *profileEnv) {
		ana, sam := e.dial("ana", ""), e.dial("sam", "")
		require.True(t, e.input(sam))
		require.Equal(t, "active", e.see("ana", "sam").State)
		e.events(ana)

		// Switching apps: the UI is unmounted, only a passive connection is left.
		passive := e.dial("sam", "?notifications_only=true")
		untrack := e.hub.TrackWatcher("sam")
		defer untrack()
		e.hangUp("sam", sam)
		e.pass(2 * time.Minute)
		require.Equal(t, "active", e.see("ana", "sam").State, "not away at once")
		require.False(t, e.input(passive), "a passive connection has no input")
		presence, _ := e.told(ana, "sam")
		require.Empty(t, presence)

		// Coming back, focus and reconnecting aren't input.
		sam = e.dial("sam", "")
		require.True(t, *wsReq(t, sam, "set_state", map[string]any{"state": "active"}, "focus").OK)
		e.pass(3*time.Minute - time.Second)
		require.Equal(t, "active", e.see("ana", "sam").State)
		e.pass(time.Second)
		require.Equal(t, "idle", e.see("ana", "sam").State)
		e.hangUp("sam", sam)
		sam = e.dial("sam", "")
		require.Equal(t, "idle", e.see("ana", "sam").State)
		require.True(t, e.input(sam))
		require.Equal(t, "active", e.see("ana", "sam").State)

		// Offline in between: the countdown goes on from the last input.
		untrack()
		e.hangUp("sam", passive)
		e.hangUp("sam", sam)
		require.Eventually(t, func() bool { return !e.see("ana", "sam").Online }, 5*time.Second, 5*time.Millisecond)
		e.pass(4 * time.Minute)
		sam = e.dial("sam", "")
		require.Equal(t, "active", e.see("ana", "sam").State)
		e.pass(time.Minute)
		require.Equal(t, "idle", e.see("ana", "sam").State)

		// Never needs an open UI: a passive connection doesn't keep sam active.
		e.call("sam", http.MethodPut, "/api/v1/me/auto-away", `{"timeout_seconds":0}`, http.StatusOK, nil)
		e.dial("sam", "?notifications_only=true")
		e.pass(100 * time.Hour)
		require.Equal(t, "active", e.see("ana", "sam").State)
		e.hangUp("sam", sam)
		require.True(t, e.see("ana", "sam").Online)
		require.Equal(t, "idle", e.see("ana", "sam").State)
	})
}

func TestAppearOfflineAndFlowWorkerUnaffected(t *testing.T) {
	profileBackends(t, nil, func(t *testing.T, e *profileEnv) {
		ana, sam, bot := e.dial("ana", ""), e.dial("sam", ""), e.dial("bot", "")
		// Agents have the state they set, whatever the policy and the time.
		require.False(t, e.input(bot))
		e.events(ana)
		e.call("root", http.MethodPut, "/api/v1/auto-away-policy", `{"default_timeout_seconds":1,"locked":true}`, http.StatusOK, nil)
		for _, state := range []string{"working", "idle", "active"} {
			e.call("bot", http.MethodPut, "/api/v1/me/state", `{"state":"`+state+`","work_item":"wi_1"}`, http.StatusOK, nil)
			e.pass(time.Hour)
			p := e.see("ana", "bot")
			require.Equal(t, []string{state, "wi_1"}, []string{p.State, p.WorkItem})
		}
		presence, _ := e.told(ana, "bot")
		require.Equal(t, []string{"online working", "online idle", "online active"}, presence)
		e.hangUp("bot", bot)
		e.hub.SetPresenceState("bot", PresenceStateWaking, "wi_2")
		require.Equal(t, "waking", e.see("ana", "bot").State)

		// Appearing offline wins over active and away.
		require.True(t, e.input(sam))
		e.call("sam", http.MethodPut, "/api/v1/me/status", `{"appear_offline":true}`, http.StatusOK, nil)
		e.events(ana)
		require.True(t, e.input(sam))
		e.requireOffline(ana, true)
		e.pass(time.Hour)
		require.True(t, e.input(sam))
		e.pass(time.Hour)
		presence, _ = e.told(ana, "sam")
		require.Empty(t, presence)
		e.requireOffline(ana, true)
		require.Equal(t, "idle", e.see("sam", "sam").State)
		e.call("sam", http.MethodPut, "/api/v1/me/status", `{"appear_offline":false}`, http.StatusOK, nil)
		presence, _ = e.told(ana, "sam")
		require.Equal(t, []string{"online idle"}, presence)
	})
}

func TestUserListDisplayName(t *testing.T) {
	profileBackends(t, nil, func(t *testing.T, e *profileEnv) {
		for name, displayName := range map[string]string{"sam": "Sam Rivera", "bot": ""} {
			_, err := e.store.UpsertIdentity("uuid-"+name, name, displayName, e.ids[name].Type, e.ids[name].Role)
			require.NoError(t, err)
		}
		ana := e.dial("ana", "")
		require.Equal(t, "Sam Rivera", e.userList(ana, "sam").DisplayName)

		raw, err := json.Marshal(wsReq(t, ana, "user_list", map[string]any{}, "names").D)
		require.NoError(t, err)
		var list struct{ Users []map[string]any }
		require.NoError(t, json.Unmarshal(raw, &list))
		seen := map[string]map[string]any{}
		for _, u := range list.Users {
			seen[u["username"].(string)] = u
		}
		require.Equal(t, "Sam Rivera", seen["sam"]["display_name"])
		require.Contains(t, seen, "bot")
		require.NotContains(t, seen["bot"], "display_name")
	})
}
