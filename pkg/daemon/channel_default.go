// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

const permSetDefaultChannel = "set_default_channel"

// setChannelDefaultRequest and channelDefaultResult have the shape of
// workfort.sharkfin.v1 SetChannelDefaultRequest and SetChannelDefaultResponse,
// plus the numeric id existing clients read. Replace them with the generated
// types once a Proto release has them.
type setChannelDefaultRequest struct {
	Channel string `json:"channel"`
	Default *bool  `json:"default"`
}

type channelDefaultResult struct {
	ID      int64  `json:"id"`
	UUID    string `json:"uuid"`
	Name    string `json:"name"`
	Default bool   `json:"default"`
}

// executeChannelDefault sets whether new users join a channel. Nobody who is
// already here joins or leaves. Setting the current value again succeeds
// without a broadcast and keeps the channel's notification level.
func executeChannelDefault(
	store domain.Store,
	hub *Hub,
	polRel *policy.Reloader,
	caller auth.Identity,
	username string,
	channelRef string,
	isDefault *bool,
) (*channelDefaultResult, error) {
	ref := strings.TrimPrefix(strings.TrimSpace(channelRef), "#")
	if ref == "" {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: "channel is required"}
	}
	if isDefault == nil {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: "default is required (true or false)"}
	}
	ok, err := store.HasPermission(username, permSetDefaultChannel)
	if err != nil {
		return nil, &channelRenameError{status: http.StatusInternalServerError, message: fmt.Sprintf("check permission: %v", err)}
	}
	if !ok {
		return nil, &channelRenameError{status: http.StatusForbidden, message: "permission denied: " + permSetDefaultChannel}
	}
	ch, err := store.GetChannelByRef(ref)
	if err != nil {
		if errors.Is(err, domain.ErrChannelNotFound) {
			return nil, &channelRenameError{status: http.StatusNotFound, message: "channel not found"}
		}
		return nil, &channelRenameError{status: http.StatusInternalServerError, message: fmt.Sprintf("get channel: %v", err)}
	}
	if ch.Type != "channel" {
		return nil, &channelRenameError{status: http.StatusBadRequest, message: "a direct message cannot be a default channel"}
	}
	if !checkPolicyChannel(polRel, caller, ch.UUID, ch.Name, "manage") {
		return nil, &channelRenameError{status: http.StatusForbidden, message: "permission denied by policy: manage " + ch.Name}
	}

	changed, err := SetChannelDefault(store, ch, *isDefault)
	if err != nil {
		status := http.StatusInternalServerError
		switch {
		case errors.Is(err, domain.ErrChannelArchived):
			status = http.StatusConflict
		case errors.Is(err, domain.ErrDefaultChannelPrivate):
			status = http.StatusBadRequest
		case errors.Is(err, domain.ErrChannelNotFound):
			status = http.StatusNotFound
		}
		return nil, &channelRenameError{status: status, message: err.Error()}
	}
	if changed && hub != nil {
		hub.BroadcastChannelUpdated(ch, ch.Public, store)
	}
	return &channelDefaultResult{ID: ch.ID, UUID: ch.UUID, Name: ch.Name, Default: ch.DefaultLevel != ""}, nil
}

// SetChannelDefault turns ch's default flag on or off, updates ch, and reports
// whether that changed anything. Turning it off always works.
func SetChannelDefault(store domain.ChannelStore, ch *domain.Channel, on bool) (bool, error) {
	if on == (ch.DefaultLevel != "") {
		return false, nil
	}
	level := ""
	if on {
		if err := checkCanBeDefault(ch); err != nil {
			return false, err
		}
		level = domain.NotifyAll
	}
	if err := store.SetChannelDefault(ch.ID, level); err != nil {
		return false, err
	}
	ch.DefaultLevel = level
	return true, nil
}

func checkCanBeDefault(ch *domain.Channel) error {
	if ch.IsArchived() {
		return domain.ErrChannelArchived
	}
	if !ch.Public {
		return domain.ErrDefaultChannelPrivate
	}
	return nil
}

