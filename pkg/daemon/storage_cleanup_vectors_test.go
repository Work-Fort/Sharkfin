// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media"
)

type vectorCaller struct {
	Read                []string `json:"read"`
	Clean               []string `json:"clean"`
	CleanFort           bool     `json:"clean_fort"`
	SeeReferenceEffects bool     `json:"see_reference_effects"`
	PolicyAdmin         bool     `json:"policy_admin"`
}

func (c *vectorCaller) SeesHidden() (bool, error) { return c.SeeReferenceEffects, nil }
func (c *vectorCaller) CleansFort() (bool, error) { return c.CleanFort, nil }
func (c *vectorCaller) Reads(ch *domain.Channel) (bool, error) {
	return slices.Contains(c.Read, ch.UUID), nil
}
func (c *vectorCaller) Cleans(ch *domain.Channel) (bool, error) {
	return slices.Contains(c.Clean, ch.UUID), nil
}
func (c *vectorCaller) AdministersPolicy() (bool, error) { return c.PolicyAdmin, nil }

type vectorAttachment struct {
	ID          string    `json:"id"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"content_type"`
	MediaKind   string    `json:"media_kind"`
	File        string    `json:"file"`
	SizeBytes   int64     `json:"size_bytes,string"`
	AttachedAt  time.Time `json:"attached_at"`
	ChannelUUID string    `json:"channel_uuid"`
	Pinned      bool      `json:"pinned"`
	Held        bool      `json:"held"`
	Shared      bool      `json:"shared"`
}

type vectorMessage struct {
	Seq         int64              `json:"seq,string"`
	ChannelUUID string             `json:"channel_uuid"`
	Body        string             `json:"body"`
	Attachments []vectorAttachment `json:"attachments"`
}

type vectorStep struct {
	Op, Caller, Error, Attachment string
	Request, Response, Set        json.RawMessage
	Refused                       bool
	Message                       vectorMessage
	Now                           time.Time
	Deleted, Removed              []string
}

type cleanupVectors struct {
	Statuses      map[string]int `json:"statuses"`
	RefusedBodies []struct {
		ID, Type string
		Body     json.RawMessage
	} `json:"refused_bodies"`
	Callers json.RawMessage `json:"callers"`
	Stores  map[string]struct {
		Channels []struct{ UUID, Name, Type string }
		Messages []vectorMessage
		Pending  []vectorAttachment
	} `json:"stores"`
	Scenarios []struct {
		ID             string
		Now            time.Time
		Stores         []string
		MaxAttachments int `json:"max_attachments"`
		Steps          []vectorStep
	} `json:"scenarios"`
}

func loadCleanupVectors(t *testing.T) (v cleanupVectors) {
	t.Helper()
	dir, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/Work-Fort/Proto").Output()
	require.NoError(t, err)
	raw, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(dir)), "contract-tests", "sharkfin_storage_prune.json"))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &v))
	require.NotEmpty(t, v.Scenarios)
	require.NotEmpty(t, v.RefusedBodies)
	return v
}

// cleanupServer runs the scenarios against the handlers and a real store. IDs of
// attachments and channels, and tokens, differ from those of the vectors.
type cleanupServer struct {
	t        *testing.T
	store    domain.Store
	rest     *RESTHandler
	media    *MediaService
	now      time.Time
	callers  map[string]*vectorCaller
	channels map[string]*domain.Channel // by the vectors' UUID
	names    map[string]string          // of channels, by UUID
	tokens   map[string]string          // of the vectors, to ours
	previews int
	shares   int
}

var vectorAttachmentID = regexp.MustCompile(`"([ap][0-9]+)"`)

func storedID(id string) string {
	return fmt.Sprintf("att_%032x", int(id[0])<<16|int(id[1]-'0'))
}

// local replaces the IDs and tokens of the vectors in a JSON text by ours.
func (s *cleanupServer) local(raw string) string {
	for theirs, ours := range s.tokens { // first: page tokens have a UUID in them
		raw = strings.ReplaceAll(raw, `"`+theirs+`"`, `"`+ours+`"`)
	}
	for uuid, ch := range s.channels {
		raw = strings.ReplaceAll(raw, uuid, ch.UUID)
	}
	return vectorAttachmentID.ReplaceAllStringFunc(raw, func(m string) string { return `"` + storedID(m[1:len(m)-1]) + `"` })
}

