// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"errors"
	"net/http"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

const maxLiveDesignRequestBytes = 64 << 10

func (h *RESTHandler) liveDesigns() liveDesigns {
	return liveDesigns{store: h.store, policy: h.policy, hub: h.hub, media: h.media, handles: h.handles(), transport: transportREST}
}

// liveDesignCaller returns the caller, or false after it wrote the refusal.
func (h *RESTHandler) liveDesignCaller(w http.ResponseWriter, r *http.Request) (liveDesignCaller, bool) {
	caller, identity := h.callerIdentity(w, r)
	return liveDesignCaller{caller, identity}, identity != nil
}

func writeLiveDesignError(w http.ResponseWriter, what string, err error) {
	var refused *liveDesignRefusal
	if errors.As(err, &refused) {
		http.Error(w, refused.message, refused.status)
		return
	}
	log.Error("rest: "+what, "err", err)
	http.Error(w, what+" failed", http.StatusInternalServerError)
}

func writeLiveDesign(w http.ResponseWriter, status int, what string, d *domain.LiveDesign, err error) {
	if err != nil {
		writeLiveDesignError(w, what, err)
		return
	}
	writeProto(w, status, protoLiveDesign(d))
}

// --- POST /api/v1/live-designs ---

func (h *RESTHandler) handleStartLiveDesign(w http.ResponseWriter, r *http.Request) {
	who, ok := h.liveDesignCaller(w, r)
	if !ok {
		return
	}
	body, ok := readBody(w, r, maxLiveDesignRequestBytes)
	if !ok {
		return
	}
	var req sharkfinv1.StartLiveDesignRequest
	if err := decodeKnownRequest(bytes.NewReader(body), &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	d, err := h.liveDesigns().start(who, &req)
	writeLiveDesign(w, http.StatusCreated, "start live design", d, err)
}

// --- GET /api/v1/channels/{channel}/live-designs ---

func (h *RESTHandler) handleListLiveDesigns(w http.ResponseWriter, r *http.Request) {
	ch, _ := h.readableChannel(w, r)
	if ch == nil {
		return
	}
	out, err := h.liveDesigns().list(ch)
	if err != nil {
		writeLiveDesignError(w, "list live designs", err)
		return
	}
	writeProto(w, http.StatusOK, out)
}

// --- GET /api/v1/live-designs/{id} ---

func (h *RESTHandler) handleGetLiveDesign(w http.ResponseWriter, r *http.Request) {
	who, ok := h.liveDesignCaller(w, r)
	if !ok {
		return
	}
	l := h.liveDesigns()
	d, ch, err := l.get(who, r.PathValue("id"))
	if err != nil {
		writeLiveDesignError(w, "get live design", err)
		return
	}
	// Only this answer has can_write: every other one may reach someone else.
	out := protoLiveDesign(d)
	out.CanWrite = l.canWrite(who, d, ch)
	writeProto(w, http.StatusOK, out)
}

// --- PATCH /api/v1/live-designs/{id} ---

func (h *RESTHandler) handlePublishLiveDesign(w http.ResponseWriter, r *http.Request) {
	who, ok := h.liveDesignCaller(w, r)
	if !ok {
		return
	}
	body, ok := readBody(w, r, maxLiveDesignRequestBytes)
	if !ok {
		return
	}
	var req sharkfinv1.PublishLiveDesignRevisionRequest
	if err := decodeKnownRequest(bytes.NewReader(body), &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	d, err := h.liveDesigns().publish(who, r.PathValue("id"), &req)
	writeLiveDesign(w, http.StatusOK, "publish live design", d, err)
}

// --- POST /api/v1/live-designs/{id}/end ---

func (h *RESTHandler) handleEndLiveDesign(w http.ResponseWriter, r *http.Request) {
	who, ok := h.liveDesignCaller(w, r)
	if !ok {
		return
	}
	body, ok := readBody(w, r, maxLiveDesignRequestBytes)
	if !ok {
		return
	}
	var req sharkfinv1.EndLiveDesignRequest
	if len(bytes.TrimSpace(body)) > 0 { // every field is optional
		if err := decodeKnownRequest(bytes.NewReader(body), &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	d, err := h.liveDesigns().end(who, r.PathValue("id"), &req)
	writeLiveDesign(w, http.StatusOK, "end live design", d, err)
}

// --- POST /api/v1/live-designs/{id}/errors ---

func (h *RESTHandler) handleReportLiveDesignError(w http.ResponseWriter, r *http.Request) {
	who, ok := h.liveDesignCaller(w, r)
	if !ok {
		return
	}
	body, ok := readBody(w, r, maxLiveDesignRequestBytes)
	if !ok {
		return
	}
	var req sharkfinv1.ReportLiveDesignErrorRequest
	if err := decodeKnownRequest(bytes.NewReader(body), &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	recorded, err := h.liveDesigns().report(who, r.PathValue("id"), &req)
	if err != nil {
		writeLiveDesignError(w, "report live design error", err)
		return
	}
	writeProto(w, http.StatusAccepted, &sharkfinv1.ReportLiveDesignErrorResponse{Recorded: recorded})
}

// --- POST /api/v1/live-designs/access-check ---

// handleCheckLiveDesignAccess answers a service that serves previews, as
// handleCheckAttachmentAccess does for files. A no never says why.
func (h *RESTHandler) handleCheckLiveDesignAccess(w http.ResponseWriter, r *http.Request) {
	who, ok := h.liveDesignCaller(w, r)
	if !ok {
		return
	}
	if !h.mayCheckAccess(who.Identity, who.stored, policy.CapLiveDesignCheckAccess) {
		http.Error(w, "permission denied: "+policy.CapLiveDesignCheckAccess, http.StatusForbidden)
		return
	}
	body, ok := readBody(w, r, maxAccessCheckBytes)
	if !ok {
		return
	}
	var req sharkfinv1.CheckLiveDesignAccessRequest
	if err := decodeKnownRequest(bytes.NewReader(body), &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := errors.Join(checkOpaqueID("preview_ref", req.GetPreviewRef()), checkOpaqueID("issuer", req.GetIssuer()), checkOpaqueID("subject", req.GetSubject())); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	d, err := h.absentPersonSeesPreview(req.GetIssuer(), req.GetSubject(), req.GetPreviewRef())
	if err != nil {
		log.Error("rest: check live design access", "service", who.Username, "err", err)
		http.Error(w, "access check failed", http.StatusInternalServerError)
		return
	}
	out := &sharkfinv1.CheckLiveDesignAccessResponse{}
	if d != nil {
		out.Allowed, out.Status, out.SessionId = true, d.Status, d.ID
	}
	log.Info("audit: live design access check", "service", who.Username, "issuer", req.GetIssuer(),
		"subject", req.GetSubject(), "live_design", out.SessionId, "allowed", out.Allowed)
	writeProto(w, http.StatusOK, out)
}

// absentPersonSeesPreview returns the live design with this preview reference if
// the person that issuer knows as subject could certainly read its channel now,
// and nil otherwise. An error only means that the store failed.
func (h *RESTHandler) absentPersonSeesPreview(issuer, subject, previewRef string) (*domain.LiveDesign, error) {
	person, ident, err := h.absentReader(issuer, subject)
	if err != nil || ident == nil {
		return nil, err
	}
	d, err := h.store.GetLiveDesignByPreviewRef(previewRef)
	if errors.Is(err, domain.ErrLiveDesignNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if d.Status != domain.LiveDesignLive {
		return nil, nil
	}
	ch, err := h.store.GetChannelByID(d.ChannelID)
	if errors.Is(err, domain.ErrChannelNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if ok, err := h.absentPersonReadsChannel(person, ident, ch); err != nil || !ok {
		return nil, err
	}
	return d, nil
}
