// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// MessageStatsOptions choose the range of MessageStats.
type MessageStatsOptions struct {
	// Days is 7, 30 or 90; 0 is 30.
	Days int
	// TimeZone is an IANA name; empty is UTC.
	TimeZone string
}

// MessageStatsTotal is a count and the one it compares with.
type MessageStatsTotal struct {
	Count    int64 `json:"count"`
	Previous int64 `json:"previous"`
}

// MessageStats are message counts of the whole server.
type MessageStats struct {
	Days     int    `json:"days"`
	TimeZone string `json:"time_zone"`
	Totals   struct {
		// Today compares with yesterday up to the same time.
		Today MessageStatsTotal `json:"today"`
		// Week begins on Monday and compares with last week up to the same time.
		Week MessageStatsTotal `json:"week"`
		// AllTime compares with the total when the range began.
		AllTime MessageStatsTotal `json:"all_time"`
	} `json:"totals"`
	// Daily has every day of the range, oldest first. Total counts all messages
	// up to the end of that day.
	Daily []struct {
		Date  string `json:"date"`
		Count int64  `json:"count"`
		Total int64  `json:"total"`
	} `json:"daily"`
	// Hourly has the messages by hour of the day, 0 to 23.
	Hourly []int64 `json:"hourly"`
	// Channels are the ten busiest that the caller may read, never DMs.
	Channels []struct {
		UUID  string `json:"uuid"`
		Name  string `json:"name"`
		Count int64  `json:"count"`
	} `json:"channels"`
	Senders struct {
		People   int64 `json:"people"`
		Agents   int64 `json:"agents"`
		Services int64 `json:"services"`
	} `json:"senders"`
}

// MessageStats counts the messages of the whole server. It needs the history
// permission.
func (c *RESTClient) MessageStats(ctx context.Context, opts *MessageStatsOptions) (*MessageStats, error) {
	v := url.Values{}
	if opts != nil && opts.Days != 0 {
		v.Set("days", strconv.Itoa(opts.Days))
	}
	if opts != nil && opts.TimeZone != "" {
		v.Set("tz", opts.TimeZone)
	}
	path := "/api/v1/stats/messages"
	if len(v) > 0 {
		path += "?" + v.Encode()
	}
	out := &MessageStats{}
	if _, err := c.transport.do(ctx, http.MethodGet, path, nil, out); err != nil {
		return nil, err
	}
	return out, nil
}

// UsageActivity says about how many people and agents sent a message, as names
// of Proto's SmallCountBucket such as SMALL_COUNT_BUCKET_ONE_TO_FIVE.
type UsageActivity struct {
	PeopleSending string `json:"chat_people_sending"`
	AgentsSending string `json:"chat_agents_sending"`
}

// UsageActivity reads the usage from start up to end, at most 7 days later. It
// needs sharkfin:usage:view.
func (c *RESTClient) UsageActivity(ctx context.Context, start, end time.Time) (*UsageActivity, error) {
	v := url.Values{"window_start": {start.UTC().Format(time.RFC3339Nano)}, "window_end": {end.UTC().Format(time.RFC3339Nano)}}
	out := &UsageActivity{}
	if _, err := c.transport.do(ctx, http.MethodGet, "/api/v1/usage/activity?"+v.Encode(), nil, out); err != nil {
		return nil, err
	}
	return out, nil
}
