// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite/sqlitetest"
)

type statsFixture struct {
	t              *testing.T
	store          domain.BackupStore
	rest           *RESTHandler
	mux            *http.ServeMux
	alice, bob     *domain.Identity
	agent, service *domain.Identity
	open, secret   int64
	dm             int64
	dmName         string
}

// statsBackends runs a test on SQLite and, when SHARKFIN_DB names one, on a
// schema of its own in Postgres.
func statsBackends(t *testing.T, run func(t *testing.T, f *statsFixture)) {
	t.Run("sqlite", func(t *testing.T) { run(t, newStatsFixture(t, openStatsSQLite(t))) })
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("SHARKFIN_DB")
		if !strings.HasPrefix(dsn, "postgres") {
			t.Skip("SHARKFIN_DB is not a Postgres DSN")
		}
		s, err := infra.Open(postgresSchema(t, dsn))
		require.NoError(t, err)
		run(t, newStatsFixture(t, s))
	})
}

// postgresSchema returns dsn with an empty schema that is dropped afterwards.
func postgresSchema(t *testing.T, dsn string) string {
	db, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	schema := fmt.Sprintf("message_stats_%d", time.Now().UnixNano())
	_, err = db.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = db.Exec("DROP SCHEMA " + schema + " CASCADE")
		db.Close()
	})
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	return u.String()
}

func openStatsSQLite(t *testing.T) domain.Store {
	s, err := sqlitetest.Open(t)
	require.NoError(t, err)
	return s
}

func newStatsFixture(t *testing.T, s domain.Store) *statsFixture {
	t.Cleanup(func() { s.Close() })
	f := &statsFixture{t: t, store: s.(domain.BackupStore)}
	ident := func(name, typ string) *domain.Identity {
		i, err := f.store.UpsertIdentity("auth-"+name, name, name, typ, "user")
		require.NoError(t, err)
		require.NoError(t, f.store.SetUserRole(name, "user"))
		return i
	}
	f.alice, f.bob = ident("alice", "user"), ident("bob", "user")
	f.agent, f.service = ident("helper", "agent"), ident("hook", "service")
	var err error
	f.open, err = f.store.CreateChannel("open", true, []string{f.alice.ID}, "channel")
	require.NoError(t, err)
	f.secret, err = f.store.CreateChannel("secret", false, []string{f.alice.ID}, "channel")
	require.NoError(t, err)
	f.dmName, _, err = f.store.OpenDM(f.alice.ID, f.agent.ID, "helper")
	require.NoError(t, err)
	dm, err := f.store.GetChannelByName(f.dmName)
	require.NoError(t, err)
	f.dm = dm.ID
	f.rest = NewRESTHandler(f.store, NewHub(nil), nil)
	f.mux = http.NewServeMux()
	f.mux.HandleFunc("GET /api/v1/stats/messages", f.rest.handleMessageStats)
	return f
}

func (f *statsFixture) setNow(rfc3339 string) {
	now := mustTime(f.t, rfc3339)
	f.rest.stats.now = func() time.Time { return now }
}

func (f *statsFixture) add(channel int64, from *domain.Identity, times ...string) {
	for _, at := range times {
		_, err := f.store.ImportMessage(channel, from.ID, "private words", nil, nil, mustTime(f.t, at), 0, false)
		require.NoError(f.t, err)
	}
}

func (f *statsFixture) request(who *domain.Identity, days, tz string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/stats/messages?days="+days+"&tz="+url.QueryEscape(tz), nil)
	req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{
		ID: who.AuthID, Username: who.Username, DisplayName: who.DisplayName, Type: who.Type,
	}))
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, req)
	return rec
}

func (f *statsFixture) get(who *domain.Identity, days, tz string) *sharkfinv1.GetMessageStatsResponse {
	rec := f.request(who, days, tz)
	require.Equal(f.t, http.StatusOK, rec.Code, rec.Body.String())
	require.NotContains(f.t, rec.Body.String(), "private words")
	out := &sharkfinv1.GetMessageStatsResponse{}
	requireProtoAnswer(f.t, rec.Body.Bytes(), out)
	return out
}

func requireProtoEqual(t *testing.T, want, got proto.Message) {
	t.Helper()
	require.True(t, proto.Equal(want, got), "want %v\ngot  %v", want, got)
}

func mustTime(t *testing.T, s string) time.Time {
	v, err := time.Parse(time.RFC3339, s)
	require.NoError(t, err)
	return v
}

func channelNames(s *sharkfinv1.GetMessageStatsResponse) []string {
	out := []string{}
	for _, c := range s.Channels {
		out = append(out, fmt.Sprintf("%s:%d", c.Name, c.Count))
	}
	return out
}

