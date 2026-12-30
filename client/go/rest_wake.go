// SPDX-License-Identifier: Apache-2.0
package client

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// maxWakeEventBytes bounds one SSE line (message bodies can be long).
const maxWakeEventBytes = 4 << 20

// The SSE event names of the wake stream.
const (
	// WakeEventOfflineMention: someone mentioned the offline target directly.
	WakeEventOfflineMention = "offline_mention"
	// WakeEventOfflineChannelMessage: a person posted in a channel whose posts
	// wake the offline target, without mentioning it. The event has no Body.
	WakeEventOfflineChannelMessage = "offline_channel_message"
)

// UnmarshalJSON reads seq and message_id as numbers or, as protobuf's JSON has
// them, as strings. One that is neither becomes 0.
func (ev *WakeEvent) UnmarshalJSON(raw []byte) error {
	type plain WakeEvent
	in := struct {
		*plain
		Seq       json.RawMessage `json:"seq"`
		MessageID json.RawMessage `json:"message_id"`
	}{plain: (*plain)(ev)}
	if err := json.Unmarshal(raw, &in); err != nil {
		return err
	}
	integer := func(v json.RawMessage) int64 {
		n, err := strconv.ParseInt(strings.Trim(string(v), `"`), 10, 64)
		if err != nil {
			return 0
		}
		return n
	}
	ev.Seq, ev.MessageID = integer(in.Seq), integer(in.MessageID)
	return nil
}

// valid reports whether ev may be acted on: its name is the one of the SSE frame
// and, for offline_channel_message, it has exactly what such an event must have.
func (ev *WakeEvent) valid(name string) bool {
	if name != WakeEventOfflineChannelMessage && ev.Event != WakeEventOfflineChannelMessage {
		return name == WakeEventOfflineMention || (name == "" && ev.Event == WakeEventOfflineMention)
	}
	return ev.Event == name && ev.MessageID > 0 && ev.Seq > 0 && ev.Target != "" && ev.TargetID != "" && ev.ChannelUUID != "" &&
		ev.TargetType == "agent" && ev.FromType == "user" && ev.ChannelType == "channel" && ev.ResolvedHandle == "" && ev.Body == "" && ev.TargetProof != "" &&
		!strings.HasPrefix(ev.Target, "worker-wi-") && !strings.HasPrefix(ev.Target, "local-worker-")
}

// StreamWakeEvents follows GET /api/v1/wake/events and calls onEvent for each
// offline_mention and offline_channel_message event until ctx is done, the
// server closes the stream, or onEvent returns an error (which is returned).
// Start a target at most once per MessageID and TargetID, and for an
// offline_channel_message only after CheckWakeTarget said yes. Events sent while
// disconnected are missed: the server doesn't send them again. The caller must be a wake
// subscriber under the server policy; otherwise a *ServerError (403) is
// returned. A cancelled ctx returns nil. The client's request timeout does
// not apply to the stream.
func (c *RESTClient) StreamWakeEvents(ctx context.Context, onEvent func(WakeEvent) error) error {
	t := &c.transport
	if t.initErr != nil {
		return t.initErr
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.baseURL+"/api/v1/wake/events", nil)
	if err != nil {
		return fmt.Errorf("client: new request: %w", err)
	}
	req.Header.Set("Accept", "text/event-stream")
	setAuth(req.Header, t.apiKey)

	hc := *t.httpClient
	hc.Timeout = 0
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("client: http: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return responseError(resp)
	}

	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), maxWakeEventBytes)
	var event string
	var data []string
	dispatch := func() error {
		defer func() { event, data = "", nil }()
		if len(data) == 0 || (event != "" && event != WakeEventOfflineMention && event != WakeEventOfflineChannelMessage) {
			return nil
		}
		var ev WakeEvent
		if err := json.Unmarshal([]byte(strings.Join(data, "\n")), &ev); err != nil {
			return fmt.Errorf("client: decode wake event: %w", err)
		}
		if !ev.valid(event) {
			return nil
		}
		return onEvent(ev)
	}
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if err := dispatch(); err != nil {
				return err
			}
		case strings.HasPrefix(line, ":"):
			// Comment (": connected", ": keepalive").
		default:
			field, value, _ := strings.Cut(line, ":")
			value = strings.TrimPrefix(value, " ")
			switch field {
			case "event":
				event = value
			case "data":
				data = append(data, value)
			}
		}
	}
	if err := sc.Err(); err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return nil
		}
		return fmt.Errorf("client: read wake stream: %w", err)
	}
	return nil
}

// CheckWakeTarget asks whether an offline_channel_message still holds: its target
// has the same username, may still be woken by it and can read the channel. Ask
// right before each start, also a deferred or repeated one, and start nothing
// unless it returns true. A check uses nothing up. It answers false for an
// offline_mention, which has no such check.
func (c *RESTClient) CheckWakeTarget(ctx context.Context, ev WakeEvent) (bool, error) {
	if ev.Event != WakeEventOfflineChannelMessage {
		return false, nil
	}
	in := struct {
		ChannelUUID string `json:"channel_uuid"`
		TargetID    string `json:"target_id"`
		Target      string `json:"target"`
		MessageID   int64  `json:"message_id,string"`
		TargetProof string `json:"target_proof"`
	}{ev.ChannelUUID, ev.TargetID, ev.Target, ev.MessageID, ev.TargetProof}
	var out struct {
		Eligible bool `json:"eligible"`
	}
	status, err := c.transport.do(ctx, http.MethodPost, "/api/v1/wake/check-target", in, &out)
	if err != nil {
		return false, err
	}
	return status == http.StatusOK && out.Eligible, nil
}
