// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	pathpkg "path"
	"slices"
	"strconv"
	"strings"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/charmbracelet/log"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// The storage of attachments: what each channel uses, removing attachments in two
// steps, and how long they are kept. The rules are in Proto's
// workfort/sharkfin/v1/storage_prune_api.proto.

const (
	prunePreviewTTL     = 15 * time.Minute
	pruneKeptFor        = 7 * 24 * time.Hour // the contract promises 24 hours
	maxRetentionSeconds = 100 * 365 * 24 * 60 * 60
	maxIdempotencyKey   = 255
	maxPruneAttempts    = 5

	storageInvalid     = sharkfinv1.AttachmentStorageErrorCode_ATTACHMENT_STORAGE_ERROR_CODE_INVALID_REQUEST
	storageUnconfirmed = sharkfinv1.AttachmentStorageErrorCode_ATTACHMENT_STORAGE_ERROR_CODE_CONFIRMATION_REQUIRED
	storageDenied      = sharkfinv1.AttachmentStorageErrorCode_ATTACHMENT_STORAGE_ERROR_CODE_PERMISSION_DENIED
	storageNotFound    = sharkfinv1.AttachmentStorageErrorCode_ATTACHMENT_STORAGE_ERROR_CODE_NOT_FOUND
	storageStale       = sharkfinv1.AttachmentStorageErrorCode_ATTACHMENT_STORAGE_ERROR_CODE_PREVIEW_STALE
	storageKeyConflict = sharkfinv1.AttachmentStorageErrorCode_ATTACHMENT_STORAGE_ERROR_CODE_IDEMPOTENCY_CONFLICT
	storageRevision    = sharkfinv1.AttachmentStorageErrorCode_ATTACHMENT_STORAGE_ERROR_CODE_REVISION_CONFLICT

	scopeFort    = sharkfinv1.AttachmentStorageScopeKind_ATTACHMENT_STORAGE_SCOPE_KIND_FORT
	scopeChannel = sharkfinv1.AttachmentStorageScopeKind_ATTACHMENT_STORAGE_SCOPE_KIND_CHANNEL
)

// storageRefusal is an answer other than success.
type storageRefusal struct {
	code    sharkfinv1.AttachmentStorageErrorCode
	message string
}

func (e *storageRefusal) Error() string { return e.message }

func (e *storageRefusal) status() int {
	switch e.code {
	case storageInvalid, storageUnconfirmed:
		return http.StatusBadRequest
	case storageDenied:
		return http.StatusForbidden
	case storageNotFound:
		return http.StatusNotFound
	default:
		return http.StatusConflict
	}
}

func refuseStorage(code sharkfinv1.AttachmentStorageErrorCode, format string, args ...any) error {
	return &storageRefusal{code, fmt.Sprintf(format, args...)}
}

var (
	errStorageChannel = &storageRefusal{storageNotFound, "channel not found"}
	errPreviewStale   = &storageRefusal{storageStale, "the preview no longer applies: make a new one"}
)

// cleanupAccess is what a caller may do with the storage of attachments.
type cleanupAccess interface {
	// SeesHidden: the caller may learn the effect of references from channels that
	// they can't read.
	SeesHidden() (bool, error)
	CleansFort() (bool, error)
	Reads(ch *domain.Channel) (bool, error)
	// Cleans is only about the permission: the caller must read the channel too.
	Cleans(ch *domain.Channel) (bool, error)
	AdministersPolicy() (bool, error)
}

type storedAccess struct {
	h        *RESTHandler
	caller   auth.Identity
	identity *domain.Identity
}

func (a storedAccess) SeesHidden() (bool, error) {
	return a.h.storageRight(a.caller, a.identity, policy.CapStorageView, nil)
}

func (a storedAccess) CleansFort() (bool, error) {
	// No channel has an empty name, so a grant for some channels doesn't count.
	return a.h.storageRight(a.caller, a.identity, policy.CapStoragePrune, &domain.Channel{})
}

func (a storedAccess) Reads(ch *domain.Channel) (bool, error) {
	if ok, err := (authorizer{a.h.store, a.h.policy}).Has(a.identity.Username, "history"); err != nil || !ok {
		return false, err
	}
	return checkReadChannel(a.h.store, a.h.policy, a.caller, ch, a.identity.ID)
}

func (a storedAccess) Cleans(ch *domain.Channel) (bool, error) {
	return a.h.storageRight(a.caller, a.identity, policy.CapStoragePrune, ch)
}

func (a storedAccess) AdministersPolicy() (bool, error) {
	ok, err := a.h.storageRight(a.caller, a.identity, policy.CapPolicyDelegate, nil)
	if err != nil || ok {
		return ok, err
	}
	return a.h.storageRight(a.caller, a.identity, policy.CapPolicyAdmin, nil)
}

func (h *RESTHandler) cleanupAccessOf(caller auth.Identity, identity *domain.Identity) cleanupAccess {
	if h.cleanupAccess != nil {
		return h.cleanupAccess(caller, identity)
	}
	return storedAccess{h, caller, identity}
}

func (h *RESTHandler) storageNow() time.Time {
	if h.media != nil {
		return h.media.now().UTC()
	}
	return time.Now().UTC()
}

// storageCall is one request to these endpoints.
type storageCall struct {
	h        *RESTHandler
	ctx      context.Context
	caller   auth.Identity
	identity *domain.Identity
	access   cleanupAccess
	now      time.Time
}

