// SPDX-License-Identifier: Apache-2.0

// Package stats implements `sharkfin stats`: the message counts of the web app's
// Stats page, and how many people and agents were active.
package stats

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	commonv1 "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"
	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/proto"

	"github.com/Work-Fort/sharkfin/cmd/internal/restcall"
)

const (
	messagesPath = "/api/v1/stats/messages"
	activityPath = "/api/v1/usage/activity"

	usageWindow = 7 * 24 * time.Hour // the longest that the server takes
)

type options struct {
	rest     restcall.Options
	json     bool
	days     int
	timeZone string
	since    string
	until    string
}

// NewStatsCmd creates the stats command.
func NewStatsCmd() *cobra.Command {
	var o options
	cmd := &cobra.Command{
		Use:   "stats",
		Short: "Show how many messages were sent",
		Long: `Shows how many messages were sent, like the Stats page of the web app.
Counts include private channels and direct messages.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return o.messages(cmd) },
	}
	o.rest.AddFlags(cmd)
	f := cmd.Flags()
	f.IntVar(&o.days, "days", 30, "How many days to show: 7, 30 or 90")
	f.StringVar(&o.timeZone, "tz", "UTC", "Time zone of the days and hours, such as America/Edmonton")
	f.BoolVar(&o.json, "json", false, "Output JSON")
	cmd.AddCommand(newUsageCmd())
	return cmd
}

func newUsageCmd() *cobra.Command {
	var o options
	cmd := &cobra.Command{
		Use:   "usage",
		Short: "Show about how many people and agents sent messages",
		Long: `Shows about how many people and agents sent messages, as a range.
Needs the permission sharkfin:usage:view.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return o.usage(cmd, time.Now()) },
	}
	o.rest.AddFlags(cmd)
	f := cmd.Flags()
	f.StringVar(&o.since, "since", "", "Start, such as 2026-12-01T00:00:00Z (default: 7 days before the end)")
	f.StringVar(&o.until, "until", "", "End, at most 7 days after the start (default: now)")
	f.BoolVar(&o.json, "json", false, "Output JSON")
	return cmd
}

// get reads path into resp. With --json it prints the answer as the server sent it.
func (o *options) get(cmd *cobra.Command, path string, q url.Values, resp proto.Message) error {
	o.rest.Resolve(cmd)
	raw, err := restcall.Do(cmd.Context(), &o.rest, http.MethodGet, path+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	if o.json {
		if !json.Valid(raw) {
			return fmt.Errorf("the server's answer is not JSON")
		}
		_, err := fmt.Fprintln(cmd.OutOrStdout(), strings.TrimSpace(string(raw)))
		return err
	}
	if err := wire.Unmarshal(raw, resp); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

func (o *options) messages(cmd *cobra.Command) error {
	s := &sharkfinv1.GetMessageStatsResponse{}
	if err := o.get(cmd, messagesPath, url.Values{"days": {strconv.Itoa(o.days)}, "tz": {o.timeZone}}, s); err != nil || o.json {
		return err
	}
	return printMessages(cmd.OutOrStdout(), s)
}

// change is the difference as `+12` or `-3`.
func change(t *sharkfinv1.MessageStatsTotal) string {
	return fmt.Sprintf("%+d", t.GetCount()-t.GetPrevious())
}

func printMessages(out io.Writer, s *sharkfinv1.GetMessageStatsResponse) error {
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	row := func(cells ...any) {
		text := make([]string, len(cells))
		for i, c := range cells {
			text[i] = fmt.Sprint(c)
		}
		_, _ = fmt.Fprintln(w, strings.Join(text, "\t"))
	}
	section := func(title string, header ...any) {
		_ = w.Flush()
		fmt.Fprintf(&b, "\n%s\n", title)
		row(header...)
	}
	t := s.GetTotals()
	row("PERIOD", "MESSAGES", "CHANGE")
	row("Today", t.GetToday().GetCount(), change(t.GetToday())+" compared with this time yesterday")
	row("This week", t.GetWeek().GetCount(), change(t.GetWeek())+" compared with this time last week")
	row("All time", t.GetAllTime().GetCount(), fmt.Sprintf("%s in the last %d days", change(t.GetAllTime()), s.GetDays()))

	section("People and agents", "SENDER", "MESSAGES")
	row("People", s.GetSenders().GetPeople())
	row("Agents", s.GetSenders().GetAgents())
	row("Services", s.GetSenders().GetServices())

	if len(s.GetChannels()) == 0 {
		_ = w.Flush()
		b.WriteString("\nBusiest channels\nNo messages in channels you can read.\n")
	} else {
		section("Busiest channels", "CHANNEL", "MESSAGES")
		for _, ch := range s.GetChannels() {
			row("#"+ch.GetName(), ch.GetCount())
		}
	}
	section("Messages per day", "DATE", "MESSAGES", "ALL MESSAGES")
	for _, d := range s.GetDaily() {
		row(d.GetDate(), d.GetCount(), d.GetTotal())
	}
	section("By hour of the day", "HOUR", "MESSAGES")
	for hour, n := range s.GetHourly() {
		row(fmt.Sprintf("%02d:00", hour), n)
	}
	_ = w.Flush()
	fmt.Fprintf(&b, "\nCounts include private channels and direct messages. Days and hours are in %s.\n", s.GetTimeZone())
	_, err := io.WriteString(out, b.String())
	return err
}

func (o *options) usage(cmd *cobra.Command, now time.Time) error {
	end := now.UTC().Truncate(time.Second)
	var err error
	if o.until != "" {
		if end, err = time.Parse(time.RFC3339, o.until); err != nil {
			return fmt.Errorf("invalid --until %q: use a time such as 2026-12-01T00:00:00Z", o.until)
		}
	}
	start := end.Add(-usageWindow)
	if o.since != "" {
		if start, err = time.Parse(time.RFC3339, o.since); err != nil {
			return fmt.Errorf("invalid --since %q: use a time such as 2026-12-01T00:00:00Z", o.since)
		}
	}
	from, to := start.Format(time.RFC3339), end.Format(time.RFC3339)
	u := &sharkfinv1.GetSharkfinUsageActivityResponse{}
	if err := o.get(cmd, activityPath, url.Values{"window_start": {from}, "window_end": {to}}, u); err != nil || o.json {
		return err
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintf(w, "SENDER\tACTIVE\nPeople\t%s\nAgents\t%s\n", bucket(u.GetChatPeopleSending()), bucket(u.GetChatAgentsSending()))
	if err := w.Flush(); err != nil {
		return err
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "\nFrom %s to %s.\n", from, to)
	return err
}

func bucket(b commonv1.SmallCountBucket) string {
	switch b {
	case commonv1.SmallCountBucket_SMALL_COUNT_BUCKET_ZERO:
		return "0"
	case commonv1.SmallCountBucket_SMALL_COUNT_BUCKET_ONE_TO_FIVE:
		return "1-5"
	case commonv1.SmallCountBucket_SMALL_COUNT_BUCKET_SIX_TO_TWENTY:
		return "6-20"
	case commonv1.SmallCountBucket_SMALL_COUNT_BUCKET_TWENTY_ONE_PLUS:
		return "21 or more"
	}
	return "unknown"
}
