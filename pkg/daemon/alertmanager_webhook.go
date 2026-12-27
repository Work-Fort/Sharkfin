// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

const (
	alertmanagerIdentityID       = domain.AlertmanagerAuthID
	alertmanagerUsername         = domain.AlertmanagerUsername
	alertmanagerDisplayName      = "Alertmanager"
	maxAlertmanagerAlertsSummary = 20
)

// AlertmanagerPayload represents Alertmanager's webhook v4 JSON body.
type AlertmanagerPayload struct {
	Version           string              `json:"version"`
	GroupKey          string              `json:"groupKey"`
	Status            string              `json:"status"`
	Receiver          string              `json:"receiver"`
	GroupLabels       map[string]string   `json:"groupLabels"`
	CommonLabels      map[string]string   `json:"commonLabels"`
	CommonAnnotations map[string]string   `json:"commonAnnotations"`
	ExternalURL       string              `json:"externalURL"`
	Alerts            []AlertmanagerAlert `json:"alerts"`
}

// AlertmanagerAlert represents a single alert entry inside AlertmanagerPayload.
type AlertmanagerAlert struct {
	Status       string            `json:"status"`
	Labels       map[string]string `json:"labels"`
	Annotations  map[string]string `json:"annotations"`
	StartsAt     string            `json:"startsAt,omitempty"`
	EndsAt       string            `json:"endsAt,omitempty"`
	GeneratorURL string            `json:"generatorURL,omitempty"`
	Fingerprint  string            `json:"fingerprint,omitempty"`
}

type alertmanagerWebhookHandler struct {
	store   domain.Store
	hub     *Hub
	secret  string
	channel string
}

func newAlertmanagerWebhookHandler(store domain.Store, hub *Hub, secret, channel string) http.Handler {
	ch := strings.TrimSpace(channel)
	if ch == "" {
		ch = "alerts"
	}
	return &alertmanagerWebhookHandler{
		store:   store,
		hub:     hub,
		secret:  secret,
		channel: ch,
	}
}

func (h *alertmanagerWebhookHandler) resolveChannel() string {
	if h.store != nil {
		if raw, err := h.store.GetSetting(domain.SettingAlertmanagerChannel); err == nil {
			trimmed := strings.TrimPrefix(strings.TrimSpace(raw), "#")
			if trimmed != "" && trimmed != "all" && domain.ValidateChannelName(trimmed) == nil {
				return trimmed
			}
		}
	}
	return h.channel
}

func (h *alertmanagerWebhookHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.secret == "" || !h.authorize(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1 MiB
	var payload AlertmanagerPayload
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		http.Error(w, "invalid alertmanager payload", http.StatusBadRequest)
		return
	}
	if len(payload.Alerts) == 0 && strings.TrimSpace(payload.Status) == "" {
		http.Error(w, "alertmanager payload requires status or alerts", http.StatusBadRequest)
		return
	}

	ident, err := h.store.UpsertIdentity(alertmanagerIdentityID, alertmanagerUsername, alertmanagerDisplayName, "service", "service")
	if err != nil {
		log.Error("alertmanager webhook: upsert identity", "err", err)
		http.Error(w, "identity provisioning failed", http.StatusInternalServerError)
		return
	}

	targetChannel := h.resolveChannel()
	ch, err := ensurePublicChannelWithMember(h.store, h.hub, targetChannel, ident.ID)
	if err != nil {
		log.Error("alertmanager webhook: ensure channel", "channel", targetChannel, "err", err)
		http.Error(w, "channel setup failed", http.StatusInternalServerError)
		return
	}

	body := formatAlertmanagerMessage(payload)
	metaMap := map[string]any{
		"source":      "alertmanager",
		"status":      payload.Status,
		"group_key":   payload.GroupKey,
		"receiver":    payload.Receiver,
		"alert_count": len(payload.Alerts),
	}
	if len(payload.CommonLabels) > 0 {
		metaMap["common_labels"] = payload.CommonLabels
	}
	metaBytes, _ := json.Marshal(metaMap)
	metaStr := string(metaBytes)

	mentionIDs, mentionUsernames := resolveMentions(h.store, ch.ID, ident.ID, body)
	msgID, msgSeq, err := h.store.SendMessage(ch.ID, ident.ID, body, nil, mentionIDs, &metaStr)
	if err != nil {
		log.Error("alertmanager webhook: send message", "channel", ch.Name, "err", err)
		http.Error(w, "send message failed", http.StatusInternalServerError)
		return
	}

	if h.hub != nil {
		msg := domain.Message{
			ID:         msgID,
			Seq:        msgSeq,
			ChannelID:  ch.ID,
			IdentityID: ident.ID,
			Body:       body,
			CreatedAt:  time.Now(),
			From:       ident.Username,
			FromType:   ident.Type,
			Metadata:   &metaStr,
		}
		h.hub.recordMessage(transportWebhook)
		h.hub.BroadcastMessage(ch.ID, ch.UUID, ch.Name, ch.Type, msg, mentionUsernames, nil, h.store, mentionIDs)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"id":      msgID,
		"seq":     msgSeq,
		"channel": ch.Name,
		"alerts":  len(payload.Alerts),
	})
}

func (h *alertmanagerWebhookHandler) authorize(r *http.Request) bool {
	var presented string
	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(authHeader) > len("bearer ") && strings.EqualFold(authHeader[:len("bearer ")], "bearer ") {
		presented = strings.TrimSpace(authHeader[len("bearer "):])
	} else if xs := strings.TrimSpace(r.Header.Get("X-Webhook-Secret")); xs != "" {
		presented = xs
	}
	if presented == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(presented), []byte(h.secret)) == 1
}

