// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"golang.org/x/image/webp"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	_ "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"
	_ "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media"
	"github.com/Work-Fort/sharkfin/pkg/media/webptest"
)

// cmVector is a vector of Proto's contract-tests/custom_media.json.
type cmVector struct {
	ID    string   `json:"id"`
	Steps []cmStep `json:"steps"`
}

type cmStep struct {
	Kind        string          `json:"kind"`
	Caller      string          `json:"caller"`
	Route       string          `json:"route"`
	Request     json.RawMessage `json:"request"`
	IfNoneMatch string          `json:"if_none_match"`
	Expect      struct {
		Status   int             `json:"http_status"`
		Type     string          `json:"response_type"`
		Response json.RawMessage `json:"response"`
		Effects  []string        `json:"effects"`
	} `json:"expect"`
	From        string          `json:"from"`
	MessageType string          `json:"message_type"`
	Message     json.RawMessage `json:"message"`
	Effects     []string        `json:"effects"`
	Description string          `json:"description"`
}

func loadCustomMediaVectors(t *testing.T) []cmVector {
	t.Helper()
	dir, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/Work-Fort/Proto").Output()
	require.NoError(t, err)
	raw, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(dir)), "contract-tests", "custom_media.json"))
	require.NoError(t, err)
	var doc struct {
		Vectors []cmVector `json:"vectors"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	return doc.Vectors
}

// wsFrame is a frame of /ws, or a whole notification in D.
type wsFrame struct {
	Type string          `json:"type"`
	Ref  string          `json:"ref"`
	OK   *bool           `json:"ok"`
	D    json.RawMessage `json:"d"`
}

type wsPeer struct {
	conn   *websocket.Conn
	frames chan wsFrame
}

// cmFixture runs one vector. syms maps the vector's symbolic IDs to real ones.
type cmFixture struct {
	*signInServer
	t      *testing.T
	ids    map[string]string // username → identity ID
	tokens map[string]string
	syms   map[string]string
	ws     map[string]*wsPeer
	notifs *wsPeer
	etag   string
	events int // custom_media.updated events that were due
	last   wsFrame
}

func withMedia(t *testing.T, _ domain.Store, cfg *pkgdaemon.ServerConfig) {
	fs, err := media.NewFSStore(t.TempDir())
	require.NoError(t, err)
	cfg.Media = &pkgdaemon.MediaConfig{Store: fs}
}

func newCMFixture(t *testing.T, dsn string, configure ...configureServer) *cmFixture {
	f := &cmFixture{signInServer: startSignInServer(t, dsn, append(configure, withMedia)...), t: t, ids: map[string]string{}, tokens: map[string]string{}, syms: map[string]string{}, ws: map[string]*wsPeer{}}
	for role, perms := range map[string][]string{
		"curator":  {"send_message", "history", "emoji:use", "emoji:manage"},
		"no-emoji": {"send_message", "history", "unread_messages"},
	} {
		require.NoError(t, f.store.CreateRole(role))
		have, err := f.store.GetRolePermissions(role)
		require.NoError(t, err)
		for _, p := range have {
			require.NoError(t, f.store.RevokePermission(role, p))
		}
		for _, p := range perms {
			require.NoError(t, f.store.GrantPermission(role, p))
		}
	}
	members := []string{}
	for name, role := range map[string]string{"mia": "curator", "ada": "user", "bob": "user", "eve": "no-emoji", "sam": "super_admin", "design-agent": "agent"} {
		typ := "user"
		if name == "design-agent" {
			typ = "agent"
		}
		ident, err := f.store.UpsertIdentity("key:"+name, name, name, typ, role)
		require.NoError(t, err)
		require.NoError(t, f.store.SetUserRole(name, role))
		f.ids[name] = ident.ID
		members = append(members, ident.ID)
		f.tokens[name], _, err = auth.NewSessionManager(f.store, time.Hour).CreateKey(ident.ID, "api_key", nil)
		require.NoError(t, err)
	}
	_, err := f.store.CreateChannel("design", true, members, "channel")
	require.NoError(t, err)
	f.ws["ada"], f.ws["eve"] = f.dial("ada", "/ws"), f.dial("eve", "/ws")
	return f
}

func (f *cmFixture) dial(who, path string) *wsPeer {
	conn, _, err := websocket.DefaultDialer.Dial("ws://"+f.httpAddr+path, http.Header{"Authorization": {"Bearer " + f.tokens[who]}})
	require.NoError(f.t, err)
	p := &wsPeer{conn: conn, frames: make(chan wsFrame, 256)}
	f.t.Cleanup(func() { conn.Close() })
	go func() {
		defer close(p.frames)
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var fr wsFrame
			if json.Unmarshal(data, &fr) == nil {
				if fr.D == nil {
					fr.D = data
				}
				p.frames <- fr
			}
		}
	}()
	return p
}

// next returns the next frame that want accepts.
func (f *cmFixture) next(p *wsPeer, what string, want func(wsFrame) bool) wsFrame {
	f.t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case fr, ok := <-p.frames:
			require.True(f.t, ok, "connection closed, waiting for %s", what)
			if want(fr) {
				return fr
			}
		case <-timeout:
			require.FailNow(f.t, "no frame", what)
		}
	}
}

func (f *cmFixture) request(who, method, path, contentType string, body []byte, header map[string]string) (*http.Response, []byte) {
	f.t.Helper()
	req, err := http.NewRequest(method, "http://"+f.httpAddr+path, bytes.NewReader(body))
	require.NoError(f.t, err)
	if strings.HasSuffix(path, "/content") || strings.HasSuffix(path, "/still") { // what an <img> sends
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: f.tokens[who]})
	} else {
		req.Header.Set("Authorization", "Bearer "+f.tokens[who])
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(f.t, err)
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	require.NoError(f.t, err)
	return resp, out
}

func (f *cmFixture) must(who, method, path, body string, status int) []byte {
	f.t.Helper()
	resp, out := f.request(who, method, path, "application/json", []byte(body), nil)
	require.Equal(f.t, status, resp.StatusCode, "%s %s: %s", method, path, out)
	return out
}

func (f *cmFixture) postMedia(who string, fields map[string]string, file []byte) (*http.Response, []byte) {
	f.t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for _, k := range slices.Sorted(maps.Keys(fields)) {
		require.NoError(f.t, w.WriteField(k, fields[k]))
	}
	part, err := w.CreatePart(textproto.MIMEHeader{"Content-Disposition": {`form-data; name="file"; filename="x.webp"`}, "Content-Type": {"image/webp"}})
	require.NoError(f.t, err)
	_, err = part.Write(file)
	require.NoError(f.t, err)
	require.NoError(f.t, w.Close())
	return f.request(who, http.MethodPost, "/api/v1/custom-media", w.FormDataContentType(), b.Bytes(), nil)
}

func (f *cmFixture) upload(sym, kind, name, alt string) {
	f.t.Helper()
	size := 128
	if kind == "STICKER" {
		size = 512
	}
	file := webptest.WithMetadata(webptest.Static(f.t, size, size), size, size)
	if name == "party" {
		file = webptest.Animated(f.t, size, size, 3)
	}
	resp, out := f.postMedia("mia", map[string]string{"scope": "CUSTOM_MEDIA_SCOPE_FORT", "kind": "CUSTOM_MEDIA_KIND_" + kind, "name": name, "alt_text": alt}, file)
	require.Equal(f.t, http.StatusCreated, resp.StatusCode, string(out))
	var a struct {
		ID string `json:"id"`
	}
	require.NoError(f.t, json.Unmarshal(out, &a))
	f.syms[sym] = a.ID
	f.events++
}

func (f *cmFixture) retire(who, sym string) {
	f.t.Helper()
	f.must(who, http.MethodDelete, "/api/v1/custom-media/"+f.syms[sym], "", http.StatusOK)
	f.events++
}

func (f *cmFixture) post(who, body string) {
	f.t.Helper()
	var m struct{ ID, Seq json.Number }
	require.NoError(f.t, json.Unmarshal(f.must(who, http.MethodPost, "/api/v1/channels/design/messages", body, http.StatusCreated), &m))
	f.syms["m41"], f.syms["s7"] = m.ID.String(), m.Seq.String()
}

func (f *cmFixture) reaction(who, sym string) {
	f.t.Helper()
	f.must(who, http.MethodPut, "/api/v1/channels/design/messages/"+f.syms["s7"]+"/reactions/custom/"+f.syms[sym], "", http.StatusOK)
}

// given makes what a vector starts from.
func (f *cmFixture) given(id string) {
	f.t.Helper()
	wave := func() { f.upload("cm_wave1", "EMOJI", "wave", "Waving hand") }
	waveMessage := func() {
		f.post("ada", fmt.Sprintf(`{"body":":wave:","custom_emoji_spans":[{"end":6,"asset_id":%q}]}`, f.syms["cm_wave1"]))
	}
	ready := func() { f.post("ada", `{"body":"Ready"}`) }
	switch id {
	case "upload-limits":
		f.must("sam", http.MethodPut, "/api/v1/admin/custom-media/limits", `{"emoji_max_bytes":"262144","emoji_max_dimension":128,"sticker_max_bytes":"2097152","sticker_max_dimension":512,"max_frames":100,"max_total_pixels":"16000000","max_assets":3}`, http.StatusOK)
		wave()
		f.upload("cm_two", "EMOJI", "two", "Two")
	case "permissions", "reaction-routes", "reaction-selector":
		wave()
		ready()
	case "span-code-points", "span-order", "span-plain-text", "image-cache":
		wave()
	case "span-asset":
		wave()
		f.upload("cm_ship1", "STICKER", "ship-it", "Ship it")
		f.upload("cm_old1", "EMOJI", "old", "Old")
		f.retire("mia", "cm_old1")
	case "sticker":
		wave()
		f.upload("cm_ship1", "STICKER", "ship-it", "Ship it")
		ready()
	case "reaction-alias":
		f.upload("cm_party1", "EMOJI", "party", "Party parrot")
		ready()
	case "retire":
		wave()
		waveMessage()
	case "rename", "reupload", "reaction-retired-remove":
		wave()
		waveMessage()
		f.reaction("ada", "cm_wave1")
		if id != "rename" {
			f.retire("mia", "cm_wave1")
		}
	case "reaction-wake":
		wave()
		f.post("design-agent", `{"body":"Ready","metadata":{"watch_reactions":true}}`)
		f.notifs = f.dial("design-agent", "/notifications/subscribe?include_reactions=1")
		f.next(f.notifs, "the cursor", func(fr wsFrame) bool { return fr.Type == "reaction_cursor" })
	case "redacted":
		ch, err := f.store.GetChannelByRef("design")
		require.NoError(f.t, err)
		for sym, m := range map[string]*domain.CustomMedia{
			"cm_secret1":  {Kind: domain.CustomMediaEmoji, Name: "secret-launch"},
			"cm_sticker1": {Kind: domain.CustomMediaSticker, Name: "secret-sticker"},
		} {
			m.ID, m.Scope, m.TeamID, m.AltText, m.CreatedByID = domain.NewCustomMediaID(), domain.CustomMediaScopeTeam, "team-x", "Secret", f.ids["mia"]
			m.Width, m.Height, m.Bytes, m.SHA256, m.ObjectKey = 128, 128, 10, "x", "custom-media/x"
			require.NoError(f.t, f.store.CreateCustomMedia(m))
			f.syms[sym] = m.ID
		}
		res, err := f.store.SendMessageOnce(domain.NewMessage{ChannelID: ch.ID, IdentityID: f.ids["ada"], Body: "Hi :secret-launch: all",
			EmojiSpans: []domain.CustomEmojiSpan{{Start: 3, End: 18, AssetID: f.syms["cm_secret1"]}}})
		require.NoError(f.t, err)
		f.syms["m41"], f.syms["s7"] = strconv.FormatInt(res.ID, 10), strconv.FormatInt(res.Seq, 10)
		_, err = f.store.AddCustomReaction(res.ID, f.ids["bob"], f.syms["cm_secret1"])
		require.NoError(f.t, err)
		res, err = f.store.SendMessageOnce(domain.NewMessage{ChannelID: ch.ID, IdentityID: f.ids["ada"], Body: ":secret-sticker:", StickerID: f.syms["cm_sticker1"]})
		require.NoError(f.t, err)
		f.syms["m47"], f.syms["s13"] = strconv.FormatInt(res.ID, 10), strconv.FormatInt(res.Seq, 10)
	case "audit":
		wave()
		f.retire("sam", "cm_wave1")
		f.upload("cm_wave2", "EMOJI", "wave", "New wave")
	}
	if sym := f.syms["cm_wave1"]; sym != "" {
		resp, body := f.request("ada", http.MethodGet, "/api/v1/custom-media/"+sym+"/content", "", nil, nil)
		if resp.StatusCode == http.StatusOK {
			f.etag = resp.Header.Get("ETag")
			require.NotEmpty(f.t, f.etag)
			require.NotContains(f.t, string(body), "SECRET", "metadata is stripped")
			_, err := webp.Decode(bytes.NewReader(body))
			require.NoError(f.t, err)
			f.checkCache(resp)
		}
	}
}

func (f *cmFixture) checkCache(resp *http.Response) {
	f.t.Helper()
	require.Contains(f.t, []string{"private, no-cache", "no-store"}, resp.Header.Get("Cache-Control"))
}

var (
	cmSymbol    = regexp.MustCompile(`cm_[a-z0-9]+`)
	cmRouteNums = regexp.MustCompile(`/messages/(\d+)`)
)

// resolve replaces the vector's asset IDs with real ones.
func (f *cmFixture) resolve(s string) string {
	return cmSymbol.ReplaceAllStringFunc(s, func(sym string) string {
		if id, ok := f.syms[sym]; ok {
			return id
		}
		return sym
	})
}

func (f *cmFixture) path(route string) string {
	perChannel := strings.Contains(route, "/channels/")
	return f.resolve(cmRouteNums.ReplaceAllStringFunc(route, func(m string) string {
		n := strings.TrimPrefix(m, "/messages/")
		if perChannel {
			return "/messages/" + f.syms["s"+n]
		}
		return "/messages/" + f.syms["m"+n]
	}))
}

// requestBody replaces message numbers and asset IDs in a request.
func (f *cmFixture) requestBody(raw json.RawMessage) []byte {
	if len(raw) == 0 {
		return nil
	}
	var m map[string]any
	require.NoError(f.t, json.Unmarshal(raw, &m))
	for key, prefix := range map[string]string{"message_id": "m", "seq": "s"} {
		if v, ok := m[key].(string); ok {
			m[key] = f.syms[prefix+v]
		}
	}
	out, err := json.Marshal(m)
	require.NoError(f.t, err)
	return []byte(f.resolve(string(out)))
}

// normalize parses JSON as a contract type, refusing unknown fields, and
// returns it with every field.
func normalize(t *testing.T, typ string, raw []byte) any {
	t.Helper()
	mt, err := protoregistry.GlobalTypes.FindMessageByName(protoreflect.FullName(typ))
	require.NoError(t, err)
	m := mt.New().Interface()
	require.NoError(t, protojson.Unmarshal(raw, m), "%s: %s", typ, raw)
	full, err := protojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true}.Marshal(m)
	require.NoError(t, err)
	var v any
	require.NoError(t, json.Unmarshal(full, &v))
	return v
}

// bind ties a symbol to a real value; later uses must agree.
func (f *cmFixture) bind(where, sym string, got any) {
	f.t.Helper()
	s := fmt.Sprint(got)
	if n, ok := got.(float64); ok {
		s = strconv.FormatInt(int64(n), 10)
	}
	if have, ok := f.syms[sym]; ok {
		require.Equal(f.t, have, s, "%s: %s", where, sym)
		return
	}
	require.NotEmpty(f.t, s, where)
	for other, v := range f.syms {
		require.False(f.t, v == s && other[0] == sym[0] && strings.HasPrefix(sym, "cm_"), "%s: %s has the ID of %s", where, sym, other)
	}
	f.syms[sym] = s
}

func (f *cmFixture) match(where string, want, got any) {
	f.t.Helper()
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		require.True(f.t, ok, "%s: got %v", where, got)
		keys := slices.SortedFunc(maps.Keys(w), func(a, b string) int { // IDs first
			rank := func(k string) int {
				if k == "id" || strings.HasSuffix(k, "_id") {
					return 0
				}
				return 1
			}
			return rank(a) - rank(b)
		})
		require.ElementsMatch(f.t, keys, slices.Collect(maps.Keys(g)), where)
		for _, k := range keys {
			f.matchField(where+"."+k, k, w[k], g[k])
		}
	case []any:
		g, ok := got.([]any)
		require.True(f.t, ok && len(g) == len(w), "%s: want %v, got %v", where, want, got)
		for i := range w {
			f.match(fmt.Sprintf("%s[%d]", where, i), w[i], g[i])
		}
	default:
		require.Equal(f.t, want, got, where)
	}
}

func (f *cmFixture) matchField(where, key string, want, got any) {
	f.t.Helper()
	text := strings.TrimSpace(fmt.Sprint(want))
	switch {
	case key == "channel_uuid":
	case key == "sent_at", key == "created_at", key == "retired_at", key == "bytes" && text != "0":
		require.Equal(f.t, want == nil || want == "", got == nil || got == "", "%s: want %v, got %v", where, want, got)
	case key == "message" && text == "refused":
		require.NotEmpty(f.t, got, where)
	case text == "" || text == "0":
		require.Equal(f.t, want, got, where)
	case strings.HasPrefix(text, "cm_") && !strings.ContainsAny(text, "/ "):
		f.bind(where, text, got)
	case strings.HasPrefix(text, "rxn:"):
		f.bind(where, "r"+text[4:], strings.TrimPrefix(fmt.Sprint(got), "rxn:"))
	case key == "reaction_id":
		f.bind(where, "r"+text, got)
	case key == "id", key == "message_id", key == "target_id":
		f.bind(where, "m"+text, got)
	case key == "seq", key == "target_seq":
		f.bind(where, "s"+text, got)
	case key == "route":
		// Sharkfin names the channel by its UUID, which vectors leave out.
		require.Regexp(f.t, "^/chat\\?channel=[0-9a-f-]{36}&seq="+f.syms["s7"]+"$", got, where)
	case strings.HasSuffix(key, "_url"):
		require.Equal(f.t, f.resolve(text), got, where)
	default:
		f.match(where, want, got)
	}
}

func (f *cmFixture) call(s cmStep) {
	f.t.Helper()
	who := strings.Fields(s.Caller)[0]
	where := s.Route + " " + string(s.Request) + " " + strings.Join(s.Expect.Effects, " ")
	if op, ok := strings.CutPrefix(s.Route, "WS "); ok {
		p := f.ws[who]
		ref := strconv.FormatInt(time.Now().UnixNano(), 36)
		frame, err := json.Marshal(map[string]any{"type": op, "ref": ref, "d": json.RawMessage(f.requestBody(s.Request))})
		require.NoError(f.t, err)
		require.NoError(f.t, p.conn.WriteMessage(websocket.TextMessage, frame))
		var skipped []wsFrame
		f.last = f.next(p, where, func(fr wsFrame) bool {
			if fr.Ref != ref {
				skipped = append(skipped, fr)
			}
			return fr.Ref == ref
		})
		for _, fr := range skipped {
			p.frames <- fr
		}
		got := f.last.D
		require.Equal(f.t, s.Expect.Status < 300, *f.last.OK, "%s: %s", where, got)
		if s.Expect.Status >= 300 {
			var e struct {
				CustomMedia json.RawMessage `json:"custom_media"`
			}
			require.NoError(f.t, json.Unmarshal(got, &e))
			require.NotEmpty(f.t, e.CustomMedia, "%s: %s", where, got)
			got = e.CustomMedia
		}
		f.match(where, normalize(f.t, s.Expect.Type, s.Expect.Response), normalize(f.t, s.Expect.Type, got))
		return
	}

	method, route, _ := strings.Cut(s.Route, " ")
	var resp *http.Response
	var body []byte
	if method == http.MethodPost && route == "/api/v1/custom-media" {
		var fields map[string]string
		require.NoError(f.t, json.Unmarshal(s.Request, &fields))
		size := 128
		if fields["kind"] == "CUSTOM_MEDIA_KIND_STICKER" {
			size = 512
		}
		file := webptest.WithMetadata(webptest.Static(f.t, size, size), size, size)
		switch {
		case strings.Contains(where, "PNG"):
			file = []byte("\x89PNG\r\n\x1a\n and more")
		case strings.Contains(where, "262145"):
			file = webptest.Pad(webptest.Static(f.t, 128, 128), 262145)
		case strings.Contains(where, "129 pixels"):
			file = webptest.Static(f.t, 129, 128)
		case strings.Contains(where, "101 frames"):
			file = webptest.Animated(f.t, 16, 16, 101)
		case strings.Contains(where, "is animated"):
			file = webptest.Animated(f.t, 128, 128, 3)
		}
		resp, body = f.postMedia(who, fields, file)
		if resp.StatusCode == http.StatusCreated {
			f.events++
		}
	} else {
		header := map[string]string{}
		if s.IfNoneMatch != "" {
			require.NotEmpty(f.t, f.etag)
			header["If-None-Match"] = f.etag
		}
		resp, body = f.request(who, method, f.path(route), "application/json", f.requestBody(s.Request), header)
		if strings.HasSuffix(route, "/content") || strings.HasSuffix(route, "/still") {
			f.checkCache(resp)
		}
		if method == http.MethodPatch && resp.StatusCode == http.StatusOK {
			f.events++
		}
		if method == http.MethodDelete && strings.HasPrefix(route, "/api/v1/custom-media/") && resp.StatusCode == http.StatusOK && !slices.Contains(s.Expect.Effects, "No second event.") {
			f.events++
		}
	}
	require.Equal(f.t, s.Expect.Status, resp.StatusCode, "%s: %s", where, body)
	if s.Expect.Type == "" {
		require.Empty(f.t, body, where)
		return
	}
	f.match(where, normalize(f.t, s.Expect.Type, s.Expect.Response), normalize(f.t, s.Expect.Type, body))
}

func (f *cmFixture) message(s cmStep) {
	f.t.Helper()
	want := normalize(f.t, s.MessageType, s.Message)
	where := s.MessageType
	if strings.Contains(s.From, "/notifications/subscribe") {
		fr := f.next(f.notifs, where, func(fr wsFrame) bool { return strings.Contains(string(fr.D), `"rxn:`) })
		f.match(where, want, normalize(f.t, s.MessageType, fr.D))
		return
	}
	typ := map[string]string{"NewMessage": "message.new", "CustomMediaUpdated": "custom_media.updated", "ReactionChanged": "reaction.added"}[where[strings.LastIndex(where, ".")+1:]]
	if strings.Contains(strings.Join(s.Effects, ""), "reaction.removed") {
		typ = "reaction.removed"
	}
	if typ == "" { // SocketError: the answer to the last call
		require.Equal(f.t, "error", f.last.Type)
		f.match(where, want, normalize(f.t, s.MessageType, f.last.D))
		return
	}
	fr := f.next(f.ws["ada"], where, func(fr wsFrame) bool {
		if fr.Type == "custom_media.updated" {
			f.events--
		}
		return fr.Type == typ
	})
	f.match(where, want, normalize(f.t, s.MessageType, fr.D))
}