// serveStorage answers a request with what run returns.
func (h *RESTHandler) serveStorage(w http.ResponseWriter, r *http.Request, what string, run func(c *storageCall) (proto.Message, error)) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	status := http.StatusOK
	out, err := run(&storageCall{h: h, ctx: r.Context(), caller: caller, identity: identity,
		access: h.cleanupAccessOf(caller, identity), now: h.storageNow()})
	if err != nil {
		var refused *storageRefusal
		if !errors.As(err, &refused) {
			storageFailed(w, what, err)
			return
		}
		status, out = refused.status(), &sharkfinv1.AttachmentStorageError{Code: refused.code, Message: refused.message}
	}
	body, err := wire.Marshal(out)
	if err != nil {
		storageFailed(w, what, fmt.Errorf("encode: %w", err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// --- strict requests ---

// decodeStorageRequest reads a body, refusing members that m doesn't have.
func decodeStorageRequest(body io.Reader, m proto.Message) error {
	raw, err := io.ReadAll(body)
	if err != nil {
		return refuseStorage(storageInvalid, "could not read the request")
	}
	if err := protojson.Unmarshal(raw, m); err != nil {
		return refuseStorage(storageInvalid, "invalid request: %v", err)
	}
	return nil
}

// decodeStorageQuery reads the query into m, refusing unknown parameters, and
// repeated ones of fields that aren't lists.
func decodeStorageQuery(rawQuery string, m proto.Message) error {
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		return refuseStorage(storageInvalid, "invalid query")
	}
	doc := map[string]any{}
	fields := m.ProtoReflect().Descriptor().Fields()
	for name, values := range q {
		f := fields.ByName(protoreflect.Name(name))
		if f == nil {
			return refuseStorage(storageInvalid, "unknown query parameter %q", name)
		}
		if f.Kind() == protoreflect.EnumKind {
			for _, v := range values {
				if f.Enum().Values().ByName(protoreflect.Name(v)) == nil {
					return refuseStorage(storageInvalid, "%s: unknown value %q", name, v)
				}
			}
		}
		switch {
		case f.IsList():
			doc[name] = values
		case len(values) != 1:
			return refuseStorage(storageInvalid, "%s is given more than once", name)
		default:
			doc[name] = values[0]
		}
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	if err := protojson.Unmarshal(raw, m); err != nil {
		return refuseStorage(storageInvalid, "invalid query: %v", err)
	}
	return nil
}

// knownEnum reports whether v is a value of this build other than UNSPECIFIED.
func knownEnum(v protoreflect.Enum) bool {
	return v.Number() != 0 && v.Descriptor().Values().ByNumber(v.Number()) != nil
}

func checkMediaKinds(kinds []sharkfinv1.AttachmentMediaKind) error {
	for _, k := range kinds {
		if !knownEnum(k) {
			return refuseStorage(storageInvalid, "media_kinds: unknown value %d", k)
		}
	}
	return nil
}

func checkStorageScope(s *sharkfinv1.AttachmentStorageScope) error {
	switch s.GetKind() {
	case scopeFort:
		if s.GetChannelUuid() != "" {
			return refuseStorage(storageInvalid, "scope: a Fort scope has no channel_uuid")
		}
	case scopeChannel:
		if s.GetChannelUuid() == "" {
			return refuseStorage(storageInvalid, "scope: channel_uuid is required")
		}
	default:
		return refuseStorage(storageInvalid, "scope: kind must be FORT or CHANNEL")
	}
	return nil
}

func scopeOf(channelUUID string) *sharkfinv1.AttachmentStorageScope {
	if channelUUID == "" {
		return &sharkfinv1.AttachmentStorageScope{Kind: scopeFort}
	}
	return &sharkfinv1.AttachmentStorageScope{Kind: scopeChannel, ChannelUuid: channelUUID}
}

// --- access ---

// readableChannel returns a channel that the caller can read, by UUID, or
// errStorageChannel.
func (c *storageCall) readableChannel(uuid string) (*domain.Channel, error) {
	ch, err := c.h.store.GetChannelByUUID(uuid)
	if errors.Is(err, domain.ErrChannelNotFound) {
		return nil, errStorageChannel
	}
	if err != nil {
		return nil, fmt.Errorf("get channel: %w", err)
	}
	ok, err := c.access.Reads(ch)
	if err != nil {
		return nil, fmt.Errorf("check channel access: %w", err)
	}
	if !ok {
		return nil, errStorageChannel
	}
	return ch, nil
}

// mayPrune refuses a scope ("" for the Fort) that the caller can't clean up.
func (c *storageCall) mayPrune(channelUUID string) error {
	var ok bool
	var err error
	if channelUUID == "" {
		ok, err = c.access.CleansFort()
	} else {
		var ch *domain.Channel
		if ch, err = c.readableChannel(channelUUID); err != nil {
			return err
		}
		ok, err = c.access.Cleans(ch)
	}
	if err != nil {
		return fmt.Errorf("check permission: %w", err)
	}
	if !ok {
		return refuseStorage(storageDenied, "permission denied: %s", policy.CapStoragePrune)
	}
	return nil
}

// cleansAll reports whether the caller can read and clean up every channel.
func (c *storageCall) cleansAll(channelUUIDs []string) (bool, error) {
	for _, uuid := range channelUUIDs {
		if err := c.mayPrune(uuid); err != nil {
			var refused *storageRefusal
			if errors.As(err, &refused) {
				return false, nil
			}
			return false, err
		}
	}
	return true, nil
}

// --- what is stored ---

var (
	documentTypes = []string{"application/pdf", "application/rtf", "application/json", "application/xml", "application/epub+zip", "application/msword", "application/vnd.ms-", "application/vnd.openxmlformats-", "application/vnd.oasis.opendocument."}
	archiveTypes  = []string{"application/zip", "application/x-zip", "application/gzip", "application/x-gzip", "application/x-tar", "application/x-7z", "application/x-rar", "application/vnd.rar", "application/x-bzip", "application/x-xz", "application/zstd", "application/java-archive", "application/vnd.android.package-archive", "application/x-apple-diskimage", "application/x-rpm", "application/vnd.debian"}

	kindByExtension = map[string]sharkfinv1.AttachmentMediaKind{}
)

func init() {
	for kind, extensions := range map[sharkfinv1.AttachmentMediaKind]string{
		sharkfinv1.AttachmentMediaKind_ATTACHMENT_MEDIA_KIND_IMAGE:    "png jpg jpeg gif webp avif heic svg bmp tiff",
		sharkfinv1.AttachmentMediaKind_ATTACHMENT_MEDIA_KIND_VIDEO:    "mp4 m4v mov webm mkv avi",
		sharkfinv1.AttachmentMediaKind_ATTACHMENT_MEDIA_KIND_AUDIO:    "mp3 m4a wav flac ogg opus aac",
		sharkfinv1.AttachmentMediaKind_ATTACHMENT_MEDIA_KIND_DOCUMENT: "pdf txt md csv tsv json xml yaml yml log rtf epub doc docx xls xlsx ppt pptx odt ods odp",
		sharkfinv1.AttachmentMediaKind_ATTACHMENT_MEDIA_KIND_ARCHIVE:  "zip tar gz tgz bz2 tbz xz txz zst 7z rar apk aab apks xapk ipa jar deb rpm dmg appimage msi",
	} {
		for ext := range strings.FieldsSeq(extensions) {
			kindByExtension["."+ext] = kind
		}
	}
}

// mediaKindOf says what an attachment is, by its type and then its name.
func mediaKindOf(contentType, filename string) sharkfinv1.AttachmentMediaKind {
	contentType, _, _ = strings.Cut(strings.ToLower(contentType), ";")
	major, _, _ := strings.Cut(contentType, "/")
	starts := func(prefix string) bool { return strings.HasPrefix(contentType, prefix) }
	byName := kindByExtension[strings.ToLower(pathpkg.Ext(filename))]
	switch {
	case major == "image":
		return sharkfinv1.AttachmentMediaKind_ATTACHMENT_MEDIA_KIND_IMAGE
	case major == "video":
		return sharkfinv1.AttachmentMediaKind_ATTACHMENT_MEDIA_KIND_VIDEO
	case major == "audio":
		return sharkfinv1.AttachmentMediaKind_ATTACHMENT_MEDIA_KIND_AUDIO
	case major == "text", slices.ContainsFunc(documentTypes, starts):
		return sharkfinv1.AttachmentMediaKind_ATTACHMENT_MEDIA_KIND_DOCUMENT
	case slices.ContainsFunc(archiveTypes, starts):
		// An office document can be stored as the ZIP file that it is.
		if byName == sharkfinv1.AttachmentMediaKind_ATTACHMENT_MEDIA_KIND_DOCUMENT {
			return byName
		}
		return sharkfinv1.AttachmentMediaKind_ATTACHMENT_MEDIA_KIND_ARCHIVE
	case (contentType == "" || contentType == "application/octet-stream") && byName != 0:
		return byName
	}
	return sharkfinv1.AttachmentMediaKind_ATTACHMENT_MEDIA_KIND_OTHER
}

func kindOf(a *domain.StoredAttachment) sharkfinv1.AttachmentMediaKind {
	return mediaKindOf(a.ContentType, a.Filename)
}

func byAge(a, b *domain.StoredAttachment) int {
	return cmp.Or(a.AttachedAt.Compare(b.AttachedAt), cmp.Compare(a.ID, b.ID))
}

// storageSum adds up some attachments, each file once.
type storageSum struct {
	files          map[string]bool
	count, bytes   int64
	oldest, newest time.Time
}

func (u *storageSum) add(s *storageSnapshot, a *domain.StoredAttachment) {
	if u.files == nil {
		u.files, u.oldest, u.newest = map[string]bool{}, a.AttachedAt, a.AttachedAt
	}
	u.count++
	if a.AttachedAt.Before(u.oldest) {
		u.oldest = a.AttachedAt
	}
	if a.AttachedAt.After(u.newest) {
		u.newest = a.AttachedAt
	}
	if key := objectOf(a); !u.files[key] {
		u.files[key] = true
		u.bytes += s.objects[key].bytes
	}
}

// storageUsage adds up some attachments, together and by kind. A file that is there
// as two kinds counts once in all, so the kinds can add up to more.
type storageUsage struct {
	all   storageSum
	kinds map[sharkfinv1.AttachmentMediaKind]*storageSum
}

func newStorageUsage() *storageUsage {
	return &storageUsage{kinds: map[sharkfinv1.AttachmentMediaKind]*storageSum{}}
}

func (u *storageUsage) add(s *storageSnapshot, a *domain.StoredAttachment, kind sharkfinv1.AttachmentMediaKind) {
	if u.kinds[kind] == nil {
		u.kinds[kind] = &storageSum{}
	}
	u.all.add(s, a)
	u.kinds[kind].add(s, a)
}

// byKind returns the kinds, largest first.
func (u *storageUsage) byKind() []*sharkfinv1.AttachmentKindStorage {
	var out []*sharkfinv1.AttachmentKindStorage
	for kind, k := range u.kinds {
		out = append(out, &sharkfinv1.AttachmentKindStorage{
			MediaKind: kind, AttachmentCount: k.count, LiveBytes: proto.Int64(k.bytes),
			OldestAttachedAt: timestamppb.New(k.oldest), NewestAttachedAt: timestamppb.New(k.newest),
		})
	}
	slices.SortFunc(out, func(a, b *sharkfinv1.AttachmentKindStorage) int {
		return cmp.Or(cmp.Compare(b.GetLiveBytes(), a.GetLiveBytes()), cmp.Compare(a.MediaKind, b.MediaKind))
	})
	return out
}

func (c *storageCall) snapshot() (*storageSnapshot, error) {
	rows, err := c.h.store.AttachmentStorage(c.ctx, c.now)
	if err != nil {
		return nil, err
	}
	return newStorageSnapshot(c.now, rows), nil
}

// readable returns the channels with files that the caller can read, by ID.
func (c *storageCall) readable(s *storageSnapshot) (map[int64]*storageBucket, error) {
	if c.h.cleanupAccess == nil {
		return c.h.readableBuckets(c.caller, c.identity, s)
	}
	out, seen := map[int64]*storageBucket{}, map[int64]bool{}
	for i := range s.rows {
		id := s.rows[i].ChannelID
		if seen[id] {
			continue
		}
		seen[id] = true
		ch, err := c.h.store.GetChannelByID(id)
		if err != nil {
			return nil, err
		}
		if ok, err := c.access.Reads(ch); err != nil {
			return nil, err
		} else if ok {
			out[id] = &storageBucket{kind: ch.Type, id: ch.UUID, name: ch.Name, channel: ch}
		}
	}
	return out, nil
}

// cleanable returns those of the channels that the caller may clean up.
func (c *storageCall) cleanable(readable map[int64]*storageBucket) (map[int64]bool, error) {
	out := map[int64]bool{}
	for id, b := range readable {
		ok, err := c.access.Cleans(b.channel)
		if err != nil {
			return nil, fmt.Errorf("check permission: %w", err)
		}
		out[id] = ok
	}
	return out, nil
}

// --- GET /api/v1/storage/attachments ---

// attachmentPage is where a page ended. It holds only what the page showed.
type attachmentPage struct {
	Filter string `json:"f"`
	Live   int64  `json:"b"`
	ID     string `json:"i"`
}

func (p attachmentPage) token() (string, error) {
	raw, err := json.Marshal(p)
	return base64.RawURLEncoding.EncodeToString(raw), err
}

func compareUsage(liveA int64, idA string, liveB int64, idB string) int {
	return cmp.Or(cmp.Compare(liveB, liveA), cmp.Compare(idA, idB))
}

func (h *RESTHandler) handleListAttachmentStorage(w http.ResponseWriter, r *http.Request) {
	h.serveStorage(w, r, "list attachment storage", func(c *storageCall) (proto.Message, error) {
		q := &sharkfinv1.ListAttachmentStorageRequest{}
		if err := decodeStorageQuery(r.URL.RawQuery, q); err != nil {
			return nil, err
		}
		return c.list(q)
	})
}

func (c *storageCall) list(q *sharkfinv1.ListAttachmentStorageRequest) (proto.Message, error) {
	if q.PageSize < 0 {
		return nil, refuseStorage(storageInvalid, "page_size must not be negative")
	}
	if err := checkMediaKinds(q.MediaKinds); err != nil {
		return nil, err
	}
	kinds := slices.Compact(slices.Sorted(slices.Values(q.MediaKinds)))
	filter := fmt.Sprint(q.ChannelUuid, kinds)
	var after *attachmentPage
	if q.PageToken != "" {
		raw, err := base64.RawURLEncoding.DecodeString(q.PageToken)
		after = &attachmentPage{}
		if err != nil || json.Unmarshal(raw, after) != nil || after.ID == "" || after.Filter != filter {
			return nil, refuseStorage(storageInvalid, "invalid page_token: start again at the first page")
		}
	}
	if q.ChannelUuid != "" {
		if _, err := c.readableChannel(q.ChannelUuid); err != nil {
			return nil, err
		}
	}
	policies, err := c.h.store.ListRetentionPolicies(c.ctx)
	if err != nil {
		return nil, err
	}
	s, err := c.snapshot()
	if err != nil {
		return nil, err
	}
	readable, err := c.readable(s)
	if err != nil {
		return nil, err
	}

	// total is for every page and kind, but only what the caller can read.
	total, used := newStorageUsage(), map[int64]*storageUsage{}
	for i := range s.rows {
		a := &s.rows[i]
		b, kind := readable[a.ChannelID], kindOf(a)
		if b == nil || a.Pending || (q.ChannelUuid != "" && b.id != q.ChannelUuid) {
			continue
		}
		total.add(s, a, kind)
		if len(kinds) > 0 && !slices.Contains(kinds, kind) {
			continue
		}
		if used[a.ChannelID] == nil {
			used[a.ChannelID] = newStorageUsage()
		}
		used[a.ChannelID].add(s, a, kind)
	}
	var ids []int64
	for id, u := range used {
		if after == nil || compareUsage(u.all.bytes, readable[id].id, after.Live, after.ID) > 0 {
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids, func(a, b int64) int {
		return compareUsage(used[a].all.bytes, readable[a].id, used[b].all.bytes, readable[b].id)
	})
	size := min(cmp.Or(int(q.PageSize), defaultStoragePageSize), maxStoragePageSize)
	canPruneFort, err := c.access.CleansFort()
	if err != nil {
		return nil, fmt.Errorf("check permission: %w", err)
	}
	out := &sharkfinv1.ListAttachmentStorageResponse{
		TotalAttachmentCount: total.all.count, TotalLiveBytes: proto.Int64(total.all.bytes), TotalMediaKinds: total.byKind(),
		CanPruneFort: canPruneFort, FortEffectiveRetention: effectiveRetention(policies, ""),
	}
	if len(ids) > size {
		ids = ids[:size]
		last := ids[size-1]
		if out.NextPageToken, err = (attachmentPage{filter, used[last].all.bytes, readable[last].id}).token(); err != nil {
			return nil, err
		}
	}
	for _, id := range ids {
		b, u := readable[id], used[id]
		canPrune, err := c.access.Cleans(b.channel)
		if err != nil {
			return nil, fmt.Errorf("check permission: %w", err)
		}
		out.Channels = append(out.Channels, &sharkfinv1.ChannelAttachmentStorage{
			ChannelUuid: b.id, Channel: b.name, ChannelType: b.kind,
			AttachmentCount: u.all.count, LiveBytes: proto.Int64(u.all.bytes),
			OldestAttachedAt: timestamppb.New(u.all.oldest), NewestAttachedAt: timestamppb.New(u.all.newest),
			MediaKinds: u.byKind(), CanPrune: canPrune, EffectiveRetention: effectiveRetention(policies, b.id),
		})
	}
	return out, nil
}

// --- POST /api/v1/storage/attachments/prune/preview ---

func (h *RESTHandler) handlePreviewAttachmentPrune(w http.ResponseWriter, r *http.Request) {
	h.serveStorage(w, r, "preview attachment prune", func(c *storageCall) (proto.Message, error) {
		q := &sharkfinv1.PreviewAttachmentPruneRequest{}
		if err := decodeStorageRequest(r.Body, q); err != nil {
			return nil, err
		}
		return c.preview(q)
	})
}

// normalizePruneFilter sorts the kinds, and returns nil for a filter that selects
// everything.
func normalizePruneFilter(f *sharkfinv1.AttachmentPruneFilter) (*sharkfinv1.AttachmentPruneFilter, error) {
	if f.GetMinSizeBytes() < 0 {
		return nil, refuseStorage(storageInvalid, "filter: min_size_bytes must not be negative")
	}
	if f.GetOlderThan() != nil && !f.OlderThan.IsValid() {
		return nil, refuseStorage(storageInvalid, "filter: invalid older_than")
	}
	if err := checkMediaKinds(f.GetMediaKinds()); err != nil {
		return nil, err
	}
	if f == nil || proto.Size(f) == 0 {
		return nil, nil
	}
	out := proto.Clone(f).(*sharkfinv1.AttachmentPruneFilter)
	slices.Sort(out.MediaKinds)
	out.MediaKinds = slices.Compact(out.MediaKinds)
	return out, nil
}

func pruneSelects(f *sharkfinv1.AttachmentPruneFilter, a *domain.StoredAttachment) bool {
	return (f.GetOlderThan() == nil || a.AttachedAt.Before(f.OlderThan.AsTime())) &&
		a.SizeBytes >= f.GetMinSizeBytes() &&
		(len(f.GetMediaKinds()) == 0 || slices.Contains(f.MediaKinds, kindOf(a)))
}

// removalPlan makes the plan to remove the attachments under these policies.
func removalPlan(set []*domain.StoredAttachment, policies domain.RetentionPolicies) domain.RemovalPlan {
	plan := domain.RemovalPlan{FortRevision: policies.Of("").Revision, ChannelRevisions: map[string]int64{}}
	for _, a := range set {
		plan.AttachmentIDs = append(plan.AttachmentIDs, a.ID)
		plan.ChannelRevisions[a.ChannelUUID] = policies.Of(a.ChannelUUID).Revision
	}
	return plan
}

func (c *storageCall) preview(q *sharkfinv1.PreviewAttachmentPruneRequest) (proto.Message, error) {
	if err := checkStorageScope(q.Scope); err != nil {
		return nil, err
	}
	filter, err := normalizePruneFilter(q.Filter)
	if err != nil {
		return nil, err
	}
	scope := q.Scope.ChannelUuid
	if err := c.mayPrune(scope); err != nil {
		return nil, err
	}
	// Read before the attachments: a policy that changes in between makes the
	// preview stale.
	policies, err := c.h.store.ListRetentionPolicies(c.ctx)
	if err != nil {
		return nil, err
	}
	s, err := c.snapshot()
	if err != nil {
		return nil, err
	}
	readable, err := c.readable(s)
	if err != nil {
		return nil, err
	}
	clean, err := c.cleanable(readable)
	if err != nil {
		return nil, err
	}

	out := &sharkfinv1.PreviewAttachmentPruneResponse{Scope: scopeOf(scope), Filter: filter}
	var set []*domain.StoredAttachment
	for i := range s.rows {
		a := &s.rows[i]
		switch {
		case a.Pending || !clean[a.ChannelID] || (scope != "" && a.ChannelUUID != scope) || !pruneSelects(filter, a):
		case a.Protected():
			out.ExcludedCount++
		default:
			set = append(set, a)
		}
	}
	slices.SortFunc(set, byAge)
	limit := cmp.Or(c.h.pruneLimit, domain.MaxAttachmentsPerPrune)
	if len(set) > limit {
		set, out.Limited = set[:limit], true
	}
	out.MatchingCount = int64(len(set))
	// By permission alone, before looking at any reference.
	sees, err := c.access.SeesHidden()
	if err != nil {
		return nil, fmt.Errorf("check permission: %w", err)
	}
	if sees {
		out.EstimatedReclaimableBytes = proto.Int64(s.unreferencedWithout(set))
	}
	if len(set) == 0 {
		return out, nil
	}

	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	token, expires := base64.RawURLEncoding.EncodeToString(raw[:]), c.now.Add(prunePreviewTTL)
	p := domain.PrunePreview{TokenHash: pruneTokenHash(token), IdentityID: c.identity.ID, ChannelUUID: scope,
		Plan: removalPlan(set, policies), ExpiresAt: expires}
	if filter != nil {
		body, err := wire.Marshal(filter)
		if err != nil {
			return nil, fmt.Errorf("encode filter: %w", err)
		}
		p.Filter = string(body)
	}
	if err := c.h.store.SavePrunePreview(c.ctx, p, c.now); err != nil {
		return nil, err
	}
	out.PreviewToken, out.ExpiresAt = token, timestamppb.New(expires)
	return out, nil
}

func pruneTokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// unreferencedWithout returns the size of the files that only the attachments of
// the set refer to.
func (s *storageSnapshot) unreferencedWithout(set []*domain.StoredAttachment) (bytes int64) {
	refs := map[string]int{}
	for _, a := range set {
		refs[objectOf(a)]++
	}
	for key, n := range refs {
		if o := s.objects[key]; o.refs == n {
			bytes += o.bytes
		}
	}
	return bytes
}

// --- POST /api/v1/storage/attachments/prune ---

func (h *RESTHandler) handleExecuteAttachmentPrune(w http.ResponseWriter, r *http.Request) {
	h.serveStorage(w, r, "prune attachments", func(c *storageCall) (proto.Message, error) {
		q := &sharkfinv1.ExecuteAttachmentPruneRequest{}
		if err := decodeStorageRequest(r.Body, q); err != nil {
			return nil, err
		}
		switch {
		case q.PreviewToken == "":
			return nil, refuseStorage(storageInvalid, "preview_token is required")
		case q.IdempotencyKey == "" || len(q.IdempotencyKey) > maxIdempotencyKey:
			return nil, refuseStorage(storageInvalid, "idempotency_key must have 1 to %d bytes", maxIdempotencyKey)
		case !q.Confirm:
			return nil, refuseStorage(storageUnconfirmed, "confirm must be true")
		}
		// Access is checked before the transaction, which fails with ErrPruneRetry
		// if anything that decides it is different by then.
		for range maxPruneAttempts {
			out, err := c.execute(q)
			if !errors.Is(err, domain.ErrPruneRetry) {
				return out, err
			}
		}
		return nil, domain.ErrPruneRetry
	})
}

func (c *storageCall) execute(q *sharkfinv1.ExecuteAttachmentPruneRequest) (proto.Message, error) {
	store, hash := c.h.store, pruneTokenHash(q.PreviewToken)
	run, err := store.GetPruneRun(c.ctx, c.identity.ID, q.IdempotencyKey)
	if err != nil {
		return nil, err
	}
	if run != nil {
		if run.TokenHash != hash {
			return nil, refuseStorage(storageKeyConflict, "the idempotency key was used for another preview")
		}
		if err := c.maySeePrune(run.ChannelUUID, run.Channels); err != nil {
			return nil, err
		}
		return c.pruned(run)
	}
	p, err := store.GetPrunePreview(c.ctx, hash, c.identity.ID)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, errPreviewStale
	}
	channels := p.Channels()
	access, err := store.PruneAccess(c.ctx, c.identity.ID, channels)
	if err != nil {
		return nil, err
	}
	if err := c.maySeePrune(p.ChannelUUID, channels); err != nil {
		return nil, err
	}
	run, err = store.RemoveAttachments(c.ctx, p.Plan, domain.RemovalPrune,
		&domain.PruneKey{IdentityID: c.identity.ID, IdempotencyKey: q.IdempotencyKey, Access: access, Preview: p}, c.now)
	if errors.Is(err, domain.ErrPruneStale) {
		return nil, errPreviewStale
	}
	if err != nil {
		return nil, err
	}
	log.Info("storage: attachments removed", "by", c.identity.Username, "scope", cmp.Or(p.ChannelUUID, "fort"), "count", run.RemovedCount)
	return c.pruned(run)
}

// maySeePrune refuses a caller who can't clean up the scope or one of the channels.
func (c *storageCall) maySeePrune(scope string, channels []string) error {
	if err := c.mayPrune(scope); err != nil {
		return err
	}
	if ok, err := c.cleansAll(channels); err != nil {
		return err
	} else if !ok {
		return errPreviewStale
	}
	return nil
}

func (c *storageCall) pruned(run *domain.PruneRun) (proto.Message, error) {
	out := &sharkfinv1.ExecuteAttachmentPruneResponse{RemovedCount: run.RemovedCount, RemovedAt: timestamppb.New(run.RemovedAt)}
	sees, err := c.access.SeesHidden()
	if err != nil {
		return nil, fmt.Errorf("check permission: %w", err)
	}
	if sees {
		out.EstimatedReclaimableBytes = proto.Int64(run.ReclaimableBytes)
	}
	return out, nil
}

// --- /api/v1/admin/storage/retention ---

var retentionModes = map[string]sharkfinv1.AttachmentRetentionMode{
	domain.RetentionInherit:  sharkfinv1.AttachmentRetentionMode_ATTACHMENT_RETENTION_MODE_INHERIT,
	domain.RetentionDisabled: sharkfinv1.AttachmentRetentionMode_ATTACHMENT_RETENTION_MODE_DISABLED,
	domain.RetentionTTL:      sharkfinv1.AttachmentRetentionMode_ATTACHMENT_RETENTION_MODE_TTL,
}

func protoRetentionPolicy(p domain.RetentionPolicy) *sharkfinv1.AttachmentRetentionPolicy {
	out := &sharkfinv1.AttachmentRetentionPolicy{Scope: scopeOf(p.ChannelUUID), Mode: retentionModes[p.Mode],
		TtlSeconds: p.TTLSeconds, Revision: proto.Int64(p.Revision)}
	if !p.UpdatedAt.IsZero() {
		out.UpdatedAt = timestamppb.New(p.UpdatedAt)
	}
	return out
}

// effectiveRetention returns what applies to a channel, or to the Fort for "".
func effectiveRetention(policies domain.RetentionPolicies, channelUUID string) *sharkfinv1.EffectiveAttachmentRetention {
	e := policies.Effective(channelUUID)
	return &sharkfinv1.EffectiveAttachmentRetention{
		Mode: retentionModes[e.Mode], TtlSeconds: e.TTLSeconds, Source: scopeOf(e.ChannelUUID).Kind}
}

func retentionView(policies domain.RetentionPolicies, channelUUID string) *sharkfinv1.GetAttachmentRetentionPolicyResponse {
	out := &sharkfinv1.GetAttachmentRetentionPolicyResponse{
		Policy:    protoRetentionPolicy(policies.Of(channelUUID)),
		Effective: effectiveRetention(policies, channelUUID),
	}
	if channelUUID != "" {
		out.FortPolicy = protoRetentionPolicy(policies.Of(""))
	}
	return out
}

func (c *storageCall) mayAdminister(scope *sharkfinv1.AttachmentStorageScope) error {
	ok, err := c.access.AdministersPolicy()
	if err != nil {
		return fmt.Errorf("check permission: %w", err)
	}
	if !ok {
		return refuseStorage(storageDenied, "permission denied: %s", policy.CapPolicyAdmin)
	}
	if scope.Kind == scopeChannel {
		_, err = c.readableChannel(scope.ChannelUuid)
	}
	return err
}

func (h *RESTHandler) handleGetAttachmentRetention(w http.ResponseWriter, r *http.Request) {
	h.serveStorage(w, r, "get attachment retention", func(c *storageCall) (proto.Message, error) {
		q := &sharkfinv1.GetAttachmentRetentionPolicyRequest{}
		if err := decodeStorageQuery(r.URL.RawQuery, q); err != nil {
			return nil, err
		}
		scope := &sharkfinv1.AttachmentStorageScope{Kind: q.ScopeKind, ChannelUuid: q.ChannelUuid}
		if err := checkStorageScope(scope); err != nil {
			return nil, err
		}
		if err := c.mayAdminister(scope); err != nil {
			return nil, err
		}
		policies, err := h.store.ListRetentionPolicies(c.ctx)
		if err != nil {
			return nil, err
		}
		return retentionView(policies, q.ChannelUuid), nil
	})
}

func (h *RESTHandler) handlePutAttachmentRetention(w http.ResponseWriter, r *http.Request) {
	h.serveStorage(w, r, "set attachment retention", func(c *storageCall) (proto.Message, error) {
		q := &sharkfinv1.UpdateAttachmentRetentionPolicyRequest{}
		if err := decodeStorageRequest(r.Body, q); err != nil {
			return nil, err
		}
		return c.setRetention(q)
	})
}

func checkRetentionUpdate(q *sharkfinv1.UpdateAttachmentRetentionPolicyRequest) error {
	if err := checkStorageScope(q.Scope); err != nil {
		return err
	}
	inherit := q.Mode == retentionModes[domain.RetentionInherit]
	ttl := q.Mode == retentionModes[domain.RetentionTTL]
	switch {
	case !knownEnum(q.Mode):
		return refuseStorage(storageInvalid, "mode must be INHERIT, DISABLED or TTL")
	case inherit && q.Scope.Kind == scopeFort:
		return refuseStorage(storageInvalid, "the Fort's policy can't inherit")
	case ttl && (q.TtlSeconds < 1 || q.TtlSeconds > maxRetentionSeconds):
		return refuseStorage(storageInvalid, "ttl_seconds must be between 1 and %d", int64(maxRetentionSeconds))
	case !ttl && q.TtlSeconds != 0:
		return refuseStorage(storageInvalid, "ttl_seconds is only for TTL")
	case q.ExpectedRevision == nil:
		return refuseStorage(storageInvalid, "expected_revision is required")
	case inherit != (q.ExpectedFortRevision != nil):
		return refuseStorage(storageInvalid, "expected_fort_revision is required with INHERIT, and only then")
	}
	return nil
}

func (c *storageCall) setRetention(q *sharkfinv1.UpdateAttachmentRetentionPolicyRequest) (proto.Message, error) {
	if err := checkRetentionUpdate(q); err != nil {
		return nil, err
	}
	if err := c.mayAdminister(q.Scope); err != nil {
		return nil, err
	}
	p := domain.RetentionPolicy{ChannelUUID: q.Scope.ChannelUuid, TTLSeconds: q.TtlSeconds, UpdatedAt: c.now}
	for mode, v := range retentionModes {
		if v == q.Mode {
			p.Mode = mode
		}
	}
	policies, err := c.h.store.SetRetentionPolicy(c.ctx, p, q.GetExpectedRevision(), q.ExpectedFortRevision)
	if errors.Is(err, domain.ErrRetentionConflict) {
		return nil, refuseStorage(storageRevision, "the policy has changed: read it again")
	}
	if err != nil {
		return nil, err
	}
	log.Info("storage: retention policy set", "by", c.identity.Username, "scope", cmp.Or(p.ChannelUUID, "fort"), "mode", p.Mode, "ttl", strconv.FormatInt(p.TTLSeconds, 10)+"s")
	v := retentionView(policies, p.ChannelUUID)
	return &sharkfinv1.UpdateAttachmentRetentionPolicyResponse{Policy: v.Policy, Effective: v.Effective, FortPolicy: v.FortPolicy}, nil
}

// --- background work ---

// retain removes the attachments that the retention policies no longer keep, in
// batches. It returns their IDs.
func (m *MediaService) retain(ctx context.Context) (removed []string) {
	for ctx.Err() == nil {
		n, err := m.retainBatch(ctx, &removed)
		if err != nil {
			if !errors.Is(err, domain.ErrPruneStale) { // the next sweep tries again
				log.Warn("storage: retention", "err", err)
			}
			return removed
		}
		if n < domain.MaxAttachmentsPerPrune {
			return removed
		}
	}
	return removed
}

func (m *MediaService) retainBatch(ctx context.Context, removed *[]string) (int, error) {
	policies, err := m.store.ListRetentionPolicies(ctx)
	if err != nil {
		return 0, err
	}
	on := false
	for _, p := range policies {
		on = on || p.Mode == domain.RetentionTTL
	}
	if !on {
		return 0, nil
	}
	now := m.now().UTC()
	rows, err := m.store.AttachmentStorage(ctx, now)
	if err != nil {
		return 0, err
	}
	var set []*domain.StoredAttachment
	for i := range rows {
		a := &rows[i]
		p := policies.Effective(a.ChannelUUID)
		if p.Mode == domain.RetentionTTL && !a.Pending && !a.Protected() &&
			a.AttachedAt.Before(now.Add(-time.Duration(p.TTLSeconds)*time.Second)) {
			set = append(set, a)
		}
	}
	if len(set) == 0 {
		return 0, nil
	}
	slices.SortFunc(set, byAge)
	set = set[:min(len(set), domain.MaxAttachmentsPerPrune)]
	plan := removalPlan(set, policies)
	if _, err := m.store.RemoveAttachments(ctx, plan, domain.RemovalRetention, nil, now); err != nil {
		return 0, err
	}
	*removed = append(*removed, plan.AttachmentIDs...)
	log.Info("storage: attachments removed by retention", "count", len(set))
	return len(set), nil
}

// collectUnused deletes the queued files that nothing refers to. One that can't be
// deleted stays queued for the next sweep.
func (m *MediaService) collectUnused(ctx context.Context) (deleted []string) {
	const batch = 100
	backend, after := m.cfg.Store.Backend(), ""
	for ctx.Err() == nil {
		files, err := m.store.ClaimUnusedFiles(ctx, backend, after, batch)
		if err != nil {
			log.Warn("storage: list unused files", "err", err)
			return deleted
		}
		for _, f := range files {
			after = f.ObjectKey
			err := m.cfg.Store.Delete(ctx, f.ObjectKey)
			if f.Poster {
				err = errors.Join(err, m.cfg.Store.Delete(ctx, posterKey(domain.Attachment{ObjectKey: f.ObjectKey})))
			}
			if err == nil {
				err = m.objectDeleted(ctx, backend, f.ObjectKey)
			}
			if err == nil {
				err = m.store.ForgetUnusedFile(ctx, backend, f.ObjectKey)
			}
			if err != nil {
				log.Warn("storage: delete unused file", "key", f.ObjectKey, "err", err)
				continue
			}
			deleted = append(deleted, f.ObjectKey)
		}
		if len(files) < batch {
			return deleted
		}
	}
	return deleted
}

// discard deletes the file of an attachment that is gone, or queues it when that
// fails.
func (m *MediaService) discard(ctx context.Context, a domain.Attachment) {
	err := m.deleteBlobs(ctx, a)
	if err == nil {
		// The row's deletion queued it. It stays queued if this fails.
		if err := m.objectDeleted(context.WithoutCancel(ctx), a.Backend, a.ObjectKey); err != nil {
			log.Warn("media: forget deleted blob", "key", a.ObjectKey, "err", err)
		}
		return
	}
	log.Warn("media: delete blob", "key", a.ObjectKey, "err", err)
	if err := m.store.QueueUnusedFile(context.WithoutCancel(ctx), domain.UnusedFile{Backend: a.Backend, ObjectKey: a.ObjectKey,
		Bytes: a.SizeBytes, Poster: isModel(a.ContentType)}, m.now()); err != nil {
		log.Warn("media: queue blob", "key", a.ObjectKey, "err", err)
	}
}

// protoRemoval returns the tombstone of a, or nil when it isn't removed.
func protoRemoval(a domain.Attachment) *sharkfinv1.AttachmentRemoval {
	if a.Removal == nil {
		return nil
	}
	out := &sharkfinv1.AttachmentRemoval{RemovedAt: timestamppb.New(a.Removal.At)}
	switch a.Removal.Reason {
	case domain.RemovalPrune:
		out.Reason = sharkfinv1.AttachmentRemovalReason_ATTACHMENT_REMOVAL_REASON_PRUNE
	case domain.RemovalRetention:
		out.Reason = sharkfinv1.AttachmentRemovalReason_ATTACHMENT_REMOVAL_REASON_RETENTION
	}
	return out
}
