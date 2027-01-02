// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/charmbracelet/log"
	"golang.org/x/sync/singleflight"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/media"
	"github.com/Work-Fort/sharkfin/pkg/unfurl"
)

const (
	linkPreviewTTL = 24 * time.Hour
	// linkPreviewFailedTTL is for pages without a preview, and those that failed.
	linkPreviewFailedTTL = time.Hour
	linkPreviewWorkers   = 4
	linkPreviewQueue     = 256
	linkPreviewStoreTime = 30 * time.Second
	// linkPreviewURLTTL is how long a direct link to a picture works. Clients ask
	// for a new one each time.
	linkPreviewURLTTL = 5 * time.Minute
	// linkPreviewGrace keeps an expired result for a message that is being sent.
	linkPreviewGrace      = time.Hour
	linkPreviewPruneBatch = 100
	linkPreviewPruneMax   = 50 // batches in one sweep
	linkPreviewKeyPrefix  = "link-previews/"

	errNoLinkPreviewMessage = "message not found"
)

// LinkPreviewConfig turns on previews of the links in messages.
type LinkPreviewConfig struct {
	// Transport replaces the one that only connects to public addresses, for tests.
	Transport http.RoundTripper
	// OwnURLs are addresses of this server, whose links get no preview. Those of
	// public share links are always left out.
	OwnURLs []string
}

// linkPreviewer reads the pages that messages link to, in a few workers.
type linkPreviewer struct {
	store    domain.Store
	hub      *Hub
	media    *MediaService // nil without pictures
	fetcher  *unfurl.Fetcher
	ownHosts []string

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	queue  chan int64 // message IDs
	// reading joins the reads of one URL that several messages have.
	reading singleflight.Group
}

// newLinkPreviewer starts the workers. They stop when ctx ends, and with Close.
// Messages they didn't get to stay pending, and are read after the next start.
func newLinkPreviewer(ctx context.Context, store domain.Store, hub *Hub, m *MediaService, cfg LinkPreviewConfig) *linkPreviewer {
	p := &linkPreviewer{store: store, hub: hub, media: m, queue: make(chan int64, linkPreviewQueue)}
	for _, raw := range cfg.OwnURLs {
		if h := hostOf(raw); h != "" {
			p.ownHosts = append(p.ownHosts, h)
		}
	}
	p.fetcher = unfurl.New(unfurl.Options{Transport: cfg.Transport, Skip: p.isOwn})
	p.ctx, p.cancel = context.WithCancel(ctx)
	for range linkPreviewWorkers {
		p.wg.Go(p.work)
	}
	p.wg.Go(p.resume)
	return p
}

