// SPDX-License-Identifier: Apache-2.0
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestStreamWakeEvents(t *testing.T) {
	big := strings.Repeat("x", 200*1024) // longer than bufio's default 64 KiB line
	var gotAuth, gotAccept string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/wake/events" {
			http.NotFound(w, r)
			return
		}
		gotAuth, gotAccept = r.Header.Get("Authorization"), r.Header.Get("Accept")
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, ": connected\n\n")
		fmt.Fprint(w, ": keepalive\n\n")
		fmt.Fprint(w, "id: 7:offline\nevent: offline_mention\n")
		fmt.Fprint(w, `data: {"event":"offline_mention","target":"offline","target_id":"id-1","target_type":"agent",`+"\n")
		fmt.Fprint(w, `data: "from":"kazw","from_type":"user","channel":"general","channel_uuid":"u-1","channel_type":"channel","seq":3,"message_id":7,"body":"@offline hi","sent_at":"2026-12-18T14:35:00Z"}`+"\n\n")
		fmt.Fprint(w, "event: something_else\ndata: {}\n\n")
		fmt.Fprintf(w, "id: 8:anvil-lead\nevent: offline_mention\ndata: {\"event\":\"offline_mention\",\"target\":\"anvil-lead\",\"resolved_handle\":\"anvil\",\"message_id\":8,\"body\":\"%s\"}\n\n", big)
	}))
	defer srv.Close()

	c := NewRESTClient(srv.URL, WithAPIKey("sfk_test"))
	var got []WakeEvent
	err := c.StreamWakeEvents(context.Background(), func(ev WakeEvent) error {
		got = append(got, ev)
		return nil
	})
	if err != nil {
		t.Fatalf("StreamWakeEvents: %v", err)
	}
	if gotAuth != "Bearer sfk_test" || gotAccept != "text/event-stream" {
		t.Errorf("auth = %q, accept = %q", gotAuth, gotAccept)
	}
	if len(got) != 2 {
		t.Fatalf("got %d events: %+v", len(got), got)
	}
	want := WakeEvent{
		Event: "offline_mention", Target: "offline", TargetID: "id-1", TargetType: "agent",
		From: "kazw", FromType: "user", Channel: "general", ChannelUUID: "u-1", ChannelType: "channel",
		Seq: 3, MessageID: 7, Body: "@offline hi", SentAt: "2026-12-18T14:35:00Z",
	}
	if got[0] != want {
		t.Errorf("event 0 = %+v, want %+v", got[0], want)
	}
	if got[1].Target != "anvil-lead" || got[1].ResolvedHandle != "anvil" || got[1].Body != big {
		t.Errorf("event 1 = target %q handle %q body len %d", got[1].Target, got[1].ResolvedHandle, len(got[1].Body))
	}
}

// Proto's contract vectors, in the copy that the TypeScript client's tests use.
func TestStreamWakeEventsContractFrames(t *testing.T) {
	raw, err := os.ReadFile("../ts/test/fixtures/sharkfin_channel_wake_v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors struct {
		Frames []struct {
			ID       string          `json:"id"`
			Event    string          `json:"event"`
			Data     json.RawMessage `json:"data"`
			Accepted bool            `json:"accepted"`
		} `json:"frames"`
	}
	if err := json.Unmarshal(raw, &vectors); err != nil {
		t.Fatal(err)
	}
	if len(vectors.Frames) < 30 {
		t.Fatalf("only %d frames", len(vectors.Frames))
	}
	for _, f := range vectors.Frames {
		t.Run(f.ID, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				var data bytes.Buffer
				_ = json.Compact(&data, f.Data)
				fmt.Fprintf(w, "event: %s\ndata: %s\n\n", f.Event, data.Bytes())
				// A bad frame must not end the stream either.
				fmt.Fprint(w, "event: offline_mention\ndata: {\"event\":\"offline_mention\",\"target\":\"after\"}\n\n")
			}))
			defer srv.Close()
			var got []WakeEvent
			err := NewRESTClient(srv.URL).StreamWakeEvents(context.Background(), func(ev WakeEvent) error {
				got = append(got, ev)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			want := 1
			if f.Accepted {
				want = 2
			}
			if len(got) != want || got[len(got)-1].Target != "after" {
				t.Errorf("got %+v, want accepted = %v", got, f.Accepted)
			}
		})
	}
}