func (s *cleanupServer) attach(a vectorAttachment, position int, channel string, message *int64) {
	alice, err := s.store.GetIdentityByUsername("admin")
	require.NoError(s.t, err)
	row := domain.Attachment{ID: storedID(a.ID), UploaderIdentityID: alice.ID, ChannelID: s.channels[channel].ID,
		Position: position, Backend: s.media.cfg.Store.Backend(), ObjectKey: "media/" + a.File, Filename: a.Filename, ContentType: a.ContentType,
		SizeBytes: a.SizeBytes, SHA256: "x", CreatedAt: a.AttachedAt, MessageID: message}
	require.NoError(s.t, s.media.cfg.Store.Put(s.t.Context(), row.ObjectKey, strings.NewReader("x"), 1, a.ContentType))
	if message == nil {
		require.NoError(s.t, s.store.CreateAttachment(&row))
		return
	}
	row.AttachedAt = &a.AttachedAt
	require.NoError(s.t, s.store.(domain.BackupStore).ImportAttachment(row))
	require.Equal(s.t, a.MediaKind, mediaKindOf(a.ContentType, a.Filename).String())
	s.protect(a.ID, a.Pinned, a.Held)
	if a.Shared {
		require.NoError(s.t, s.share(a.ID))
	}
}

func (s *cleanupServer) post(m vectorMessage) {
	alice, err := s.store.GetIdentityByUsername("admin")
	require.NoError(s.t, err)
	id, err := s.store.(domain.BackupStore).ImportMessage(s.channels[m.ChannelUUID].ID, alice.ID, m.Body, nil, nil, s.now, m.Seq, false)
	require.NoError(s.t, err)
	for i, a := range m.Attachments {
		s.attach(a, i, m.ChannelUUID, &id)
	}
}

func (s *cleanupServer) protect(id string, pinned, held bool) {
	require.NoError(s.t, s.store.SetAttachmentProtection(s.t.Context(), storedID(id), pinned, held))
}

func (s *cleanupServer) share(id string) error {
	a, err := s.store.GetAttachment(storedID(id))
	require.NoError(s.t, err)
	s.shares++
	_, err = s.store.CreateMediaShareLink(domain.MediaShareLink{Token: fmt.Sprintf("share-%d", s.shares), AttachmentID: a.ID, ChannelID: a.ChannelID,
		CreatedBy: a.UploaderIdentityID, CreatedAt: s.now, ExpiresAt: s.now.Add(24 * time.Hour)}, false)
	return err
}

func (s *cleanupServer) call(handler http.HandlerFunc, caller, method, target, body, id string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.SetPathValue("id", id)
	req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{ID: "uuid-" + caller, Username: caller, DisplayName: caller, Type: "user"}))
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

// query turns the JSON of a query request into query parameters, enum numbers
// included.
func vectorQuery(t *testing.T, raw string) string {
	var doc map[string]any
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	require.NoError(t, dec.Decode(&doc))
	q := url.Values{}
	for k, v := range doc {
		list, ok := v.([]any)
		if !ok {
			list = []any{v}
		}
		for _, x := range list {
			q.Add(k, fmt.Sprint(x))
		}
	}
	return "?" + q.Encode()
}

