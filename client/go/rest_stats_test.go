// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRESTClientStats(t *testing.T) {
	asked := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.RequestURI()
		switch {
		case !strings.HasSuffix(r.Header.Get("Authorization"), " tok"):
			http.Error(w, "permission denied: sharkfin:usage:view", http.StatusForbidden)
		case r.URL.Path == "/api/v1/usage/activity":
			_, _ = io.WriteString(w, `{"chat_people_sending":"SMALL_COUNT_BUCKET_ONE_TO_FIVE","chat_agents_sending":"SMALL_COUNT_BUCKET_ZERO"}`)
		default:
			_, _ = io.WriteString(w, `{"days":7,"time_zone":"UTC","totals":{"today":{"count":5,"previous":8},"week":{"count":20,"previous":8},"all_time":{"count":1200,"previous":1180}},"daily":[{"date":"2026-12-30","count":5,"total":1200}],"hourly":[0,20],"channels":[{"uuid":"u","name":"general","count":12}],"senders":{"people":4,"agents":15,"services":1}}`)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	c := NewRESTClient(srv.URL, WithAPIKey("tok"))

	s, err := c.MessageStats(ctx, &MessageStatsOptions{Days: 7, TimeZone: "America/Edmonton"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "/api/v1/stats/messages?days=7&tz=America%2FEdmonton"; asked != want {
		t.Errorf("asked %q, want %q", asked, want)
	}
	if s.Days != 7 || s.TimeZone != "UTC" || s.Totals.Today != (MessageStatsTotal{5, 8}) || s.Totals.AllTime.Previous != 1180 ||
		len(s.Daily) != 1 || s.Daily[0].Total != 1200 || len(s.Hourly) != 2 || s.Hourly[1] != 20 ||
		len(s.Channels) != 1 || s.Channels[0].Name != "general" || s.Senders.Agents != 15 {
		t.Errorf("stats = %+v", s)
	}
	if _, err := c.MessageStats(ctx, nil); err != nil || asked != "/api/v1/stats/messages" {
		t.Errorf("asked %q, err = %v", asked, err)
	}

	start := time.Date(2026, 12, 14, 1, 0, 0, 0, time.FixedZone("", 3600))
	u, err := c.UsageActivity(ctx, start, start.Add(time.Hour))
	if err != nil || u.PeopleSending != "SMALL_COUNT_BUCKET_ONE_TO_FIVE" || u.AgentsSending != "SMALL_COUNT_BUCKET_ZERO" {
		t.Errorf("usage = %+v, err = %v", u, err)
	}
	if want := "/api/v1/usage/activity?window_end=2026-12-14T01%3A00%3A00Z&window_start=2026-12-14T00%3A00%3A00Z"; asked != want {
		t.Errorf("asked %q, want %q", asked, want)
	}

	var refused *ServerError
	if _, err := NewRESTClient(srv.URL, WithAPIKey("other")).UsageActivity(ctx, start, start.Add(time.Hour)); !errors.As(err, &refused) || refused.Status != http.StatusForbidden {
		t.Errorf("err = %v, want 403", err)
	}
}