// Close ends the work and waits for it.
func (p *linkPreviewer) Close() {
	p.cancel()
	p.wg.Wait()
	p.fetcher.Close()
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func (p *linkPreviewer) isOwn(u *url.URL) bool {
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	return slices.Contains(p.ownHosts, host) || (p.media != nil && host == hostOf(p.media.publicShareBaseURL()))
}

// begin records the links of a message that is about to be announced, and returns
// its previews. Call start once it was.
func (p *linkPreviewer) begin(msg domain.Message) domain.LinkPreviews {
	links := unfurl.Extract(msg.Body, p.isOwn)
	if len(links) == 0 {
		return domain.LinkPreviews{}
	}
	urls := make([]domain.PreviewURL, len(links))
	for i, u := range links {
		urls[i] = domain.PreviewURL{Hash: unfurl.Hash(u), URL: u}
	}
	err := p.store.BeginLinkPreviews(msg.ID, urls, time.Now())
	if err == nil {
		var out domain.LinkPreviews
		if out, err = p.store.GetLinkPreviews(msg.ID); err == nil {
			return out
		}
	}
	log.Warn("link previews: begin", "message_id", msg.ID, "err", err)
	return domain.LinkPreviews{}
}

// start reads the links of a message that was announced with the previews was.
func (p *linkPreviewer) start(messageID int64, was domain.LinkPreviews) {
	if !was.Pending && len(was.Items) == 0 {
		return
	}
	// The author may have removed them before others got the message, which then
	// still had them.
	now, err := p.store.GetLinkPreviews(messageID)
	if err != nil {
		log.Warn("link previews: read state", "message_id", messageID, "err", err)
	} else if now.Removed {
		p.hub.BroadcastLinkPreviews(messageID, p.store)
		return
	}
	if !was.Pending {
		return
	}
	select {
	case p.queue <- messageID:
	default:
		log.Warn("link previews: too many at once, leaving out those of a message", "message_id", messageID)
		p.settle(messageID)
	}
}

// resume queues the messages that were pending when the server stopped.
func (p *linkPreviewer) resume() {
	var after int64
	for {
		ids, err := p.store.ListPendingLinkPreviews(after, linkPreviewQueue)
		if err != nil {
			log.Warn("link previews: list pending", "err", err)
		}
		if len(ids) == 0 {
			return
		}
		for _, id := range ids {
			select {
			case p.queue <- id:
			case <-p.ctx.Done():
				return
			}
			after = id
		}
	}
}

func (p *linkPreviewer) work() {
	for {
		select {
		case <-p.ctx.Done():
			return
		case id := <-p.queue:
			if p.ctx.Err() != nil {
				return
			}
			p.preview(id)
		}
	}
}

// preview reads the links of a message and tells its readers.
func (p *linkPreviewer) preview(messageID int64) {
	urls, err := p.store.ListPreviewURLs(messageID)
	if err != nil {
		log.Warn("link previews: list links", "message_id", messageID, "err", err)
	}
	var wg sync.WaitGroup
	for _, u := range urls {
		wg.Go(func() {
			if _, err, _ := p.reading.Do(u.Hash, func() (any, error) { return nil, p.read(u) }); err != nil && p.ctx.Err() == nil {
				log.Warn("link previews: store page", "message_id", messageID, "err", err)
			}
		})
	}
	wg.Wait()
	if p.ctx.Err() == nil {
		p.settle(messageID)
	}
}

// settle ends pending and tells the readers, unless the previews were removed.
func (p *linkPreviewer) settle(messageID int64) {
	changed, err := p.store.SettleLinkPreviews(messageID)
	if err != nil {
		log.Warn("link previews: settle", "message_id", messageID, "err", err)
	} else if changed {
		p.hub.BroadcastLinkPreviews(messageID, p.store)
	}
}

// read reads the page at a URL into the cache, unless it has a current result. A
// page that can't be read is a result too.
func (p *linkPreviewer) read(u domain.PreviewURL) error {
	if fresh, err := p.store.LinkPreviewFresh(u.Hash, time.Now()); err != nil || fresh {
		return err
	}
	page, err := p.fetcher.Fetch(p.ctx, u.URL, p.media != nil)
	if p.ctx.Err() != nil {
		return p.ctx.Err() // says nothing about the page
	}
	now := time.Now()
	out := domain.CachedLinkPreview{
		LinkPreviewCard: domain.LinkPreviewCard{PreviewURL: u}, Status: domain.LinkPreviewReady,
		FetchedAt: now, ExpiresAt: now.Add(linkPreviewTTL),
	}
	if err != nil {
		out.Status, out.ExpiresAt = domain.LinkPreviewError, now.Add(linkPreviewFailedTTL)
		if errors.Is(err, unfurl.ErrNoPreview) {
			out.Status = domain.LinkPreviewEmpty
		}
		log.Debug("link previews: no preview", "status", out.Status, "err", err)
		return p.save(out)
	}
	out.SiteName, out.Title, out.Description = page.SiteName, page.Title, page.Description
	out.ThemeColor, out.CardType = page.ThemeColor, page.CardType
	if out.Image, err = p.keep(page.Image); err != nil {
		log.Warn("link previews: store image", "err", err)
		out.CardType = unfurl.CardText
	} else if page.Image != nil {
		out.ImageAlt = page.ImageAlt
	}
	if out.Icon, err = p.keep(page.Icon); err != nil {
		log.Warn("link previews: store icon", "err", err)
	}
	if p.ctx.Err() != nil { // the pictures may be missing because of that
		if p.media != nil {
			p.media.discardPreviews(p.ctx, out.Image.Key, out.Icon.Key)
		}
		return p.ctx.Err()
	}
	return p.save(out)
}

// keep stores a picture under a new key.
func (p *linkPreviewer) keep(a *unfurl.Asset) (domain.PreviewAsset, error) {
	if a == nil || p.media == nil {
		return domain.PreviewAsset{}, nil
	}
	out := domain.PreviewAsset{Key: linkPreviewKeyPrefix + rand.Text(), ContentType: a.ContentType, Width: a.Width, Height: a.Height}
	ctx, cancel := context.WithTimeout(p.ctx, linkPreviewStoreTime)
	defer cancel()
	if err := p.media.cfg.Store.Put(ctx, out.Key, bytes.NewReader(a.Data), int64(len(a.Data)), a.ContentType); err != nil {
		p.media.discardPreviews(p.ctx, out.Key) // a part of it may be there
		return domain.PreviewAsset{}, err
	}
	return out, nil
}

func (p *linkPreviewer) save(c domain.CachedLinkPreview) error {
	unused, err := p.store.SaveLinkPreview(c)
	if err != nil {
		unused = []string{c.Image.Key, c.Icon.Key}
	}
	if p.media != nil {
		p.media.discardPreviews(p.ctx, unused...)
	}
	return err
}

// discardPreviews deletes pictures of link previews. It does so also when ctx has
// ended, since nothing refers to them any more.
func (m *MediaService) discardPreviews(ctx context.Context, keys ...string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), linkPreviewStoreTime)
	defer cancel()
	for _, k := range keys {
		if k != "" {
			m.discard(ctx, domain.Attachment{Backend: m.cfg.Store.Backend(), ObjectKey: k})
		}
	}
}

