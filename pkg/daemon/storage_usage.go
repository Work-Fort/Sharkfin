// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	commonv1 "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/charmbracelet/log"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

const (
	storageService         = "sharkfin"
	defaultStoragePageSize = 50
	maxStoragePageSize     = 200
	maxStillBytes          = 64 << 20
)

// storedObject is one file in the media store, with what still refers to it.
type storedObject struct {
	bytes      int64
	unmeasured bool
	refs       int
	pinned     bool  // one of them can't be pruned now
	channel    int64 // of all of them; 0 if they are in several channels
}

func objectOf(a *domain.StoredAttachment) string { return a.Backend + "\x00" + a.ObjectKey }

// storageSnapshot is one read of the attachments, by file.
type storageSnapshot struct {
	asOf    time.Time
	rows    []domain.StoredAttachment
	objects map[string]*storedObject
}

func newStorageSnapshot(asOf time.Time, rows []domain.StoredAttachment) *storageSnapshot {
	s := &storageSnapshot{asOf: asOf, rows: rows, objects: map[string]*storedObject{}}
	for i := range rows {
		a := &rows[i]
		o := s.objects[objectOf(a)]
		if o == nil {
			o = &storedObject{channel: a.ChannelID}
			s.objects[objectOf(a)] = o
		}
		o.bytes = max(o.bytes, a.Bytes)
		o.unmeasured = o.unmeasured || a.Unmeasured
		if o.refs > 0 && o.channel != a.ChannelID {
			o.channel = 0
		} else {
			o.channel = a.ChannelID
		}
		o.refs++
		o.pinned = o.pinned || !cleanable(a)
	}
	return s
}

// cleanable reports whether cleanup could remove a: it was sent and nothing
// protects it.
func cleanable(a *domain.StoredAttachment) bool {
	return !a.Pending && !a.Protected()
}

// totals doesn't depend on who asks. extra is what is stored besides attachments,
// unused what waits to be deleted.
func (s *storageSnapshot) totals(extra, unused int64) (t *commonv1.StorageTotals, unmeasured bool) {
	live, reclaimable := extra, int64(0)
	for _, o := range s.objects {
		unmeasured = unmeasured || o.unmeasured
		live += o.bytes
		if !o.pinned {
			reclaimable += o.bytes
		}
	}
	// locked_backup_bytes is unknown, so absent: backups are made outside the daemon.
	return &commonv1.StorageTotals{LiveBytes: proto.Int64(live), EstimatedReclaimableBytes: proto.Int64(reclaimable), PendingGcBytes: proto.Int64(unused)}, unmeasured
}

// attachmentUsage adds attachments up, each file once.
type attachmentUsage struct {
	seen        map[string]bool
	live        int64
	reclaimable int64 // only files that nothing outside one channel refers to
	unmeasured  bool
}

func newAttachmentUsage() *attachmentUsage {
	return &attachmentUsage{seen: map[string]bool{}}
}

func (u *attachmentUsage) add(s *storageSnapshot, a *domain.StoredAttachment) {
	key := objectOf(a)
	if u.seen[key] {
		return
	}
	u.seen[key] = true
	o := s.objects[key]
	u.live += o.bytes
	u.unmeasured = u.unmeasured || o.unmeasured
	if !o.pinned && o.channel == a.ChannelID {
		u.reclaimable += o.bytes
	}
}

// storageBucket is one channel or direct message that the caller may read.
type storageBucket struct {
	kind, id, name string
	channel        *domain.Channel
	*attachmentUsage
}

func compareBuckets(a, b storageCursor) int {
	return cmp.Or(cmp.Compare(b.Live, a.Live), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.ID, b.ID))
}

// storageCursor is where a page ended. It holds only what the page showed.
type storageCursor struct {
	Filter string `json:"f"`
	Live   int64  `json:"b"`
	Kind   string `json:"k"`
	ID     string `json:"i"`
}

func (b *storageBucket) cursor(filter string) storageCursor {
	return storageCursor{Filter: filter, Live: b.live, Kind: b.kind, ID: b.id}
}

