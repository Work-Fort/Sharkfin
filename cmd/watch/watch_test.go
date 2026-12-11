// SPDX-License-Identifier: Apache-2.0
package watch

import (
	"path/filepath"
	"testing"
	"time"
)

func TestBuildWatchURL(t *testing.T) {
	cases := []struct {
		name    string
		addr    string
		useTLS  bool
		since   int64
		has     bool
		want    string
		wantErr bool
	}{
		{
			name:   "bare host without since",
			addr:   "127.0.0.1:16000",
			useTLS: false,
			since:  -1,
			has:    false,
			want:   "ws://127.0.0.1:16000/notifications/subscribe?full_body=true&ping_interval=1m0s&pong_timeout=2m30s",
		},
		{
			name:   "bare host with mTLS and since zero",
			addr:   "127.0.0.1:16443",
			useTLS: true,
			since:  0,
			has:    true,
			want:   "wss://127.0.0.1:16443/notifications/subscribe?full_body=true&ping_interval=1m0s&pong_timeout=2m30s&since=0",
		},
		{
			name:   "https url converts to wss with since",
			addr:   "https://chat.example.com/subpath/",
			useTLS: true,
			since:  42,
			has:    true,
			want:   "wss://chat.example.com/subpath/notifications/subscribe?full_body=true&ping_interval=1m0s&pong_timeout=2m30s&since=42",
		},
		{
			name:   "http url converts to ws",
			addr:   "http://localhost:8080",
			useTLS: false,
			has:    false,
			want:   "ws://localhost:8080/notifications/subscribe?full_body=true&ping_interval=1m0s&pong_timeout=2m30s",
		},
		{
			name:    "empty addr errors",
			addr:    "",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := buildWatchURL(tc.addr, tc.useTLS, tc.since, tc.has, 60*time.Second, 150*time.Second)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestMatchesNotification(t *testing.T) {
	msg := notificationMsg{
		ID:          10,
		Channel:     "agent-alerts",
		ChannelType: "channel",
		From:        "agent-one",
		FromType:    "agent",
		Urgency:     "active",
		Body:        "hello",
	}

	if !matchesNotification(msg, &watchOptions{urgency: "all", channels: []string{"agent-*"}}) {
		t.Fatal("expected glob channel match")
	}
	if matchesNotification(msg, &watchOptions{urgency: "all", channels: []string{"general"}}) {
		t.Fatal("expected channel mismatch")
	}
	if matchesNotification(msg, &watchOptions{urgency: "passive"}) {
		t.Fatal("expected urgency mismatch")
	}
	if matchesNotification(msg, &watchOptions{urgency: "all", fromType: "user"}) {
		t.Fatal("expected from_type mismatch")
	}
	if !matchesNotification(msg, &watchOptions{urgency: "active", fromType: "agent", channels: []string{"agent-*"}}) {
		t.Fatal("expected full filter match")
	}
}

func TestFormatNotification(t *testing.T) {
	chMsg := notificationMsg{
		Channel:     "general",
		ChannelType: "channel",
		From:        "alice",
		FromType:    "agent",
		Body:        "line1\nline2\tindent\r\nline3",
	}
	got := formatNotification(chMsg, nil, &watchOptions{format: "line", prefix: "inbox"})
	want := "inbox #general alice (agent): line1 line2 indent line3"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	dmMsg := notificationMsg{
		Channel:     "dm-alice-bob",
		ChannelType: "dm",
		From:        "bob",
		Body:        "ping",
	}
	gotDM := formatNotification(dmMsg, nil, &watchOptions{format: "line"})
	wantDM := "dm:dm-alice-bob bob (user): ping"
	if gotDM != wantDM {
		t.Fatalf("got %q, want %q", gotDM, wantDM)
	}

	raw := []byte(`{"id":5,"channel":"general"}` + "\n")
	gotJSON := formatNotification(chMsg, raw, &watchOptions{format: "json"})
	if gotJSON != `{"id":5,"channel":"general"}` {
		t.Fatalf("got %q", gotJSON)
	}
}

func TestCursorLoadSave(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "watch.cursor")

	_, ok, err := loadCursor(path)
	if err != nil || ok {
		t.Fatalf("expected missing cursor, got ok=%v err=%v", ok, err)
	}

	if err := saveCursor(path, 42); err != nil {
		t.Fatalf("save cursor: %v", err)
	}
	id, ok, err := loadCursor(path)
	if err != nil || !ok || id != 42 {
		t.Fatalf("load cursor: got id=%d ok=%v err=%v", id, ok, err)
	}

	if err := saveCursor(path, 99); err != nil {
		t.Fatalf("overwrite cursor: %v", err)
	}
	id, ok, err = loadCursor(path)
	if err != nil || !ok || id != 99 {
		t.Fatalf("reload cursor: got id=%d ok=%v err=%v", id, ok, err)
	}
}
