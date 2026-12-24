// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"cmp"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	// For hosts without a time zone database; the system's is used first.
	_ "time/tzdata"

	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const (
	statsDefaultDays = 30
	statsTopChannels = 10
	// statsKeepFor is how long counts are reused before counting again.
	statsKeepFor = time.Minute
)

// messageStatsResp is the body of GET /api/v1/stats/messages. Everything but
// Channels counts every message and is the same for every caller.
type messageStatsResp struct {
	Days     int            `json:"days"`
	TimeZone string         `json:"time_zone"`
	Totals   statsTotals    `json:"totals"`
	Daily    []statsDay     `json:"daily"`  // oldest first, ending today
	Hourly   []int64        `json:"hourly"` // by hour of the day, 0 to 23
	Channels []statsChannel `json:"channels"`
	Senders  statsSenders   `json:"senders"`
}

type statsTotals struct {
	Today   statsTotal `json:"today"`
	Week    statsTotal `json:"week"`
	AllTime statsTotal `json:"all_time"`
}

// statsTotal is a count and what it is compared with: yesterday or last week
// up to the same time, or for all time, the total when the range began.
type statsTotal struct {
	Count    int64 `json:"count"`
	Previous int64 `json:"previous"`
}

type statsDay struct {
	Date  string `json:"date"` // YYYY-MM-DD in the time zone
	Count int64  `json:"count"`
	Total int64  `json:"total"` // of all messages up to the end of the day
}

type statsChannel struct {
	UUID  string `json:"uuid"`
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

type statsSenders struct {
	People   int64 `json:"people"`
	Agents   int64 `json:"agents"`
	Services int64 `json:"services"`
}

type statsKey struct {
	days int
	zone string
}

// keptStats are counts of the whole server. perChannel holds channels not
// every caller may see, so it never leaves the daemon as it is.
type keptStats struct {
	resp       messageStatsResp
	perChannel map[int64]int64
	at         time.Time
}

// messageStats counts messages for the statistics page and keeps the results
// for a moment. It counts for one request at a time.
type messageStats struct {
	store domain.Store
	now   func() time.Time

	mu   sync.Mutex
	kept map[statsKey]keptStats
}

func newMessageStats(store domain.Store) *messageStats {
	return &messageStats{store: store, now: time.Now, kept: map[statsKey]keptStats{}}
}

func (s *messageStats) forget() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.kept)
}

func (s *messageStats) get(days int, loc *time.Location) (keptStats, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for k, v := range s.kept {
		if now.Sub(v.at) >= statsKeepFor {
			delete(s.kept, k)
		}
	}
	key := statsKey{days, loc.String()}
	if v, ok := s.kept[key]; ok {
		return v, nil
	}
	v, err := s.count(days, loc, now)
	if err != nil {
		return keptStats{}, err
	}
	s.kept[key] = v
	return v, nil
}