// drain reads the frames that who has so far, and expects that many
// custom_media.updated events.
func (f *cmFixture) drain(who string, events int) {
	f.t.Helper()
	p := f.ws[who]
	require.NoError(f.t, p.conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"ping","ref":"end"}`)))
	got := 0
	f.next(p, "pong", func(fr wsFrame) bool {
		if fr.Type == "custom_media.updated" {
			got++
		}
		return fr.Ref == "end"
	})
	require.Equal(f.t, events, got, "custom_media.updated events for %s", who)
}

func (f *cmFixture) event(s cmStep) {
	f.t.Helper()
	since := func() string {
		n, err := strconv.Atoi(f.syms["r90"])
		require.NoError(f.t, err)
		return strconv.Itoa(n - 1)
	}
	if strings.HasPrefix(s.Description, "cm_wave1 is retired") {
		f.retire("mia", "cm_wave1")
	}
	switch {
	case strings.HasPrefix(s.Description, "Another upload"):
		f.upload("cm_three", "EMOJI", "three", "Three")
	case strings.Contains(s.Description, "reconnects"):
		f.notifs.conn.Close()
		f.notifs = f.dial("design-agent", "/notifications/subscribe?include_reactions=1&since_reaction_id="+since())
	case strings.Contains(s.Description, "loses emoji:use"):
		require.NoError(f.t, f.store.SetUserRole("ada", "no-emoji"))
	default:
		require.FailNow(f.t, "unknown event", s.Description)
	}
}

// TestCustomMediaContract runs every vector of Proto's custom_media.json
// against a daemon, on each database.
func TestCustomMediaContract(t *testing.T) {
	vectors := loadCustomMediaVectors(t)
	require.Len(t, vectors, 21)
	for _, v := range vectors {
		t.Run(v.ID, func(t *testing.T) {
			forEachDSN(t, func(t *testing.T, dsn string) { runCustomMediaVector(t, newCMFixture(t, dsn), v) })
		})
	}
}

func runCustomMediaVector(t *testing.T, f *cmFixture, v cmVector) {
	f.given(v.ID)
	f.drain("ada", f.events)
	f.events = 0
	for _, s := range v.Steps {
		switch s.Kind {
		case "call":
			f.call(s)
		case "message":
			f.message(s)
		case "event":
			f.event(s)
		default:
			require.FailNow(t, "unknown step", s.Kind)
		}
	}
	// Every change made one event, nothing else did, and eve got none.
	f.drain("ada", f.events)
	f.drain("eve", 0)
}