// pruneLinkPreviews deletes expired results that no message shows.
func (m *MediaService) pruneLinkPreviews(ctx context.Context) {
	for range linkPreviewPruneMax {
		if ctx.Err() != nil {
			return
		}
		n, unused, err := m.store.PruneLinkPreviews(m.now().Add(-linkPreviewGrace), linkPreviewPruneBatch)
		if err != nil {
			log.Warn("link previews: prune", "err", err)
		}
		for _, k := range unused {
			m.discardPreviews(ctx, k)
		}
		if n < linkPreviewPruneBatch {
			return
		}
	}
}

// settlePendingLinkPreviews ends what an earlier run with previews left pending.
func settlePendingLinkPreviews(store domain.Store) error {
	var after int64
	for {
		ids, err := store.ListPendingLinkPreviews(after, 500)
		if err != nil || len(ids) == 0 {
			return err
		}
		for _, id := range ids {
			if _, err := store.SettleLinkPreviews(id); err != nil {
				return err
			}
			after = id
		}
	}
}

// protoLinkPreviews returns the previews of a message. The links to their pictures
// are paths on this server; there are none without a media service.
func protoLinkPreviews(m *MediaService, messageID int64, previews domain.LinkPreviews) []*sharkfinv1.LinkPreview {
	var out []*sharkfinv1.LinkPreview
	for _, p := range previews.Items {
		v := &sharkfinv1.LinkPreview{
			Url: p.URL, SiteName: p.SiteName, Title: p.Title, Description: p.Description, ThemeColor: p.ThemeColor, CardType: p.CardType,
		}
		base := fmt.Sprintf("/api/v1/messages/%d/link-previews/%d/", messageID, p.Position)
		if m != nil && p.Image.Key != "" {
			v.ImageUrl, v.ImageAlt = base+"image", p.ImageAlt
			v.ImageWidth, v.ImageHeight = int32(p.Image.Width), int32(p.Image.Height)
		} else {
			v.CardType = unfurl.CardText
		}
		if m != nil && p.Icon.Key != "" {
			v.IconUrl = base + "icon"
		}
		out = append(out, v)
	}
	return out
}

// withoutLinkPreviews is a message for an agent's tools, which have the link
// itself: previews would only add text by strangers. Nor do they need the
// service card, whose body says the same.
func withoutLinkPreviews(m *sharkfinv1.ChannelMessage) *sharkfinv1.ChannelMessage {
	m.LinkPreviews, m.LinkPreviewsPending, m.LinkPreviewsRemoved = nil, false, false
	m.ServiceCard = nil
	return m
}

// setLinkPreviews turns on previews of the links in new messages.
func (h *Hub) setLinkPreviews(p *linkPreviewer) {
	h.mu.Lock()
	h.previews = p
	h.mu.Unlock()
}

// BroadcastLinkPreviews sends everyone who can read a message its previews as they
// are now.
func (h *Hub) BroadcastLinkPreviews(messageID int64, store domain.Store) {
	// Read and sent in one go, so that previews never arrive after their removal.
	h.previewsMu.Lock()
	defer h.previewsMu.Unlock()
	msg, err := store.GetMessageByID(messageID)
	if err != nil {
		if !errors.Is(err, domain.ErrMessageNotFound) {
			log.Warn("link previews: get message", "message_id", messageID, "err", err)
		}
		return
	}
	ch, err := store.GetChannelByID(msg.ChannelID)
	if err != nil {
		log.Warn("link previews: get channel", "message_id", messageID, "err", err)
		return
	}
	h.mu.RLock()
	m := h.media
	h.mu.RUnlock()
	data := marshalEvent(domain.EventLinkPreviews, &sharkfinv1.MessageLinkPreviewsUpdated{
		Channel: ch.Name, MessageId: msg.ID, Seq: msg.Seq,
		LinkPreviews:        protoLinkPreviews(m, msg.ID, msg.LinkPreviews),
		LinkPreviewsPending: msg.LinkPreviews.Pending, LinkPreviewsRemoved: msg.LinkPreviews.Removed,
	})
	h.sendToChannelReaders(data, ch.ID, ch.UUID, ch.Name, ch.Type, ch.Access(), store)
}

