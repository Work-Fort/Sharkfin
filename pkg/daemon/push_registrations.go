// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	commonv1 "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"
	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/charmbracelet/log"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// PushConfig enables waking mobile devices.
type PushConfig struct {
	// RelayOrigin is the origin that Relay sends to, shown to clients.
	RelayOrigin string
	// Relay sends through the push relay; nil turns that off.
	Relay domain.PushSender
	// UnifiedPush sends to the devices' own endpoints, which Endpoints checks;
	// nil turns that off.
	UnifiedPush domain.PushSender
	Endpoints   domain.PushEndpointChecker
}

func (c *PushConfig) sender(t domain.PushTransport) domain.PushSender {
	switch {
	case c == nil:
		return nil
	case t == domain.PushTransportRelay:
		return c.Relay
	case t == domain.PushTransportUnifiedPush && c.Endpoints != nil:
		return c.UnifiedPush
	}
	return nil
}

const (
	maxPushDeviceLabel = 100
	maxPushWakeToken   = 4096
)

var (
	// pushRegistrationID is what fits in a path segment as it is.
	pushRegistrationID = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._~-]{0,127}$`)
	// pushWakeToken is the token68 syntax of the Authorization header.
	pushWakeToken = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)
)

// noStore keeps every answer of next out of caches, refusals too.
func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// SetPush enables push registrations.
func (h *RESTHandler) SetPush(c *PushConfig) { h.push = c }

// --- GET /api/v1/push/sender-info ---

func (h *RESTHandler) handleGetPushSenderInfo(w http.ResponseWriter, r *http.Request) {
	if _, identity := h.callerIdentity(w, r); identity == nil {
		return
	}
	key, err := h.store.PushSenderKey()
	var x string
	if err == nil {
		x, err = key.PublicX()
	}
	if err != nil {
		log.Error("rest: push sender key", "err", err)
		http.Error(w, "get push sender info failed", http.StatusInternalServerError)
		return
	}
	info := &sharkfinv1.GetPushSenderInfoResponse{
		SenderPublicKeyJwk: &commonv1.Ed25519PublicJwk{Kty: "OKP", Crv: "Ed25519", X: x},
		SenderKeyId:        key.ID,
	}
	if h.push.sender(domain.PushTransportRelay) != nil && h.push.RelayOrigin != "" {
		info.RelayOrigin = &h.push.RelayOrigin
	}
	writeWire(w, http.StatusOK, info)
}

// --- POST /api/v1/me/push-registrations ---

func (h *RESTHandler) handleRegisterPush(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	var in sharkfinv1.RegisterPushEndpointRequest
	if _, err := decodeRequest(http.MaxBytesReader(w, r.Body, 16<<10), &in); err != nil {
		// Not err: it could quote a secret from the body.
		http.Error(w, "push registration: the body must be a JSON object with either relay or unifiedpush", http.StatusBadRequest)
		return
	}
	now := time.Now().UTC()
	reg := domain.PushRegistration{IdentityID: identity.ID, Groups: caller.Groups}
	if tok, ok := auth.SessionTokenFromContext(r.Context()); ok {
		reg.SessionHash = auth.HashToken(tok)
	}

	var label string
	switch t := in.GetTransport().(type) {
	case *sharkfinv1.RegisterPushEndpointRequest_Relay:
		reg.Transport, label = domain.PushTransportRelay, t.Relay.GetDeviceLabel()
		reg.ID, reg.Generation = t.Relay.GetRegistrationId(), t.Relay.GetGeneration()
		reg.Target = domain.Secret(t.Relay.GetWakeToken())
		expires := t.Relay.GetExpiresAt()
		var problem string
		switch {
		case !pushRegistrationID.MatchString(reg.ID):
			problem = "registration_id is missing or malformed"
		case reg.Generation == 0:
			problem = "generation is required"
		case len(reg.Target) > maxPushWakeToken || !pushWakeToken.MatchString(reg.Target.Reveal()):
			problem = "wake_token is missing or malformed"
		case !expires.IsValid() || !expires.AsTime().After(now):
			problem = "expires_at must be in the future"
		}
		if problem != "" {
			http.Error(w, "push registration: "+problem, http.StatusBadRequest)
			return
		}
		at := expires.AsTime()
		reg.ExpiresAt = &at
	case *sharkfinv1.RegisterPushEndpointRequest_Unifiedpush:
		reg.Transport, label = domain.PushTransportUnifiedPush, t.Unifiedpush.GetDeviceLabel()
		reg.Target = domain.Secret(t.Unifiedpush.GetEndpointUrl())
	default:
		http.Error(w, "push registration: either relay or unifiedpush is required", http.StatusBadRequest)
		return
	}
	if h.push.sender(reg.Transport) == nil {
		http.Error(w, "push registration: "+string(reg.Transport)+" is turned off on this server", http.StatusConflict)
		return
	}
	reg.DeviceLabel = strings.TrimSpace(label)
	if utf8.RuneCountInString(reg.DeviceLabel) > maxPushDeviceLabel || strings.ContainsFunc(reg.DeviceLabel, unicode.IsControl) {
		http.Error(w, "push registration: device_label is too long or has control characters", http.StatusBadRequest)
		return
	}

	if reg.Transport == domain.PushTransportUnifiedPush {
		if err := h.push.Endpoints.CheckEndpoint(r.Context(), reg.Target.Reveal()); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		// The same endpoint again is the same registration.
		h.pushMu.Lock()
		defer h.pushMu.Unlock()
		existing, err := h.store.ListPushRegistrations(identity.ID, now)
		if err != nil {
			h.pushFailed(w, "list push registrations", identity.Username, err)
			return
		}
		reg.ID = "up_" + uuid.NewString()
		if i := slices.IndexFunc(existing, func(e domain.PushRegistration) bool {
			return e.Transport == reg.Transport && e.Target == reg.Target
		}); i >= 0 {
			reg.ID = existing[i].ID
		}
	}

	saved, err := h.store.SavePushRegistration(reg, now)
	switch {
	case errors.Is(err, domain.ErrPushStaleGeneration), errors.Is(err, domain.ErrTooManyPushRegistrations):
		http.Error(w, err.Error(), http.StatusConflict)
	case err != nil:
		h.pushFailed(w, "save push registration", identity.Username, err)
	default:
		writeWire(w, http.StatusCreated, protoPushRegistration(*saved))
	}
}

func (h *RESTHandler) pushFailed(w http.ResponseWriter, what, username string, err error) {
	log.Error("rest: "+what, "username", username, "err", err)
	http.Error(w, what+" failed", http.StatusInternalServerError)
}

// protoPushRegistration leaves out the wake token and the endpoint.
func protoPushRegistration(r domain.PushRegistration) *sharkfinv1.PushRegistrationMetadata {
	m := &sharkfinv1.PushRegistrationMetadata{
		RegistrationId: r.ID,
		Generation:     r.Generation,
		Transport:      sharkfinv1.PushTransport_PUSH_TRANSPORT_RELAY,
		CreatedAt:      timestamppb.New(r.CreatedAt),
	}
	if r.Transport == domain.PushTransportUnifiedPush {
		m.Transport = sharkfinv1.PushTransport_PUSH_TRANSPORT_UNIFIEDPUSH
	}
	if r.DeviceLabel != "" {
		m.DeviceLabel = &r.DeviceLabel
	}
	if r.ExpiresAt != nil {
		m.ExpiresAt = timestamppb.New(*r.ExpiresAt)
	}
	return m
}

// --- GET /api/v1/me/push-registrations ---

func (h *RESTHandler) handleListPushRegistrations(w http.ResponseWriter, r *http.Request) {
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	regs, err := h.store.ListPushRegistrations(identity.ID, time.Now())
	if err != nil {
		h.pushFailed(w, "list push registrations", identity.Username, err)
		return
	}
	out := &sharkfinv1.ListPushRegistrationsResponse{}
	for _, reg := range regs {
		out.Registrations = append(out.Registrations, protoPushRegistration(reg))
	}
	writeWire(w, http.StatusOK, out)
}

// --- DELETE /api/v1/me/push-registrations/{registration_id} ---

func (h *RESTHandler) handleDeletePushRegistration(w http.ResponseWriter, r *http.Request) {
	_, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	// Repeating it is no error: a device does so until it gets an answer.
	if err := h.store.DeletePushRegistration(identity.ID, r.PathValue("registration_id")); err != nil {
		h.pushFailed(w, "delete push registration", identity.Username, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