func (s *messageStats) count(days int, loc *time.Location, now time.Time) (keptStats, error) {
	local := now.In(loc)
	y, m, d := local.Date()
	rangeStart := startOfDay(y, m, d-(days-1), loc)
	// Weeks start on Monday, as in ISO 8601.
	monday := d - (int(local.Weekday())+6)%7
	weekStart := startOfDay(y, m, monday, loc)

	before, err := s.store.CountMessages(time.Time{}, rangeStart)
	if err != nil {
		return keptStats{}, err
	}
	// The week may have begun before the range.
	since := rangeStart
	if weekStart.Before(since) {
		since = weekStart
	}
	buckets, err := s.store.MessageBuckets(since)
	if err != nil {
		return keptStats{}, err
	}
	yesterday, err := s.store.CountMessages(startOfDay(y, m, d-1, loc), local.AddDate(0, 0, -1))
	if err != nil {
		return keptStats{}, err
	}
	lastWeek, err := s.store.CountMessages(startOfDay(y, m, monday-7, loc), local.AddDate(0, 0, -7))
	if err != nil {
		return keptStats{}, err
	}
	perChannel, err := s.store.CountMessagesByChannel(rangeStart)
	if err != nil {
		return keptStats{}, err
	}

	resp := messageStatsResp{
		Days:     days,
		TimeZone: loc.String(),
		Daily:    make([]statsDay, days),
		Hourly:   make([]int64, 24),
	}
	index := make(map[string]int, days)
	for i := range days {
		date := time.Date(y, m, d-(days-1)+i, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
		resp.Daily[i].Date = date
		index[date] = i
	}
	for _, b := range buckets {
		if !b.Start.Before(weekStart) {
			resp.Totals.Week.Count += b.Count
		}
		at := b.Start.In(loc)
		i, ok := index[at.Format(time.DateOnly)]
		if !ok {
			continue
		}
		resp.Daily[i].Count += b.Count
		resp.Hourly[at.Hour()] += b.Count
		switch b.SenderType {
		case domain.IdentityTypeAgent:
			resp.Senders.Agents += b.Count
		case domain.IdentityTypeService:
			resp.Senders.Services += b.Count
		default:
			resp.Senders.People += b.Count
		}
	}
	total := before
	for i := range resp.Daily {
		total += resp.Daily[i].Count
		resp.Daily[i].Total = total
	}
	resp.Totals.Today = statsTotal{Count: resp.Daily[days-1].Count, Previous: yesterday}
	resp.Totals.Week.Previous = lastWeek
	resp.Totals.AllTime = statsTotal{Count: total, Previous: before}
	return keptStats{resp: resp, perChannel: perChannel, at: now}, nil
}

// startOfDay returns the first moment of a local date, which is not midnight
// when a clock change skips or repeats it. Days out of range roll over.
func startOfDay(y int, m time.Month, d int, loc *time.Location) time.Time {
	want := time.Date(y, m, d, 12, 0, 0, 0, loc).Format(time.DateOnly)
	at := time.Date(y, m, d, 0, 0, 0, 0, loc)
	onDay := func(t time.Time) bool { return t.In(loc).Format(time.DateOnly) == want }
	const step = 15 * time.Minute
	for !onDay(at) {
		at = at.Add(step)
	}
	for onDay(at.Add(-step)) {
		at = at.Add(-step)
	}
	return at
}

// --- GET /api/v1/stats/messages[?days=7|30|90][&tz=America/Edmonton] ---

func (h *RESTHandler) handleMessageStats(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if !h.requirePermission(w, identity, "history") {
		return
	}
	q := r.URL.Query()
	days := statsDefaultDays
	switch q.Get("days") {
	case "", "30":
	case "7":
		days = 7
	case "90":
		days = 90
	default:
		http.Error(w, "days must be 7, 30 or 90", http.StatusBadRequest)
		return
	}
	// LoadLocation reads "Local" as the server's own zone.
	loc, err := time.LoadLocation(q.Get("tz"))
	if err != nil || q.Get("tz") == "Local" {
		http.Error(w, "tz must be a time zone name such as America/Edmonton", http.StatusBadRequest)
		return
	}

	fail := func(err error) {
		log.Error("rest: message stats", "err", err)
		http.Error(w, "message stats failed", http.StatusInternalServerError)
	}
	stats, err := h.stats.get(days, loc)
	if err != nil {
		fail(err)
		return
	}
	channels, err := h.store.ListAllChannelsWithMembership(identity.ID)
	if err != nil {
		fail(fmt.Errorf("list channels: %w", err))
		return
	}
	// The same rules as handleListChannels: only channels the caller may read.
	listed := []statsChannel{}
	for _, ch := range channels {
		n := stats.perChannel[ch.ID]
		if n == 0 || ch.Type == "dm" || ch.IsArchived() {
			continue
		}
		if !ch.Public && !ch.Member && (h.policy == nil || h.policy.Current() == nil) {
			continue
		}
		if !checkPolicyChannelAccess(h.policy, caller, ch.UUID, ch.Name, ch.Public, "read") {
			continue
		}
		listed = append(listed, statsChannel{UUID: ch.UUID, Name: ch.Name, Count: n})
	}
	slices.SortFunc(listed, func(a, b statsChannel) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Name, b.Name))
	})
	resp := stats.resp
	resp.Channels = listed[:min(len(listed), statsTopChannels)]
	writeJSON(w, http.StatusOK, resp)
}