func TestStreamWakeEventsForbidden(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden: not a wake subscriber", http.StatusForbidden)
	}))
	defer srv.Close()
	err := NewRESTClient(srv.URL).StreamWakeEvents(context.Background(), func(WakeEvent) error {
		t.Error("unexpected event")
		return nil
	})
	var serr *ServerError
	if !errors.As(err, &serr) || serr.Status != http.StatusForbidden || !strings.Contains(serr.Message, "not a wake subscriber") {
		t.Fatalf("err = %v, want 403 ServerError", err)
	}
}

func TestStreamWakeEventsCancel(t *testing.T) {
	connected := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, ": connected\n\n")
		w.(http.Flusher).Flush()
		close(connected)
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- NewRESTClient(srv.URL).StreamWakeEvents(ctx, func(WakeEvent) error { return nil })
	}()
	<-connected
	cancel()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want nil or context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("StreamWakeEvents did not return after cancel")
	}
}

func TestStreamWakeEventsCallbackError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: offline_mention\ndata: {\"target\":\"a\"}\n\n")
		fmt.Fprint(w, "event: offline_mention\ndata: {\"target\":\"b\"}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	stop := errors.New("stop")
	calls := 0
	err := NewRESTClient(srv.URL).StreamWakeEvents(context.Background(), func(WakeEvent) error {
		calls++
		return stop
	})
	if !errors.Is(err, stop) || calls != 1 {
		t.Fatalf("err = %v, calls = %d", err, calls)
	}
}

func TestStreamWakeEventsIgnoresClientTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, ": connected\n\n")
		w.(http.Flusher).Flush()
		time.Sleep(150 * time.Millisecond)
		fmt.Fprint(w, "event: offline_mention\ndata: {\"target\":\"late\"}\n\n")
	}))
	defer srv.Close()
	c := NewRESTClient(srv.URL)
	c.transport.httpClient.Timeout = 50 * time.Millisecond
	var got []string
	err := c.StreamWakeEvents(context.Background(), func(ev WakeEvent) error {
		got = append(got, ev.Target)
		return nil
	})
	if err != nil || len(got) != 1 || got[0] != "late" {
		t.Fatalf("err = %v, got = %v", err, got)
	}
}

func TestCheckWakeTarget(t *testing.T) {
	ev := WakeEvent{Event: WakeEventOfflineChannelMessage, ChannelUUID: "ch-1", TargetID: "id-1", Target: "build", MessageID: 9007199254740993, TargetProof: "opaque"}
	var gotBody string
	status, answer := http.StatusOK, `{"eligible":true}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/wake/check-target" || r.Header.Get("Authorization") != "Bearer sfk_test" {
			t.Errorf("request %s %s", r.Method, r.URL.Path)
		}
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.WriteHeader(status)
		fmt.Fprint(w, answer)
	}))
	defer srv.Close()
	c := NewRESTClient(srv.URL, WithAPIKey("sfk_test"))
	for _, tc := range []struct {
		status  int
		answer  string
		want    bool
		wantErr bool
	}{
		{200, `{"eligible":true}`, true, false},
		{200, `{"eligible":false}`, false, false},
		{200, `{}`, false, false},
		{200, `{"eligible":null}`, false, false},
		{200, `{"eligible":"true"}`, false, true},
		{200, ``, false, true},
		{202, `{"eligible":true}`, false, false},
		{204, ``, false, false},
		{400, `bad`, false, true},
		{401, `{"eligible":true}`, false, true},
		{403, `no`, false, true},
		{503, `down`, false, true},
	} {
		status, answer = tc.status, tc.answer
		got, err := c.CheckWakeTarget(context.Background(), ev)
		if got != tc.want || (err != nil) != tc.wantErr {
			t.Errorf("%d %s: got %v, %v", tc.status, tc.answer, got, err)
		}
		if err != nil && strings.Contains(err.Error(), ev.TargetProof) {
			t.Errorf("the error has the proof: %v", err)
		}
	}
	if want := `{"channel_uuid":"ch-1","target_id":"id-1","target":"build","message_id":"9007199254740993","target_proof":"opaque"}`; gotBody != want {
		t.Errorf("body = %s, want %s", gotBody, want)
	}

	gotBody = ""
	status, answer = 200, `{"eligible":true}`
	ev.Event = WakeEventOfflineMention
	if ok, err := c.CheckWakeTarget(context.Background(), ev); ok || err != nil || gotBody != "" {
		t.Errorf("a mention was checked: %v, %v, %s", ok, err, gotBody)
	}
}