func (s *cleanupServer) step(v vectorStep) {
	t := s.t
	switch v.Op {
	case "share":
		err := s.share(v.Attachment)
		if v.Refused {
			require.ErrorIs(t, err, domain.ErrAttachmentUnavailable)
			s.rest.cleanupAccess = nil
			rec := s.call(s.rest.handleCreateAttachmentShare, "admin", http.MethodPost, "/", `{"ttl_seconds":3600}`, storedID(v.Attachment))
			require.Equal(t, http.StatusGone, rec.Code, rec.Body)
			return
		}
		require.NoError(t, err)
	case "protect":
		var set struct {
			Pinned, Held bool
			Shared       bool
		}
		require.NoError(t, json.Unmarshal(v.Set, &set))
		s.protect(v.Attachment, set.Pinned, set.Held)
		if set.Shared {
			require.NoError(t, s.share(v.Attachment))
		}
	case "post":
		s.post(v.Message)
	case "advance":
		s.now = v.Now
	case "permissions":
		c := s.callers[v.Caller]
		require.NoError(t, json.Unmarshal([]byte(s.local(string(v.Set))), c))
	case "collect":
		got := s.media.collectUnused(t.Context())
		for i := range got {
			got[i] = strings.TrimPrefix(got[i], "media/")
		}
		require.ElementsMatch(t, v.Deleted, got)
	case "retention":
		var want []string
		for _, id := range v.Removed {
			want = append(want, storedID(id))
		}
		require.ElementsMatch(t, want, s.media.retain(t.Context()))
	default:
		s.request(v)
	}
}

// vectorCalls are the message types of each call, and how to make it.
var vectorCalls = map[string]struct {
	handler  func(h *RESTHandler) http.HandlerFunc
	method   string // GET takes a query
	response proto.Message
}{
	"list":          {func(h *RESTHandler) http.HandlerFunc { return h.handleListAttachmentStorage }, "GET", &sharkfinv1.ListAttachmentStorageResponse{}},
	"preview":       {func(h *RESTHandler) http.HandlerFunc { return h.handlePreviewAttachmentPrune }, "POST", &sharkfinv1.PreviewAttachmentPruneResponse{}},
	"execute":       {func(h *RESTHandler) http.HandlerFunc { return h.handleExecuteAttachmentPrune }, "POST", &sharkfinv1.ExecuteAttachmentPruneResponse{}},
	"get_policy":    {func(h *RESTHandler) http.HandlerFunc { return h.handleGetAttachmentRetention }, "GET", &sharkfinv1.GetAttachmentRetentionPolicyResponse{}},
	"update_policy": {func(h *RESTHandler) http.HandlerFunc { return h.handlePutAttachmentRetention }, "PUT", &sharkfinv1.UpdateAttachmentRetentionPolicyResponse{}},
	"urls":          {func(h *RESTHandler) http.HandlerFunc { return h.handleAttachmentURLs }, "POST", &sharkfinv1.CreateAttachmentUrlsResponse{}},
	"details":       {func(h *RESTHandler) http.HandlerFunc { return h.handleGetAttachment }, "GET", &sharkfinv1.AttachmentDetails{}},
}

func (s *cleanupServer) request(v vectorStep) {
	t := s.t
	if v.Op == "messages" {
		s.messages(v)
		return
	}
	call, ok := vectorCalls[v.Op]
	require.True(t, ok, v.Op)
	raw := s.local(string(v.Request))
	target, body := "/", raw
	if call.method == http.MethodGet {
		body = ""
		if v.Op != "details" {
			target = "/" + vectorQuery(t, raw)
		}
	}
	id := ""
	if v.Attachment != "" {
		id = storedID(v.Attachment)
	}
	rec := s.call(call.handler(s.rest), v.Caller, call.method, target, body, id)
	if v.Error != "" {
		got := &sharkfinv1.AttachmentStorageError{}
		require.NoError(t, wire.Unmarshal(rec.Body.Bytes(), got), rec.Body)
		require.Equal(t, v.Error, got.Code.String(), got.Message)
		require.NotEmpty(t, got.Message)
		return
	}
	require.Equal(t, http.StatusOK, rec.Code, rec.Body)
	want, got := call.response.ProtoReflect().New().Interface(), call.response.ProtoReflect().New().Interface()
	require.NoError(t, protojson.Unmarshal(rec.Body.Bytes(), got))
	switch m := got.(type) {
	case *sharkfinv1.PreviewAttachmentPruneResponse:
		if m.PreviewToken != "" {
			s.previews++
			s.tokens[fmt.Sprintf("preview-%d", s.previews)] = m.PreviewToken
		}
	case *sharkfinv1.ListAttachmentStorageResponse:
		if m.NextPageToken != "" {
			var theirs struct {
				Token string `json:"next_page_token"`
			}
			require.NoError(t, json.Unmarshal(v.Response, &theirs))
			require.NotEmpty(t, theirs.Token)
			s.tokens[theirs.Token] = m.NextPageToken
		}
		for _, ch := range m.Channels {
			ch.Channel = s.names[ch.ChannelUuid]
		}
	case *sharkfinv1.CreateAttachmentUrlsResponse, *sharkfinv1.AttachmentDetails:
		dropURLs(m.ProtoReflect())
	}
	if d, ok := got.(*sharkfinv1.AttachmentDetails); ok {
		d.Channel = s.names[d.ChannelUuid]
	}
	require.NoError(t, protojson.Unmarshal([]byte(s.local(string(v.Response))), want))
	if v.Op == "urls" || v.Op == "details" {
		dropURLs(want.ProtoReflect())
	}
	sortKeys(want)
	sortKeys(got)
	require.True(t, proto.Equal(want, got), "want %v\ngot  %v", want, got)
}