// pageBuckets returns one page of the buckets of a kind, "" for all.
func pageBuckets(buckets []storageBucket, kind string, size int, token string) (page []storageBucket, next string, err error) {
	if size < 0 {
		return nil, "", errors.New("page_size must not be negative")
	}
	if size == 0 {
		size = defaultStoragePageSize
	}
	size = min(size, maxStoragePageSize)
	var after *storageCursor
	if token != "" {
		raw, err := base64.RawURLEncoding.DecodeString(token)
		after = &storageCursor{}
		if err != nil || json.Unmarshal(raw, after) != nil || after.ID == "" || after.Filter != kind {
			return nil, "", errors.New("invalid page_token: start again at the first page")
		}
	}
	for _, b := range buckets {
		if (kind != "" && b.kind != kind) || (after != nil && compareBuckets(b.cursor(kind), *after) <= 0) {
			continue
		}
		if len(page) == size {
			raw, err := json.Marshal(page[size-1].cursor(kind))
			if err != nil {
				return nil, "", err
			}
			return page, base64.RawURLEncoding.EncodeToString(raw), nil
		}
		page = append(page, b)
	}
	return page, "", nil
}

func pageQuery(q url.Values) (size int, token string, err error) {
	if raw := q.Get("page_size"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 32)
		if err != nil {
			return 0, "", errors.New("page_size must be a number")
		}
		size = int(n)
	}
	return size, q.Get("page_token"), nil
}

// storageRights are what a caller may do with stored files, from their
// permissions alone.
type storageRights struct {
	totals bool // Fort-wide totals, and the effect of references one can't see
	clean  bool
}

// storageRight reports whether the caller holds a storage permission. A policy
// rule counts before the policy's rules replace the database roles too, as for
// the usage ranges: no database role gives it, except admin and super_admin. One limited to
// some channels counts for those, and when ch is nil.
func (h *RESTHandler) storageRight(caller auth.Identity, identity *domain.Identity, capability string, ch *domain.Channel) (bool, error) {
	if caller.External || identity.External {
		return false, nil
	}
	var info *policy.ChannelInfo
	if ch != nil {
		info = &policy.ChannelInfo{UUID: ch.UUID, Name: ch.Name, Public: ch.Public}
	}
	if h.policy.Current().Holds(policy.Subject{Person: caller.Principal()}, capability, info) {
		return true, nil
	}
	return authorizer{h.store, h.policy}.has(identity.Username, capability, info)
}

func (h *RESTHandler) storageRights(caller auth.Identity, identity *domain.Identity) (r storageRights, err error) {
	if r.totals, err = h.storageRight(caller, identity, policy.CapStorageView, nil); err != nil {
		return r, err
	}
	r.clean, err = h.storageRight(caller, identity, policy.CapStoragePrune, &domain.Channel{})
	return r, err
}

// readableBuckets returns the channels and direct messages with files that the
// caller may read, by channel ID. Nothing else about the others leaves it.
func (h *RESTHandler) readableBuckets(caller auth.Identity, identity *domain.Identity, s *storageSnapshot) (map[int64]*storageBucket, error) {
	out := map[int64]*storageBucket{}
	az := authorizer{h.store, h.policy}
	if ok, err := az.Has(identity.Username, "history"); err != nil || !ok {
		return out, err
	}
	used := map[int64]bool{}
	for i := range s.rows {
		used[s.rows[i].ChannelID] = true
	}
	all, err := h.store.ListAllChannelsWithMembership(identity.ID)
	if err != nil {
		return nil, err
	}
	for _, ch := range readableChannels(h.store, h.policy, caller, identity.ID, all) {
		if used[ch.ID] {
			out[ch.ID] = &storageBucket{kind: "channel", id: ch.UUID, name: ch.Name, channel: &ch.Channel}
		}
	}
	dms, err := h.store.ListDMsForUser(identity.ID)
	if err != nil {
		return nil, err
	}
	for _, dm := range dms {
		if !used[dm.ChannelID] {
			continue
		}
		ch, err := h.store.GetChannelByID(dm.ChannelID)
		if err != nil {
			return nil, err
		}
		ok, err := checkReadChannel(h.store, h.policy, caller, ch, identity.ID)
		if err != nil {
			return nil, err
		}
		if ok {
			out[dm.ChannelID] = &storageBucket{kind: "dm", id: ch.UUID, name: dm.OtherUsername, channel: ch}
		}
	}
	return out, nil
}

// visibleStorage adds up what the caller may read: every sent attachment, in
// total and by channel, largest first.
func (h *RESTHandler) visibleStorage(caller auth.Identity, identity *domain.Identity, s *storageSnapshot) (*attachmentUsage, []storageBucket, error) {
	readable, err := h.readableBuckets(caller, identity, s)
	if err != nil {
		return nil, nil, err
	}
	total := newAttachmentUsage()
	for i := range s.rows {
		a := &s.rows[i]
		b := readable[a.ChannelID]
		if b == nil || a.Pending {
			continue
		}
		if b.attachmentUsage == nil {
			b.attachmentUsage = newAttachmentUsage()
		}
		b.add(s, a)
		total.add(s, a)
	}
	var buckets []storageBucket
	for _, b := range readable {
		if b.attachmentUsage != nil {
			buckets = append(buckets, *b)
		}
	}
	slices.SortFunc(buckets, func(a, b storageBucket) int { return compareBuckets(a.cursor(""), b.cursor("")) })
	return total, buckets, nil
}