// previewedMessage returns the message {id} when the caller can read it. Otherwise
// it answers as for a message that doesn't exist, whatever the reason.
func (h *RESTHandler) previewedMessage(w http.ResponseWriter, r *http.Request) (*domain.Message, *domain.Identity) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return nil, nil
	}
	notFound := func() (*domain.Message, *domain.Identity) {
		http.Error(w, errNoLinkPreviewMessage, http.StatusNotFound)
		return nil, nil
	}
	failed := func(err error) (*domain.Message, *domain.Identity) {
		log.Error("rest: link previews", "err", err)
		http.Error(w, "get message failed", http.StatusInternalServerError)
		return nil, nil
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return notFound()
	}
	if ok, err := (authorizer{h.store, h.policy}).Has(identity.Username, "history"); err != nil {
		return failed(err)
	} else if !ok {
		return notFound()
	}
	msg, err := h.store.GetMessageByID(id)
	if errors.Is(err, domain.ErrMessageNotFound) {
		return notFound()
	} else if err != nil {
		return failed(err)
	}
	ch, err := h.store.GetChannelByID(msg.ChannelID)
	if err != nil {
		return failed(err)
	}
	if ok, err := checkReadChannel(h.store, h.policy, caller, ch, identity.ID); err != nil {
		return failed(err)
	} else if !ok {
		return notFound()
	}
	return msg, identity
}

// --- DELETE /api/v1/messages/{id}/link-previews ---
//
// Only the author removes the previews of a message. They don't come back.

func (h *RESTHandler) handleRemoveLinkPreviews(w http.ResponseWriter, r *http.Request) {
	msg, identity := h.previewedMessage(w, r)
	if msg == nil {
		return
	}
	if msg.IdentityID != identity.ID {
		http.Error(w, "only the author of a message can remove its link previews", http.StatusForbidden)
		return
	}
	changed, err := h.store.RemoveLinkPreviews(msg.ID, identity.ID, time.Now())
	if err != nil {
		log.Error("rest: remove link previews", "message_id", msg.ID, "err", err)
		http.Error(w, "remove link previews failed", http.StatusInternalServerError)
		return
	}
	if changed {
		h.hub.BroadcastLinkPreviews(msg.ID, h.store)
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- GET /api/v1/messages/{id}/link-previews/{index}/{asset} ---

func (h *RESTHandler) handleGetLinkPreviewAsset(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	msg, _ := h.previewedMessage(w, r)
	if msg == nil {
		return
	}
	var a domain.PreviewAsset
	for _, p := range msg.LinkPreviews.Items {
		if strconv.Itoa(p.Position) != r.PathValue("index") {
			continue
		}
		switch r.PathValue("asset") {
		case "image":
			a = p.Image
		case "icon":
			a = p.Icon
		}
	}
	ext, ok := previewTypes[a.ContentType]
	if h.media == nil || a.Key == "" || !ok {
		http.Error(w, "preview not found", http.StatusNotFound)
		return
	}
	name := r.PathValue("asset") + ext
	if p, ok := h.media.cfg.Store.(media.Presigner); ok && !h.media.cfg.S3Proxy {
		target, err := p.Presign(r.Context(), a.Key, linkPreviewURLTTL, a.ContentType, media.ContentDisposition("inline", name))
		if err != nil {
			log.Error("rest: presign link preview", "message_id", msg.ID, "err", err)
			http.Error(w, "get preview failed", http.StatusInternalServerError)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Location", target)
		w.WriteHeader(http.StatusTemporaryRedirect)
		return
	}
	// A key names one file for good, so it does for a hash.
	h.media.serveBlob(w, r, &domain.Attachment{
		ObjectKey: a.Key, SHA256: strings.TrimPrefix(a.Key, linkPreviewKeyPrefix), Filename: name, ContentType: a.ContentType, SizeBytes: linkPreviewMaxBytes,
	}, "inline", "private, max-age=3600")
}

// linkPreviewMaxBytes is for the time limit of a download: the size isn't stored.
const linkPreviewMaxBytes = 5 << 20

// previewTypes are the types that are served, with their file name extension.
// SVG isn't one of them: it can run scripts.
var previewTypes = map[string]string{
	"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp", "image/x-icon": ".ico",
}