// sortKeys orders the channels by UUID where their size is the same: ours are random.
func sortKeys(m proto.Message) {
	if l, ok := m.(*sharkfinv1.ListAttachmentStorageResponse); ok {
		slices.SortStableFunc(l.Channels, func(a, b *sharkfinv1.ChannelAttachmentStorage) int {
			if a.GetLiveBytes() != b.GetLiveBytes() {
				return 0
			}
			return strings.Compare(a.ChannelUuid, b.ChannelUuid)
		})
	}
}

// dropURLs replaces every URL and its expiry, which differ, by "set".
func dropURLs(m protoreflect.Message) {
	m.Range(func(f protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		switch {
		case f.Name() == "url" || f.Name() == "url_expires_at":
			m.Set(f, protoreflect.ValueOfString("set"))
		case f.IsMap() && f.MapValue().Message() != nil:
			v.Map().Range(func(_ protoreflect.MapKey, x protoreflect.Value) bool { dropURLs(x.Message()); return true })
		case f.IsList() && f.Message() != nil:
			for i := range v.List().Len() {
				dropURLs(v.List().Get(i).Message())
			}
		}
		return true
	})
}

// messages compares the bodies and attachments of a channel's history.
func (s *cleanupServer) messages(v vectorStep) {
	t := s.t
	want := &sharkfinv1.ListMessagesResponse{}
	require.NoError(t, protojson.Unmarshal([]byte(s.local(string(v.Response))), want))
	id := int64(0)
	for _, ch := range s.channels {
		if s.names[ch.UUID] == want.Channel {
			id = ch.ID
		}
	}
	require.NotZero(t, id)
	msgs, err := s.store.GetMessages(id, nil, nil, 100, nil)
	require.NoError(t, err)
	slices.SortFunc(msgs, func(a, b domain.Message) int { return int(a.Seq - b.Seq) })
	require.Len(t, msgs, len(want.Messages))
	for i, m := range msgs {
		w := want.Messages[i]
		require.Equal(t, w.Body, m.Body)
		require.Equal(t, w.Seq, m.Seq)
		views := s.media.attachmentViews(t.Context(), m.Attachments)
		require.Len(t, views, len(w.Attachments))
		briefs, events := attachmentBriefs(m.Attachments), protoAttachmentBriefs(m.Attachments)
		for j, a := range views {
			dropURLs(a.ProtoReflect())
			dropURLs(w.Attachments[j].ProtoReflect())
			require.True(t, proto.Equal(w.Attachments[j], a), "want %v\ngot  %v", w.Attachments[j], a)
			require.Equal(t, a.Removal != nil, briefs[j].Removal != nil)
			require.True(t, proto.Equal(a.Removal, events[j].Removal))
		}
	}
}