// ensurePublicChannelWithMember returns the named channel with the identity as a
// member. A channel it has to create is announced to connected clients.
func ensurePublicChannelWithMember(store domain.Store, hub *Hub, channelName, identityID string) (*domain.Channel, error) {
	ch, err := store.GetChannelByRef(channelName)
	if err != nil {
		var members []string
		if identityID != "" {
			members = []string{identityID}
		}
		if _, createErr := store.CreateChannel(channelName, true, members, "channel"); createErr != nil {
			// Concurrent creation may beat us; retry lookup before failing.
			chRetry, retryErr := store.GetChannelByRef(channelName)
			if retryErr != nil {
				return nil, createErr
			}
			ch = chRetry
		} else {
			created, getErr := store.GetChannelByName(channelName)
			if getErr != nil {
				return nil, getErr
			}
			if hub != nil {
				hub.BroadcastChannelUpdated(created, created.Access(), store)
			}
			return created, nil
		}
	}

	if identityID != "" {
		isMember, mErr := store.IsChannelMember(ch.ID, identityID)
		if mErr != nil {
			return nil, mErr
		}
		if !isMember {
			if addErr := store.AddChannelMember(ch.ID, identityID); addErr != nil {
				return nil, addErr
			}
		}
	}
	return ch, nil
}

func formatAlertmanagerMessage(p AlertmanagerPayload) string {
	status := strings.ToUpper(strings.TrimSpace(p.Status))
	if status == "" {
		status = "FIRING"
	}
	if len(p.Alerts) > 1 {
		status = fmt.Sprintf("%s:%d", status, len(p.Alerts))
	}

	alertName := firstNonEmptyLabel(
		p.CommonLabels["alertname"],
		p.GroupLabels["alertname"],
	)
	if alertName == "" && len(p.Alerts) > 0 {
		alertName = p.Alerts[0].Labels["alertname"]
	}
	if alertName == "" {
		alertName = "Alert"
	}

	severity := firstNonEmptyLabel(
		p.CommonLabels["severity"],
		p.GroupLabels["severity"],
	)
	if severity == "" && len(p.Alerts) > 0 {
		severity = p.Alerts[0].Labels["severity"]
	}

	var b strings.Builder
	fmt.Fprintf(&b, "[%s] %s", status, alertName)
	if severity != "" {
		fmt.Fprintf(&b, " (%s)", severity)
	}

	limit := len(p.Alerts)
	if limit > maxAlertmanagerAlertsSummary {
		limit = maxAlertmanagerAlertsSummary
	}
	for i := 0; i < limit; i++ {
		a := p.Alerts[i]
		summary := firstNonEmptyLabel(
			a.Annotations["summary"],
			a.Annotations["description"],
			p.CommonAnnotations["summary"],
			p.CommonAnnotations["description"],
		)
		scope := formatAlertScope(a.Labels)
		b.WriteByte('\n')
		b.WriteString("- ")
		if aStatus := strings.ToUpper(strings.TrimSpace(a.Status)); aStatus != "" && aStatus != strings.ToUpper(strings.TrimSpace(p.Status)) {
			fmt.Fprintf(&b, "[%s] ", aStatus)
		}
		switch {
		case summary != "" && scope != "":
			fmt.Fprintf(&b, "%s (%s)", summary, scope)
		case summary != "":
			b.WriteString(summary)
		case scope != "":
			b.WriteString(scope)
		default:
			b.WriteString("alert")
		}
	}
	if len(p.Alerts) > maxAlertmanagerAlertsSummary {
		fmt.Fprintf(&b, "\n... and %d more alerts", len(p.Alerts)-maxAlertmanagerAlertsSummary)
	}

	if ext := strings.TrimSpace(p.ExternalURL); ext != "" {
		fmt.Fprintf(&b, "\nAlertmanager: %s", ext)
	}
	return b.String()
}

func formatAlertScope(labels map[string]string) string {
	if len(labels) == 0 {
		return ""
	}
	preferred := []string{"instance", "host", "job", "service", "namespace", "pod"}
	var parts []string
	seen := make(map[string]bool)
	for _, k := range preferred {
		if v := strings.TrimSpace(labels[k]); v != "" {
			parts = append(parts, fmt.Sprintf("%s=%s", k, v))
			seen[k] = true
		}
	}
	if len(parts) == 0 {
		keys := make([]string, 0, len(labels))
		for k := range labels {
			if k != "alertname" && k != "severity" {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			if v := strings.TrimSpace(labels[k]); v != "" {
				parts = append(parts, fmt.Sprintf("%s=%s", k, v))
			}
		}
	}
	return strings.Join(parts, ", ")
}

func firstNonEmptyLabel(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

// seedInitialChannels ensures explicit channels, the Alertmanager channel (if enabled),
// and any literal non-glob channel names declared in the policy file exist as public channels.
func seedInitialChannels(store domain.Store, polRel *policy.Reloader, alertmanagerChannel string) {
	seen := make(map[string]bool)
	addName := func(raw string) {
		name := strings.TrimSpace(raw)
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		if _, err := store.GetChannelByRef(name); err == nil {
			return
		}
		if _, err := store.CreateChannel(name, true, nil, "channel"); err != nil {
			log.Warn("daemon: failed to seed channel", "channel", name, "err", err)
		} else {
			log.Info("daemon: seeded public channel", "channel", name)
		}
	}

	if alertmanagerChannel != "" {
		addName(alertmanagerChannel)
	}
	if polRel != nil {
		if pol := polRel.Current(); pol != nil {
			for _, rule := range pol.Channels {
				name := strings.TrimSpace(rule.Channel)
				if name == "" || strings.ContainsAny(name, "*?[") || policy.IsUUID(name) {
					continue
				}
				addName(name)
			}
		}
	}
}