func TestMessageStatsCounts(t *testing.T) {
	statsBackends(t, func(t *testing.T, f *statsFixture) {
		// Thursday noon in Edmonton, UTC-6.
		f.setNow("2026-12-24T18:00:00Z")
		f.add(f.open, f.alice,
			"2026-12-24T06:00:00Z", // 00:00 today
			"2026-12-24T17:59:00Z",
			"2026-12-24T05:59:59Z", // 23:59 yesterday, after this time of day
			"2026-12-23T17:00:00Z", // 11:00 yesterday
			"2026-12-15T18:00:00Z", // last week, before this moment of it
			"2026-12-19T18:00:00Z", // last week, after it
			"2026-10-01T12:00:00Z") // before the range
		f.add(f.secret, f.agent, "2026-12-24T14:00:00Z", "2026-12-24T14:10:00Z", "2026-12-22T14:00:00Z")
		f.add(f.dm, f.agent, "2026-12-24T15:00:00Z")
		f.add(f.secret, f.service, "2026-12-21T06:00:00Z") // Monday 00:00

		got := f.get(f.alice, "7", "America/Edmonton")
		require.EqualValues(t, 7, got.Days)
		require.Equal(t, "America/Edmonton", got.TimeZone)
		requireProtoEqual(t, &sharkfinv1.MessageStatsTotals{
			Today:   &sharkfinv1.MessageStatsTotal{Count: 5, Previous: 1},
			Week:    &sharkfinv1.MessageStatsTotal{Count: 9, Previous: 1},
			AllTime: &sharkfinv1.MessageStatsTotal{Count: 12, Previous: 2},
		}, got.Totals)
		requireProtoEqual(t, &sharkfinv1.GetMessageStatsResponse{Daily: []*sharkfinv1.MessageStatsDay{
			{Date: "2026-12-18", Count: 0, Total: 2},
			{Date: "2026-12-19", Count: 1, Total: 3},
			{Date: "2026-12-20", Count: 0, Total: 3},
			{Date: "2026-12-21", Count: 1, Total: 4},
			{Date: "2026-12-22", Count: 1, Total: 5},
			{Date: "2026-12-23", Count: 2, Total: 7},
			{Date: "2026-12-24", Count: 5, Total: 12},
		}}, &sharkfinv1.GetMessageStatsResponse{Daily: got.Daily})
		require.Len(t, got.Hourly, 24)
		hours := map[int]int64{}
		for h, n := range got.Hourly {
			if n > 0 {
				hours[h] = n
			}
		}
		require.Equal(t, map[int]int64{0: 2, 8: 3, 9: 1, 11: 2, 12: 1, 23: 1}, hours)
		requireProtoEqual(t, &sharkfinv1.MessageStatsSenders{People: 5, Agents: 4, Services: 1}, got.Senders)
		require.Equal(t, []string{"open:5", "secret:4"}, channelNames(got))

		require.Len(t, f.get(f.alice, "30", "America/Edmonton").Daily, 30)
		require.Len(t, f.get(f.alice, "90", "America/Edmonton").Daily, 90)
	})
}

func TestMessageStatsPrivateChannels(t *testing.T) {
	statsBackends(t, func(t *testing.T, f *statsFixture) {
		f.setNow("2026-12-24T18:00:00Z")
		f.add(f.open, f.alice, "2026-12-24T14:00:00Z")
		f.add(f.secret, f.alice, "2026-12-24T14:00:00Z", "2026-12-24T14:01:00Z")
		f.add(f.dm, f.alice, "2026-12-24T14:00:00Z", "2026-12-24T14:01:00Z", "2026-12-24T14:02:00Z")

		member, outsider := f.get(f.alice, "7", "UTC"), f.get(f.bob, "7", "UTC")
		require.Equal(t, []string{"secret:2", "open:1"}, channelNames(member))
		require.Equal(t, []string{"open:1"}, channelNames(outsider))
		require.EqualValues(t, 6, outsider.Totals.AllTime.Count, "private channels and DMs count for everyone")
		member.Channels, outsider.Channels = nil, nil
		requireProtoEqual(t, member, outsider)

		body := f.request(f.bob, "7", "UTC").Body.String()
		require.NotContains(t, body, "secret")
		require.NotContains(t, f.request(f.alice, "7", "UTC").Body.String(), f.dmName)
	})
}

func TestMessageStatsTopTenChannels(t *testing.T) {
	statsBackends(t, func(t *testing.T, f *statsFixture) {
		f.setNow("2026-12-24T18:00:00Z")
		for i := range 12 {
			id, err := f.store.CreateChannel(fmt.Sprintf("busy-%02d", i), i%2 == 0, []string{f.alice.ID}, "channel")
			require.NoError(t, err)
			for range i + 1 {
				f.add(id, f.alice, "2026-12-24T14:00:00Z")
			}
		}
		got := channelNames(f.get(f.alice, "7", "UTC"))
		require.Len(t, got, 10)
		require.Equal(t, "busy-11:12", got[0])
		// The channels an outsider may not read leave no gaps in the list.
		require.Equal(t, []string{"busy-10:11", "busy-08:9", "busy-06:7", "busy-04:5", "busy-02:3", "busy-00:1"},
			channelNames(f.get(f.bob, "7", "UTC")))
	})
}

