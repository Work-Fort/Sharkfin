// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

// errSettingStore marks a failure of the database, not of the request.
var errSettingStore = errors.New("set setting failed")

// ServerSettings returns the settings an admin may see. auto_join_channels is
// read from the default channel flags.
func ServerSettings(store domain.Store) (map[string]string, error) {
	settings, err := store.ListSettings()
	if err != nil {
		return nil, err
	}
	if settings == nil {
		settings = map[string]string{}
	}
	for k := range settings {
		if domain.IsSecretSetting(k) {
			delete(settings, k)
		}
	}
	delete(settings, domain.SettingDefaultChannelsMigrated)
	delete(settings, domain.SettingPolicyUnified)

	channels, err := store.ListAllChannelsWithMembership("")
	if err != nil {
		return nil, err
	}
	var defaults []string
	for _, ch := range channels {
		if ch.DefaultLevel != "" {
			defaults = append(defaults, ch.Name+":"+ch.DefaultLevel)
		}
	}
	settings[domain.SettingAutoJoinChannels] = strings.Join(defaults, ",")
	return settings, nil
}

// SetServerSetting validates and stores one setting and returns the stored
// value. Setting auto_join_channels replaces the default channel flags. It
// checks no rights: requests go through executeSetSetting.
func SetServerSetting(store domain.Store, key, value string) (string, error) {
	normalized, _, err := setServerSetting(store, key, value)
	return normalized, err
}

// executeSetSetting is SetServerSetting for a request: REST, MCP and WS all
// come through here. Only a super_admin may change settings, which covers the
// rights on every channel that auto_join_channels changes. That setting sends
// the same events as channel_set_default.
func executeSetSetting(store domain.Store, hub *Hub, polRel *policy.Reloader, username, key, value string) (string, error) {
	if status, err := requireSuperAdmin(authorizer{store, polRel}, username, policy.CapSettingsAdmin, "change server settings"); err != nil {
		if status >= http.StatusInternalServerError {
			return "", fmt.Errorf("%w: %w", errSettingStore, err)
		}
		return "", &channelRenameError{status: status, message: err.Error()}
	}
	normalized, flagged, err := setServerSetting(store, key, value)
	if err != nil {
		return "", err
	}
	if hub != nil {
		for _, ch := range flagged {
			hub.BroadcastChannelUpdated(ch, ch.Access(), store)
		}
	}
	return normalized, nil
}

// setServerSetting stores a setting. For auto_join_channels it returns the
// channels that became or stopped being default.
func setServerSetting(store domain.Store, key, value string) (string, []*domain.Channel, error) {
	normalized, err := validateAndNormalizeSetting(key, value)
	if err != nil {
		return "", nil, err
	}
	if key != domain.SettingAutoJoinChannels {
		if err := store.SetSetting(key, normalized); err != nil {
			return "", nil, fmt.Errorf("%w: %w", errSettingStore, err)
		}
		return normalized, nil, nil
	}

	levels := map[int64]string{}
	for _, entry := range domain.ParseAutoJoin(normalized) {
		ch, err := store.GetChannelByRef(entry.Channel)
		if errors.Is(err, domain.ErrChannelNotFound) || (err == nil && ch.Type != "channel") {
			return "", nil, fmt.Errorf("unknown channel %q in %s", entry.Channel, key)
		}
		if err != nil {
			return "", nil, fmt.Errorf("%w: %w", errSettingStore, err)
		}
		// A channel that was made private or archived later may stay in the list.
		if ch.DefaultLevel == "" {
			if err := checkCanBeDefault(ch); err != nil {
				return "", nil, fmt.Errorf("#%s: %w", ch.Name, err)
			}
		}
		levels[ch.ID] = entry.Level
	}

	channels, err := store.ListAllChannelsWithMembership("")
	if err != nil {
		return "", nil, fmt.Errorf("%w: %w", errSettingStore, err)
	}
	var flagged []*domain.Channel
	for i := range channels {
		ch := &channels[i].Channel
		level := levels[ch.ID]
		if level == ch.DefaultLevel {
			continue
		}
		if (level == "") != (ch.DefaultLevel == "") {
			flagged = append(flagged, ch)
		}
		ch.DefaultLevel = level
	}
	if err := store.ReplaceDefaultChannels(levels); err != nil {
		return "", nil, fmt.Errorf("%w: %w", errSettingStore, err)
	}
	return normalized, flagged, nil
}
