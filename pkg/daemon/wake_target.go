// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"unicode/utf8"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// Lets a subscriber of the wake stream ask, right before it starts an agent,
// whether an offline_channel_message still holds, by the contract in
// workfort/sharkfin/v1/wake.proto. The proof and its key never go into a log.

const (
	wakeProofKeyBytes = 32
	// wakeProofDomain is part of what is signed, so that a later format can't be
	// taken for this one.
	wakeProofDomain = "sharkfin wake target v1"

	maxWakeCheckBytes = 64 << 10
)

// wakeBinding is what a target_proof is bound to, besides the event name.
type wakeBinding struct {
	subscriberID string
	channelUUID  string
	targetID     string
	target       string
	messageID    int64
	generation   int64 // of the opt-in
}

func (b wakeBinding) proof(key []byte) (string, error) {
	// An array of JSON strings and numbers: no two bindings look the same.
	bound, err := json.Marshal([]any{
		wakeProofDomain, wakeEventOfflineChannelMessage, b.subscriberID, b.channelUUID, b.targetID, b.target, b.messageID, b.generation,
	})
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(bound)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// wakeProofKey returns the stored key, or domain.ErrSettingNotFound when none
// was made yet. A damaged one is an error and is never replaced.
func wakeProofKey(store domain.SettingsStore) ([]byte, error) {
	raw, err := store.GetSetting(domain.SettingWakeProofKey)
	if err != nil {
		return nil, err
	}
	return parseWakeProofKey(raw)
}

func parseWakeProofKey(raw string) ([]byte, error) {
	key, err := hex.DecodeString(raw)
	if err != nil || len(key) != wakeProofKeyBytes {
		return nil, errors.New("the stored wake proof key is damaged") // without its value
	}
	return key, nil
}

// ensureWakeProofKey is wakeProofKey that makes the key on first use. Of several
// servers that do so at once, all get the same one.
func ensureWakeProofKey(store domain.SettingsStore) ([]byte, error) {
	key, err := wakeProofKey(store)
	if !errors.Is(err, domain.ErrSettingNotFound) {
		return key, err
	}
	key = make([]byte, wakeProofKeyBytes)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("make wake proof key: %w", err)
	}
	raw, err := store.InitSetting(domain.SettingWakeProofKey, hex.EncodeToString(key))
	if err != nil {
		return nil, err
	}
	return parseWakeProofKey(raw)
}

// wakeEventsForSubscriber is wakeEventsFor with the proofs for one subscriber.
// An offline_channel_message without one is of no use, so it is left out.
func (h *RESTHandler) wakeEventsForSubscriber(pol *policy.Policy, msg domain.MessageEvent, subscriberID string) []WakeEvent {
	generations := make(map[string]int64, len(msg.ChannelWakes))
	for _, w := range msg.ChannelWakes {
		generations[w.IdentityID] = w.Generation
	}
	var key []byte
	var out []WakeEvent
	for _, ev := range h.wakeEventsFor(pol, msg) {
		if ev.Event == wakeEventOfflineChannelMessage {
			var err error
			if key == nil {
				key, err = ensureWakeProofKey(h.store)
			}
			if err == nil {
				ev.TargetProof, err = wakeBinding{
					subscriberID: subscriberID, channelUUID: ev.ChannelUUID, targetID: ev.TargetID, target: ev.Target,
					messageID: ev.MessageID, generation: generations[ev.TargetID],
				}.proof(key)
			}
			if err != nil {
				log.Error("wake: prove event", "message", ev.MessageID, "target", ev.TargetID, "err", err)
				continue
			}
		}
		out = append(out, ev)
	}
	return out
}

// --- POST /api/v1/wake/check-target ---

func (h *RESTHandler) handleCheckWakeTarget(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !h.canSubscribeWake(caller, identity) {
		http.Error(w, "forbidden: not a wake subscriber", http.StatusForbidden)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWakeCheckBytes))
	if err != nil {
		http.Error(w, "read request body failed", http.StatusBadRequest)
		return
	}
	if !utf8.Valid(body) {
		http.Error(w, "request body is not valid UTF-8", http.StatusBadRequest)
		return
	}
	var req sharkfinv1.CheckWakeTargetRequest
	if _, err := decodeRequest(bytes.NewReader(body), &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.GetChannelUuid() == "" || req.GetTargetId() == "" || req.GetTarget() == "" || req.GetMessageId() <= 0 {
		http.Error(w, "channel_uuid, target_id, target and a message_id above 0 are required", http.StatusBadRequest)
		return
	}
	eligible, err := h.wakeTargetHolds(identity.ID, &req)
	if err != nil {
		log.Error("wake: check target", "subscriber", identity.ID, "message", req.GetMessageId(), "err", err)
		http.Error(w, "wake target check unavailable", http.StatusServiceUnavailable)
		return
	}
	writeProto(w, http.StatusOK, &sharkfinv1.CheckWakeTargetResponse{Eligible: &eligible})
}

// wakeTargetHolds reports whether the event that req describes was sent to this
// subscriber and may still start its target. It changes nothing. An error means
// that it can't tell.
func (h *RESTHandler) wakeTargetHolds(subscriberID string, req *sharkfinv1.CheckWakeTargetRequest) (bool, error) {
	pol := h.policy.Current()
	if pol == nil {
		return false, errors.New("no policy")
	}
	key, err := wakeProofKey(h.store)
	if errors.Is(err, domain.ErrSettingNotFound) {
		return false, nil // no proof was ever made
	}
	if err != nil {
		return false, err
	}
	// Opting out removes the record, so this opt-in is the one of the post.
	optIn, err := h.store.GetChannelWakeDelivery(req.GetMessageId(), req.GetTargetId())
	if err != nil || optIn == nil {
		return false, err
	}
	want, err := wakeBinding{
		subscriberID: subscriberID, channelUUID: req.GetChannelUuid(), targetID: req.GetTargetId(), target: req.GetTarget(),
		messageID: req.GetMessageId(), generation: optIn.Generation,
	}.proof(key)
	if err != nil {
		return false, err
	}
	if !hmac.Equal([]byte(req.GetTargetProof()), []byte(want)) {
		return false, nil
	}
	ch, err := h.store.GetChannelByID(optIn.ChannelID)
	if errors.Is(err, domain.ErrChannelNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if ch.UUID != req.GetChannelUuid() || ch.Type != "channel" || ch.IsArchived() {
		return false, nil
	}
	ident, err := h.store.GetIdentityByID(optIn.IdentityID)
	if err != nil {
		return false, err
	}
	if ident.Username != req.GetTarget() || !pol.CanWakeTarget(targetPerson(*ident), ident.Type) {
		return false, nil
	}
	return canChannelWake(h.store, h.policy, ident, ch)
}
