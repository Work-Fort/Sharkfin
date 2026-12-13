// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const watchSweepInterval = time.Minute

// watchTTL is the optional lifetime accepted by every notify-level surface
// (REST, WS, MCP). Leaving all fields empty sets a standing watch.
type watchTTL struct {
	Duration  string `json:"duration,omitempty"`
	ExpiresAt string `json:"expires_at,omitempty"`
	Permanent bool   `json:"permanent,omitempty"`
}

// deadline returns the requested expiry, or nil for a standing watch. Errors
// are safe to return to the caller.
func (t watchTTL) deadline(level string, now time.Time) (*time.Time, error) {
	duration := strings.TrimSpace(t.Duration)
	expiresAt := strings.TrimSpace(t.ExpiresAt)
	if duration == "" && expiresAt == "" {
		return nil, nil
	}
	if t.Permanent || (duration != "" && expiresAt != "") {
		return nil, errors.New("set only one of duration, expires_at, or permanent")
	}
	if level == domain.NotifyNone {
		return nil, errors.New("duration and expires_at apply only to levels all and mentions")
	}
	var deadline time.Time
	if duration != "" {
		d, err := time.ParseDuration(duration)
		if err != nil || d < time.Second {
			return nil, errors.New("duration must be at least 1s, such as 30m or 2h")
		}
		deadline = now.Add(d)
	} else {
		parsed, err := time.Parse(time.RFC3339, expiresAt)
		if err != nil || parsed.Unix() <= now.Unix() {
			return nil, errors.New("expires_at must be a future RFC 3339 time")
		}
		deadline = parsed
	}
	deadline = time.Unix(deadline.Unix(), 0).UTC()
	return &deadline, nil
}

// applyNotifyLevel stores level for identityID, temporarily when deadline is
// set. Muting a channel the identity never joined is a no-op.
func applyNotifyLevel(store domain.ChannelStore, channelID int64, identityID, level string, deadline *time.Time) error {
	if deadline != nil {
		return store.SetTemporaryChannelNotifyLevel(channelID, identityID, level, *deadline)
	}
	if level == domain.NotifyNone {
		isMember, err := store.IsChannelMember(channelID, identityID)
		if err != nil || !isMember {
			return err
		}
	}
	return store.SetChannelNotifyLevel(channelID, identityID, level)
}

// notifyResult is the reply to a successful notify-level change.
func notifyResult(channel, level string, deadline *time.Time) map[string]any {
	res := map[string]any{"channel": channel, "notify_level": level}
	if deadline != nil {
		res["expires_at"] = deadline.Format(time.RFC3339)
	}
	return res
}

type watchInfo struct {
	Channel          string `json:"channel"`
	ChannelUUID      string `json:"channel_uuid,omitempty"`
	NotifyLevel      string `json:"notify_level"`
	ExpiresAt        string `json:"expires_at,omitempty"`
	RemainingSeconds int64  `json:"remaining_seconds,omitempty"`
}

func newWatchInfo(cw domain.ChannelWatch, now time.Time) watchInfo {
	info := watchInfo{Channel: cw.Channel, ChannelUUID: cw.ChannelUUID, NotifyLevel: cw.NotifyLevel}
	if cw.ExpiresAt != nil {
		info.ExpiresAt = cw.ExpiresAt.UTC().Format(time.RFC3339)
		info.RemainingSeconds = max(int64(cw.ExpiresAt.Sub(now).Seconds()), 1)
	}
	return info
}

// watchSweeper reverts expired temporary watches. Reads already treat them as
// expired, so the sweep only tidies rows, including those left by a restart.
type watchSweeper struct {
	stop chan struct{}
	done chan struct{}
	once sync.Once
}

func newWatchSweeper(store domain.ChannelStore, interval time.Duration) *watchSweeper {
	w := &watchSweeper{stop: make(chan struct{}), done: make(chan struct{})}
	sweep := func() {
		if n, err := store.ExpireChannelWatches(time.Now()); err != nil {
			log.Warn("watch: expire temporary watches", "err", err)
		} else if n > 0 {
			log.Debug("watch: expired temporary watches", "count", n)
		}
	}
	go func() {
		defer close(w.done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		sweep()
		for {
			select {
			case <-w.stop:
				return
			case <-ticker.C:
				sweep()
			}
		}
	}()
	return w
}

// Close stops the sweeper and waits for an in-flight sweep to finish.
func (w *watchSweeper) Close() {
	w.once.Do(func() { close(w.stop) })
	<-w.done
}
