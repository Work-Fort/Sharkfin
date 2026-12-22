// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Work-Fort/sharkfin/pkg/domain"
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
// value. Setting auto_join_channels replaces the default channel flags.
func SetServerSetting(store domain.Store, key, value string) (string, error) {
	normalized, err := validateAndNormalizeSetting(key, value)
	if err != nil {
		return "", err
	}
	if key != domain.SettingAutoJoinChannels {
		if err := store.SetSetting(key, normalized); err != nil {
			return "", fmt.Errorf("%w: %w", errSettingStore, err)
		}
		return normalized, nil
	}

	levels := map[int64]string{}
	for _, entry := range domain.ParseAutoJoin(normalized) {
		ch, err := store.GetChannelByRef(entry.Channel)
		if errors.Is(err, domain.ErrChannelNotFound) || (err == nil && ch.Type != "channel") {
			return "", fmt.Errorf("unknown channel %q in %s", entry.Channel, key)
		}
		if err != nil {
			return "", fmt.Errorf("%w: %w", errSettingStore, err)
		}
		// A channel that was made private or archived later may stay in the list.
		if ch.DefaultLevel == "" {
			if err := checkCanBeDefault(ch); err != nil {
				return "", fmt.Errorf("#%s: %w", ch.Name, err)
			}
		}
		levels[ch.ID] = entry.Level
	}
	if err := store.ReplaceDefaultChannels(levels); err != nil {
		return "", fmt.Errorf("%w: %w", errSettingStore, err)
	}
	return normalized, nil
}