func storageFailed(w http.ResponseWriter, what string, err error) {
	log.Error("rest: "+what, "err", err)
	http.Error(w, what+" failed", http.StatusInternalServerError)
}

// --- GET /v1/storage/usage ---
//
// workfort.common.v1.StorageUsage: the same route on every service that stores
// objects.

func (h *RESTHandler) handleStorageUsage(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	size, token, err := pageQuery(r.URL.Query())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	rights, err := h.storageRights(caller, identity)
	if err != nil {
		storageFailed(w, "storage usage", err)
		return
	}
	now := time.Now()
	rows, err := h.store.AttachmentStorage(r.Context(), now)
	if err != nil {
		storageFailed(w, "storage usage", err)
		return
	}
	snap := newStorageSnapshot(now, rows)
	visible, buckets, err := h.visibleStorage(caller, identity, snap)
	if err != nil {
		storageFailed(w, "storage usage", err)
		return
	}
	page, next, err := pageBuckets(buckets, r.URL.Query().Get("bucket_kind"), size, token)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	out := &commonv1.StorageUsage{
		Service: storageService, AsOf: timestamppb.New(snap.asOf),
		VisibleLiveBytes: proto.Int64(visible.live), NextPageToken: next,
		FortTotalsWithheld: !rights.totals,
		Incomplete:         visible.unmeasured,
	}
	if rights.totals {
		custom, unmeasured, err := h.store.CustomMediaStorage(r.Context())
		if err != nil {
			storageFailed(w, "storage usage", err)
			return
		}
		unused, err := h.store.UnusedFileBytes(r.Context())
		if err != nil {
			storageFailed(w, "storage usage", err)
			return
		}
		var incomplete bool
		out.FortTotals, incomplete = snap.totals(custom, unused)
		out.Incomplete = incomplete || unmeasured > 0
	}
	if out.Incomplete {
		out.IncompleteReason = commonv1.StorageIncompleteReason_STORAGE_INCOMPLETE_REASON_NOT_MEASURED
	}
	for _, b := range page {
		pb := &commonv1.StorageBucket{Kind: b.kind, Id: b.id, Name: b.name, LiveBytes: proto.Int64(b.live)}
		// By permission alone: a missing estimate must not hint at a reference
		// from a channel that the caller can't read.
		if rights.totals && rights.clean {
			pb.EstimatedReclaimableBytes = proto.Int64(b.reclaimable)
		}
		out.Buckets = append(out.Buckets, pb)
	}
	body, err := wire.Marshal(out)
	if err != nil {
		storageFailed(w, "storage usage", fmt.Errorf("encode: %w", err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = w.Write(body)
}

// measureFiles records the sizes of posters and stills that aren't known yet:
// those from before the sizes were recorded, and stills of new custom media. Files
// in another backend than the current one stay unknown.
func (m *MediaService) measureFiles(ctx context.Context) {
	files, err := m.store.ListUnmeasuredFiles(ctx, m.cfg.Store.Backend(), 500)
	if err != nil {
		log.Warn("storage: list unmeasured files", "err", err)
		return
	}
	for _, f := range files {
		if ctx.Err() != nil {
			return
		}
		key, limit := f.ObjectKey, int64(maxStillBytes)
		if f.Kind == domain.FilePoster {
			key, limit = posterKey(domain.Attachment{ObjectKey: f.ObjectKey}), maxPosterBytes
		}
		size, err := m.blobSize(ctx, key, limit)
		if err != nil && !errors.Is(err, media.ErrNotFound) {
			log.Warn("storage: measure file", "kind", f.Kind, "id", f.ID, "err", err)
			continue
		}
		if err := m.store.SetFileBytes(ctx, f.Kind, f.ID, size); err != nil {
			log.Warn("storage: record file size", "kind", f.Kind, "id", f.ID, "err", err)
		}
	}
}

// blobSize returns the size of a small object, without reading it when the store
// can tell. It is 0 with an error.
func (m *MediaService) blobSize(ctx context.Context, key string, limit int64) (int64, error) {
	if d := m.directUploader(); d != nil {
		info, err := d.Head(ctx, key)
		return info.Size, err
	}
	data, err := m.readBlob(ctx, key, limit)
	return int64(len(data)), err
}