func startCleanupServer(t *testing.T, store domain.Store) *cleanupServer {
	fs, err := media.NewFSStore(t.TempDir())
	require.NoError(t, err)
	m, err := NewMediaService(store, MediaConfig{Store: fs, PublicShareURL: "https://files.example"})
	require.NoError(t, err)
	s := &cleanupServer{t: t, store: store, media: m, now: time.Now().UTC(), rest: NewRESTHandler(store, NewHub(nil), nil),
		callers: map[string]*vectorCaller{}, channels: map[string]*domain.Channel{}, names: map[string]string{}, tokens: map[string]string{}}
	m.now = func() time.Time { return s.now }
	s.rest.SetMedia(m)
	return s
}

func TestStorageCleanupVectors(t *testing.T) {
	v := loadCleanupVectors(t)
	for name, status := range v.Statuses {
		code := sharkfinv1.AttachmentStorageErrorCode(sharkfinv1.AttachmentStorageErrorCode_value[name])
		require.Equal(t, status, (&storageRefusal{code: code}).status(), name)
	}
	for _, sc := range v.Scenarios {
		for _, name := range sc.Stores {
			t.Run(sc.ID+"/"+name, func(t *testing.T) {
				storageBackends(t, func(t *testing.T, f *storageFixture) {
					s := startCleanupServer(t, f.store)
					s.now, s.rest.pruneLimit = sc.Now, sc.MaxAttachments
					var members []string
					for _, who := range []string{"admin", "maintainer", "cleaner", "member"} {
						ident, err := f.store.UpsertIdentity("uuid-"+who, who, who, "user", "user")
						require.NoError(t, err)
						members = append(members, ident.ID)
					}
					require.NoError(t, f.store.SetUserRole("admin", domain.RoleSuperAdmin))
					// "general" exists in every store.
					in := map[string][]string{"general": members, "media": members[:3], "dm-1": members[:1]}
					for _, c := range v.Stores[name].Channels {
						id, err := f.store.CreateChannel("v-"+c.Name, c.Name == "general", in[c.Name], c.Type)
						require.NoError(t, err)
						ch, err := f.store.GetChannelByID(id)
						require.NoError(t, err)
						s.channels[c.UUID], s.names[ch.UUID] = ch, c.Name
					}
					require.NoError(t, json.Unmarshal([]byte(s.local(string(v.Callers))), &s.callers))
					for _, m := range v.Stores[name].Messages {
						s.post(m)
					}
					for _, p := range v.Stores[name].Pending {
						p.AttachedAt = s.now
						s.attach(p, 0, p.ChannelUUID, nil)
					}
					for i, step := range sc.Steps {
						s.rest.cleanupAccess = func(caller auth.Identity, _ *domain.Identity) cleanupAccess { return s.callers[caller.Username] }
						if !t.Run(fmt.Sprintf("%d-%s", i+1, step.Op), func(t *testing.T) { s.t = t; s.step(step) }) {
							return // later steps depend on this one
						}
					}
				})
			})
		}
	}
}

func TestStorageCleanupRefusedBodies(t *testing.T) {
	storageBackends(t, func(t *testing.T, f *storageFixture) {
		handlers := map[string]http.HandlerFunc{
			"workfort.sharkfin.v1.PreviewAttachmentPruneRequest":          f.rest.handlePreviewAttachmentPrune,
			"workfort.sharkfin.v1.ExecuteAttachmentPruneRequest":          f.rest.handleExecuteAttachmentPrune,
			"workfort.sharkfin.v1.UpdateAttachmentRetentionPolicyRequest": f.rest.handlePutAttachmentRetention,
		}
		s := &cleanupServer{t: t}
		for _, v := range loadCleanupVectors(t).RefusedBodies {
			rec := s.call(handlers[v.Type], "root", http.MethodPost, "/", string(v.Body), "")
			require.Equal(t, http.StatusBadRequest, rec.Code, v.ID)
			require.True(t, bytes.Contains(rec.Body.Bytes(), []byte("INVALID_REQUEST")), v.ID)
		}
		for _, query := range []string{"?uploaded_by=me", "?media_kinds=1", "?page_size=1&page_size=2", "?page_size=x", "?page_token=zzz"} {
			rec := s.call(f.rest.handleListAttachmentStorage, "root", http.MethodGet, "/"+query, "", "")
			require.Equal(t, http.StatusBadRequest, rec.Code, query)
		}
	})
}
