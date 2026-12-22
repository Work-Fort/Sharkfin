// SPDX-License-Identifier: Apache-2.0
package domain

import (
	"errors"
	"fmt"
	"strings"
)

// ErrDefaultChannelPrivate is returned when making a private channel a default one.
var ErrDefaultChannelPrivate = errors.New("only a public channel can be a default channel")

// AutoJoinEntry is one channel of an auto_join_channels value.
type AutoJoinEntry struct {
	Channel string
	Level   string
}

// ParseAutoJoin reads "ch1:all,ch2:mentions". A missing or unknown level means
// NotifyAll, and only a channel's first entry counts.
func ParseAutoJoin(raw string) []AutoJoinEntry {
	var out []AutoJoinEntry
	seen := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		left, right, _ := strings.Cut(part, ":")
		name := strings.TrimPrefix(strings.TrimSpace(left), "#")
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		level := strings.ToLower(strings.TrimSpace(right))
		if !ValidNotifyLevel(level) {
			level = NotifyAll
		}
		out = append(out, AutoJoinEntry{Channel: name, Level: level})
	}
	return out
}

// DefaultLevelsFromAutoJoin turns the auto_join_channels setting of a server
// from before default channel flags into flags (channel ID to level). Unset
// meant #general. It also returns the names it found no channel for.
func DefaultLevelsFromAutoJoin(store ChannelStore, settings map[string]string) (map[int64]string, []string, error) {
	raw, ok := settings[SettingAutoJoinChannels]
	if !ok {
		raw = "general:" + NotifyAll
	}
	levels := map[int64]string{}
	var missing []string
	for _, entry := range ParseAutoJoin(raw) {
		ch, err := store.GetChannelByRef(entry.Channel)
		if errors.Is(err, ErrChannelNotFound) || (err == nil && ch.Type != "channel") {
			missing = append(missing, entry.Channel)
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("get channel %q: %w", entry.Channel, err)
		}
		if _, dup := levels[ch.ID]; !dup {
			levels[ch.ID] = entry.Level
		}
	}
	return levels, missing, nil
}
