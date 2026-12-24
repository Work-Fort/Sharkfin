// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"strings"
	"sync"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const watchSweepInterval = time.Minute

// watchTTL is the optional lifetime accepted by every notify-level surface
// (REST, WS, MCP). Leaving all fields empty sets a standing watch.
type watchTTL struct {
	Duration  string
	ExpiresAt string
	Permanent bool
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

var (
	errNotifyLevel    = errors.New("level must be one of: all, mentions, none")
	errCriticalMember = errors.New("join the channel or set a level before marking it critical")
)

// notifyChange is a change of one's notification settings for a channel or DM
// (REST, WS, MCP): a level, the critical flag, or both. What is left out stays
// as it is.
type notifyChange struct {
	Level    string
	Critical *bool
	watchTTL
}

func notifyChangeFromProto(m *sharkfinv1.SetChannelNotifyRequest) notifyChange {
	return notifyChange{Level: m.GetLevel(), Critical: m.NotifyCritical, watchTTL: watchTTL{
		Duration: m.GetDuration(), ExpiresAt: m.GetExpiresAt(), Permanent: m.GetPermanent(),
	}}
}

// validate normalizes the level. Errors are safe to return to the caller.
func (c *notifyChange) validate() error {
	c.Level = strings.ToLower(strings.TrimSpace(c.Level))
	if c.Level == "" && c.Critical != nil {
		if c.watchTTL != (watchTTL{}) {
			return errors.New("duration, expires_at and permanent need a level")
		}
		return nil
	}
	if !domain.ValidNotifyLevel(c.Level) {
		return errNotifyLevel
	}
	return nil
}

// apply stores the change and returns the reply to it.
func (c *notifyChange) apply(store domain.ChannelStore, ch *domain.Channel, identityID string, deadline *time.Time) (*sharkfinv1.SetChannelNotifyResponse, error) {
	if c.Level != "" {
		if err := applyNotifyLevel(store, ch.ID, identityID, c.Level, deadline); err != nil {
			return nil, err
		}
	}
	if c.Critical != nil {
		err := store.SetChannelNotifyCritical(ch.ID, identityID, *c.Critical)
		if errors.Is(err, domain.ErrNotChannelMember) {
			err = nil
			if *c.Critical {
				err = errCriticalMember
			}
		}
		if err != nil {
			return nil, err
		}
	}
	now, err := store.GetChannelNotify(ch.ID, identityID)
	if err != nil {
		return nil, err
	}
	if !now.Member {
		now.Level = domain.NotifyNone
	}
	return notifyResult(ch.Name, now, deadline), nil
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

// notifyResult is the reply to a successful notifyChange.
func notifyResult(channel string, n domain.ChannelNotify, deadline *time.Time) *sharkfinv1.SetChannelNotifyResponse {
	res := &sharkfinv1.SetChannelNotifyResponse{Channel: channel, NotifyLevel: n.Level, NotifyCritical: n.Critical}
	if deadline != nil {
		res.ExpiresAt = deadline.Format(time.RFC3339)
	}
	return res
}

type watchInfo struct {
	Channel          string `json:"channel"`
	ChannelUUID      string `json:"channel_uuid,omitempty"`
	NotifyLevel      string `json:"notify_level"`
	NotifyCritical   bool   `json:"notify_critical,omitempty"`
	ExpiresAt        string `json:"expires_at,omitempty"`
	RemainingSeconds int64  `json:"remaining_seconds,omitempty"`
}

func newWatchInfo(cw domain.ChannelWatch, now time.Time) watchInfo {
	info := watchInfo{Channel: cw.Channel, ChannelUUID: cw.ChannelUUID, NotifyLevel: cw.NotifyLevel, NotifyCritical: cw.NotifyCritical}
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