// joinDefaultChannels adds an identity to the default channels it may read, the
// first time it connects.
func joinDefaultChannels(store domain.Store, polRel *policy.Reloader, caller auth.Identity, ident *domain.Identity) {
	joined, err := store.HasJoinedDefaults(ident.ID)
	if err != nil || joined {
		if err != nil {
			log.Warn("identity: check default channels", "user", ident.Username, "err", err)
		}
		return
	}
	channels, err := store.ListAllChannelsWithMembership(ident.ID)
	if err != nil {
		log.Warn("identity: list default channels", "user", ident.Username, "err", err)
		return
	}
	complete := true
	for _, ch := range channels {
		if ch.DefaultLevel == "" || ch.Member || !ch.Public || ch.IsArchived() ||
			!checkPolicyChannelAccess(polRel, caller, ch.UUID, ch.Name, ch.Public, "read") {
			continue
		}
		if err := store.SetChannelNotifyLevel(ch.ID, ident.ID, ch.DefaultLevel); err != nil {
			complete = false
			log.Warn("identity: join default channel", "user", ident.Username, "channel", ch.Name, "err", err)
		}
	}
	if !complete {
		return // tried again on the next request
	}
	if err := store.MarkDefaultsJoined(ident.ID); err != nil {
		log.Warn("identity: record default channels", "user", ident.Username, "err", err)
	}
}

// migrateDefaultChannels fills the default channel flags once, at the first
// start of a version that has them: from the auto_join_channels setting, which
// decided until then, and from the --seed-channels list. It creates the listed
// channels that do not exist yet, so a new server gets them. Later starts ignore
// the list, so a renamed channel never comes back.
func migrateDefaultChannels(store domain.Store, seedChannels []string) error {
	done, err := store.GetSetting(domain.SettingDefaultChannelsMigrated)
	if err != nil && !errors.Is(err, domain.ErrSettingNotFound) {
		// Migrating again would undo what admins set since.
		return fmt.Errorf("check default channel migration: %w", err)
	}
	if done != "" {
		if len(seedChannels) > 0 {
			log.Warn("--seed-channels (SHARKFIN_SEED_CHANNELS) is ignored: default channels are set in the database; remove it from the configuration")
		}
		return nil
	}
	for _, name := range seedChannels {
		if err := createSeedChannel(store, name); err != nil {
			return err
		}
	}
	settings, err := store.ListSettings()
	if err != nil {
		return fmt.Errorf("read settings: %w", err)
	}
	levels, missing, err := domain.DefaultLevelsFromAutoJoin(store, settings)
	if err != nil {
		return err
	}
	for _, name := range missing {
		log.Warn("default channels: auto_join_channels names an unknown channel", "channel", name)
	}
	for _, name := range seedChannels {
		ch, err := store.GetChannelByRef(name)
		if errors.Is(err, domain.ErrChannelNotFound) {
			continue // createSeedChannel warned about it
		}
		if err != nil {
			return fmt.Errorf("get channel %q: %w", name, err)
		}
		if ch.Type != "channel" || checkCanBeDefault(ch) != nil {
			log.Warn("default channels: only active public channels can be default", "channel", name)
			continue
		}
		// Nobody joined these by themselves before, so new users start quietly.
		if _, ok := levels[ch.ID]; !ok {
			levels[ch.ID] = domain.NotifyMentions
		}
	}
	if err := store.ReplaceDefaultChannels(levels); err != nil {
		return err
	}
	log.Info("default channels are now set in the database", "count", len(levels))
	return nil
}

// createSeedChannel creates a public channel unless the name already refers to
// one. A name that cannot be a channel is skipped with a warning.
func createSeedChannel(store domain.Store, name string) error {
	_, err := store.GetChannelByRef(name)
	if err == nil {
		return nil
	}
	if !errors.Is(err, domain.ErrChannelNotFound) {
		return fmt.Errorf("get channel %q: %w", name, err)
	}
	if policy.IsUUID(name) || domain.ValidateChannelName(name) != nil {
		log.Warn("default channels: --seed-channels names an unknown channel", "channel", name)
		return nil
	}
	if _, err := store.CreateChannel(name, true, nil, "channel"); err != nil {
		return fmt.Errorf("create channel %q: %w", name, err)
	}
	log.Info("daemon: seeded public channel", "channel", name)
	return nil
}