func TestMessageStatsClockChanges(t *testing.T) {
	statsBackends(t, func(t *testing.T, f *statsFixture) {
		// New York: clocks go back on 2026-11-01, so that day has 25 hours and 01:30 twice.
		f.setNow("2026-11-02T17:00:00Z")
		f.add(f.open, f.alice,
			"2026-11-01T04:00:00Z", // 00:00 EDT
			"2026-11-01T05:30:00Z", // 01:30 EDT
			"2026-11-01T06:30:00Z", // 01:30 EST
			"2026-11-02T04:59:59Z", // 23:59 EST
			"2026-11-02T05:00:00Z") // 00:00 EST the next day
		got := f.get(f.alice, "7", "America/New_York")
		requireProtoEqual(t, &sharkfinv1.MessageStatsDay{Date: "2026-11-01", Count: 4, Total: 4}, got.Daily[5])
		requireProtoEqual(t, &sharkfinv1.MessageStatsDay{Date: "2026-11-02", Count: 1, Total: 5}, got.Daily[6])
		require.EqualValues(t, 2, got.Hourly[1])

		// Edmonton: clocks went forward for the last time on 2026-03-08, a day of 23 hours.
		f.setNow("2026-03-09T18:00:00Z")
		f.add(f.open, f.alice,
			"2026-03-08T07:00:00Z", // 00:00 MST
			"2026-03-08T09:30:00Z", // 03:30 MDT
			"2026-03-09T05:59:59Z", // 23:59 MDT
			"2026-03-09T06:00:00Z") // 00:00 MDT the next day
		f.rest.stats.forget()
		got = f.get(f.alice, "7", "America/Edmonton")
		require.EqualValues(t, 3, got.Daily[5].Count)
		require.EqualValues(t, "2026-03-08", got.Daily[5].Date)
		require.EqualValues(t, 1, got.Hourly[3])
		require.Zero(t, got.Hourly[2])
	})
}

func TestStatsStartOfDay(t *testing.T) {
	for _, tc := range []struct{ zone, noon, want string }{
		{"America/Edmonton", "2026-12-24T18:00:00Z", "2026-12-24T06:00:00Z"}, // no fall change in 2026
		{"Asia/Kathmandu", "2026-12-24T06:00:00Z", "2026-12-23T18:15:00Z"},   // +05:45
		{"America/Santiago", "2025-09-07T15:00:00Z", "2025-09-07T04:00:00Z"}, // starts at 01:00, there is no midnight
		{"America/Havana", "2025-11-02T17:00:00Z", "2025-11-02T04:00:00Z"},   // has two midnights
	} {
		loc, err := time.LoadLocation(tc.zone)
		require.NoError(t, err)
		y, m, d := mustTime(t, tc.noon).In(loc).Date()
		require.Equal(t, tc.want, startOfDay(y, m, d, loc).UTC().Format(time.RFC3339), tc.zone)
	}
}

func TestMessageStatsEmpty(t *testing.T) {
	statsBackends(t, func(t *testing.T, f *statsFixture) {
		rec := f.request(f.alice, "", "")
		require.Equal(t, http.StatusOK, rec.Code)
		require.Contains(t, rec.Body.String(), `"channels":[]`)
		got := f.get(f.alice, "", "")
		require.EqualValues(t, 30, got.Days)
		require.Equal(t, "UTC", got.TimeZone)
		none := &sharkfinv1.MessageStatsTotal{}
		requireProtoEqual(t, &sharkfinv1.MessageStatsTotals{Today: none, Week: none, AllTime: none}, got.Totals)
		require.Len(t, got.Daily, 30)
		require.Len(t, got.Hourly, 24)
	})
}

func TestMessageStatsRefusals(t *testing.T) {
	f := newStatsFixture(t, openStatsSQLite(t))
	for _, q := range [][2]string{{"8", "UTC"}, {"x", "UTC"}, {"-7", "UTC"}, {"7", "Mars/Base"}, {"7", "Local"}, {"7", "../etc/passwd"}} {
		require.Equal(t, http.StatusBadRequest, f.request(f.alice, q[0], q[1]).Code, "%v", q)
	}
	require.NoError(t, f.store.RevokePermission("user", "history"))
	require.Equal(t, http.StatusForbidden, f.request(f.alice, "7", "UTC").Code)
}

func TestMessageStatsCache(t *testing.T) {
	f := newStatsFixture(t, openStatsSQLite(t))
	f.setNow("2026-12-24T18:00:00Z")
	f.add(f.open, f.alice, "2026-12-24T14:00:00Z")
	require.EqualValues(t, 1, f.get(f.alice, "7", "UTC").Totals.Today.Count)
	f.add(f.open, f.alice, "2026-12-24T14:00:00Z")
	require.EqualValues(t, 1, f.get(f.alice, "7", "UTC").Totals.Today.Count, "kept for a moment")
	f.setNow("2026-12-24T18:01:01Z")
	require.EqualValues(t, 2, f.get(f.alice, "7", "UTC").Totals.Today.Count)
	for _, n := range []string{"Asia/Tokyo", "Europe/Oslo", "Europe/Paris"} {
		f.get(f.alice, "7", n)
	}
	f.setNow("2026-12-24T18:03:00Z")
	f.get(f.alice, "7", "UTC")
	require.Len(t, f.rest.stats.kept, 1, "old results are dropped")
}
