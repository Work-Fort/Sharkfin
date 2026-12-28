// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

const (
	usageStart = "2026-12-14T00:00:00Z"
	usageEnd   = "2026-12-21T00:00:00Z"
)

// usage asks for the ranges; a nil who has not signed in.
func (f *statsFixture) usage(who *domain.Identity, query url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/usage/activity?"+query.Encode(), nil)
	if who != nil {
		req = req.WithContext(auth.ContextWithIdentity(req.Context(), auth.Identity{
			ID: who.AuthID, Username: who.Username, DisplayName: who.DisplayName, Type: who.Type, External: who.External,
		}))
	}
	rec := httptest.NewRecorder()
	f.rest.handleUsageActivity(rec, req)
	return rec
}

func usageWindow(start, end string) url.Values {
	return url.Values{"window_start": {start}, "window_end": {end}}
}

func (f *statsFixture) admin() *domain.Identity {
	i, err := f.store.UpsertIdentity("auth-root", "root", "Root", "user", "admin")
	require.NoError(f.t, err)
	require.NoError(f.t, f.store.SetUserRole("root", domain.RoleAdmin))
	return i
}

func TestUsageActivityRanges(t *testing.T) {
	statsBackends(t, func(t *testing.T, f *statsFixture) {
		admin := f.admin()
		f.add(f.open, f.service, "2026-12-15T12:00:00Z")
		want := map[int]string{0: "ZERO", 1: "ONE_TO_FIVE", 5: "ONE_TO_FIVE", 6: "SIX_TO_TWENTY", 20: "SIX_TO_TWENTY", 21: "TWENTY_ONE_PLUS"}
		for n := range 22 {
			if n > 0 {
				for _, typ := range []string{"user", "agent"} {
					// Every fourth person is external.
					upsert := f.store.UpsertIdentity
					if typ == "user" && n%4 == 0 {
						upsert = f.store.UpsertExternalIdentity
					}
					name := fmt.Sprintf("%s-%d", typ, n)
					i, err := upsert("auth-"+name, name, name, typ, "user")
					require.NoError(t, err)
					f.add(f.open, i, "2026-12-15T12:00:00Z", "2026-12-16T12:00:00Z")
				}
			}
			if want[n] == "" {
				continue
			}
			rec := f.usage(admin, usageWindow(usageStart, usageEnd))
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
			// The exact body: no counts, names or IDs.
			require.Equal(t, `{"chat_people_sending":"SMALL_COUNT_BUCKET_`+want[n]+`","chat_agents_sending":"SMALL_COUNT_BUCKET_`+want[n]+`"}`, rec.Body.String(), "%d senders", n)
		}
	})
}

func TestUsageActivityWindow(t *testing.T) {
	f := newStatsFixture(t, openStatsSQLite(t))
	admin := f.admin()
	for name, q := range map[string]url.Values{
		"none":            {},
		"no start":        {"window_end": {usageEnd}},
		"no end":          {"window_start": {usageStart}},
		"not a time":      usageWindow("yesterday", usageEnd),
		"no zone":         usageWindow("2026-12-14T00:00:00", usageEnd),
		"date only":       usageWindow("2026-12-14", usageEnd),
		"end not a time":  usageWindow(usageStart, "1797811200"),
		"empty window":    usageWindow(usageStart, usageStart),
		"inverted":        usageWindow(usageEnd, usageStart),
		"over a week":     usageWindow("2026-12-13T23:59:59Z", usageEnd),
		"far over a week": usageWindow("0001-01-01T00:00:00Z", "9999-12-31T00:00:00Z"),
	} {
		rec := f.usage(admin, q)
		require.Equal(t, http.StatusBadRequest, rec.Code, "%s: %s", name, rec.Body.String())
	}
	for _, q := range []url.Values{usageWindow(usageStart, usageEnd), usageWindow("2026-12-13T17:00:00-07:00", "2026-12-16T10:00:00.25Z")} {
		rec := f.usage(admin, q)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	}
}

func TestUsageActivityAccess(t *testing.T) {
	f := newStatsFixture(t, openStatsSQLite(t))
	admin := f.admin()
	tester, err := f.store.UpsertExternalIdentity("tester:ann", "t-ann", "Ann", "user", "user")
	require.NoError(t, err)
	window := usageWindow(usageStart, usageEnd)
	check := func(want map[*domain.Identity]int) {
		t.Helper()
		for who, code := range want {
			rec := f.usage(who, window)
			require.Equal(t, code, rec.Code, "%v: %s", who, rec.Body.String())
			if code != http.StatusOK {
				require.NotContains(t, rec.Body.String(), "BUCKET")
				// Also with a window that would be refused.
				require.Equal(t, code, f.usage(who, nil).Code)
			}
		}
	}
	denied := map[*domain.Identity]int{nil: 401, admin: 200, f.alice: 403, f.agent: 403, f.service: 403, tester: 403}
	check(denied)

	// A rule of the policy lets one service in, also before the policy's rules
	// replace the database roles. Reading everything else doesn't.
	usePolicy := func(capability string) {
		raw := `{"groups": {"admin": ["root"], "accounts": ["alice", "helper", "hook"]}, "sharkfin": [{"id": "usage", "principals": ["hook"], "capabilities": ["` + capability + `"]}]}`
		p, err := policy.Parse([]byte(raw))
		require.NoError(t, err)
		f.rest.SetPolicy(policy.NewDynamicReloader(p, []byte(raw)))
	}
	usePolicy(policy.CapUsageView)
	check(map[*domain.Identity]int{nil: 401, admin: 200, f.alice: 403, f.agent: 403, f.service: 200, tester: 403})
	for _, permission := range []string{"manage_roles", policy.CapSettingsAdmin, policy.CapPolicyAdmin} {
		ok, err := authorizer{f.store, f.rest.policy}.Has(f.service.Username, permission)
		require.NoError(t, err)
		require.False(t, ok, permission)
	}
	usePolicy("sharkfin:*:read")
	check(denied)

	// An external account can't read it, whatever its role.
	require.NoError(t, f.store.SetUserRole(tester.Username, domain.RoleAdmin))
	check(map[*domain.Identity]int{tester: 403})
}
