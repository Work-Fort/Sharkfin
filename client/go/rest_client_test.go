// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestRESTClient_APIKeyUsesApiKeyV1Scheme(t *testing.T) {
	gotAuth := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	c := NewRESTClient(srv.URL, WithAPIKey("wf-svc_secret"))
	_, _ = c.Channels(context.Background())

	if gotAuth != "ApiKey-v1 wf-svc_secret" {
		t.Errorf("Authorization = %q, want %q", gotAuth, "ApiKey-v1 wf-svc_secret")
	}
}

func TestNewRESTClient_NoDial(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	if c == nil {
		t.Fatal("NewRESTClient returned nil")
	}
	// Constructor must not open a WS connection — nothing to close
	// beyond its own http.Client transport. Calling Close is a no-op
	// but must not panic.
	if err := c.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}

func TestRESTClientRegister(t *testing.T) {
	called := false
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/auth/register", func(w http.ResponseWriter, r *http.Request) {
		called = true
		if got := r.Header.Get("Authorization"); got != "ApiKey-v1 tok" {
			t.Errorf("Authorization = %q, want ApiKey-v1 tok", got)
		}
		w.WriteHeader(http.StatusCreated)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	if err := c.Register(context.Background()); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if !called {
		t.Error("expected POST /api/v1/auth/register to be called")
	}
}

func TestRESTClientChannels(t *testing.T) {
	// REST endpoint returns a bare JSON array (server includes an extra
	// {id} field per channel that the client ignores). Verify decode
	// into the shared []Channel type works.
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/channels", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode([]map[string]any{
			{"id": 1, "name": "general", "public": true, "member": true},
			{"id": 2, "name": "alpha", "public": false, "member": false},
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	channels, err := c.Channels(context.Background())
	if err != nil {
		t.Fatalf("Channels: %v", err)
	}
	if len(channels) != 2 {
		t.Fatalf("len = %d, want 2", len(channels))
	}
	if channels[0].Name != "general" || !channels[0].Public || !channels[0].Member {
		t.Errorf("channels[0] = %+v", channels[0])
	}
	if channels[1].Name != "alpha" || channels[1].Public || channels[1].Member {
		t.Errorf("channels[1] = %+v", channels[1])
	}
}

func TestRESTClientCreateChannel(t *testing.T) {
	var gotName string
	var gotPublic bool
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/channels", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name   string `json:"name"`
			Public bool   `json:"public"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		gotName = body.Name
		gotPublic = body.Public
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{"id": 11, "name": body.Name, "public": body.Public})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	if err := c.CreateChannel(context.Background(), "general", true); err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	if gotName != "general" || !gotPublic {
		t.Errorf("server saw name=%q public=%v", gotName, gotPublic)
	}
}

func TestRESTClientJoinChannel(t *testing.T) {
	var gotChannel string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/channels/{channel}/join", func(w http.ResponseWriter, r *http.Request) {
		gotChannel = r.PathValue("channel")
		w.WriteHeader(http.StatusOK)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	if err := c.JoinChannel(context.Background(), "general"); err != nil {
		t.Fatalf("JoinChannel: %v", err)
	}
	if gotChannel != "general" {
		t.Errorf("path channel = %q, want general", gotChannel)
	}
}

func TestRESTClientSendMessage(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages", func(w http.ResponseWriter, r *http.Request) {
		if got := r.PathValue("channel"); got != "general" {
			t.Errorf("channel = %q, want general", got)
		}
		var body struct {
			Body     string `json:"body"`
			ThreadID *int64 `json:"thread_id,omitempty"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		if body.Body != "hello" {
			t.Errorf("body = %q, want hello", body.Body)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{"id": 42, "body": body.Body, "sent_at": "2026-04-18T00:00:00Z"})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	id, err := c.SendMessage(context.Background(), "general", "hello", nil)
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if id != 42 {
		t.Errorf("id = %d, want 42", id)
	}
}

func TestRESTClientSendMessageMetadata(t *testing.T) {
	// The server expects metadata as a JSON object (map[string]any),
	// not a JSON string. Verify the client parses the JSON-string
	// SendOpts.Metadata into an object before transmitting.
	var gotMetadata any
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Body     string `json:"body"`
			Metadata any    `json:"metadata"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("server decode: %v", err)
		}
		gotMetadata = body.Metadata
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{"id": 99, "body": body.Body, "sent_at": "2026-04-18T00:00:00Z"})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	meta := `{"event_type":"task_assignment","event_payload":{"task_id":"42"}}`
	id, err := c.SendMessage(context.Background(), "general", "body", &SendOpts{Metadata: &meta})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if id != 99 {
		t.Errorf("id = %d, want 99", id)
	}
	m, ok := gotMetadata.(map[string]any)
	if !ok {
		t.Fatalf("metadata wire type = %T, want map[string]any (was sent as a JSON string?)", gotMetadata)
	}
	if got := m["event_type"]; got != "task_assignment" {
		t.Errorf("metadata.event_type = %v, want task_assignment", got)
	}
	payload, ok := m["event_payload"].(map[string]any)
	if !ok {
		t.Fatalf("metadata.event_payload type = %T, want map[string]any", m["event_payload"])
	}
	if payload["task_id"] != "42" {
		t.Errorf("metadata.event_payload.task_id = %v, want 42", payload["task_id"])
	}
}

func TestRESTClientSendMessageInvalidMetadata(t *testing.T) {
	// Invalid JSON in SendOpts.Metadata must be rejected before any
	// network call so the caller gets a clear error.
	called := false
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages", func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusCreated)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	bad := `not-json`
	if _, err := c.SendMessage(context.Background(), "general", "body", &SendOpts{Metadata: &bad}); err == nil {
		t.Fatal("expected error for invalid metadata JSON")
	}
	if called {
		t.Error("server should not have been contacted with invalid metadata")
	}
}

func TestRESTClientListMessages(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/channels/{channel}/messages", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("limit"); got != "10" {
			t.Errorf("limit = %q, want 10", got)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode([]map[string]any{
			{"id": 1, "from": "alice", "body": "hi", "sent_at": "2026-04-18T00:00:00Z"},
			{"id": 2, "from": "bob", "body": "yo", "sent_at": "2026-04-18T00:00:01Z"},
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	limit := 10
	msgs, err := c.ListMessages(context.Background(), "general", &HistoryOpts{Limit: &limit})
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("len = %d, want 2", len(msgs))
	}
	if msgs[0].From != "alice" || msgs[1].From != "bob" {
		t.Errorf("msgs = %+v", msgs)
	}
}

func TestRESTClientRegisterWebhook(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/webhooks", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			URL string `json:"url"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{"id": "hook-xyz", "url": req.URL, "active": true})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	id, err := c.RegisterWebhook(context.Background(), "http://example.com/hook")
	if err != nil {
		t.Fatalf("RegisterWebhook: %v", err)
	}
	if id != "hook-xyz" {
		t.Errorf("id = %q, want hook-xyz", id)
	}
}

func TestRESTClientListWebhooks(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/webhooks", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode([]map[string]any{
			{"id": "h1", "url": "http://a/", "active": true},
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	hooks, err := c.ListWebhooks(context.Background())
	if err != nil {
		t.Fatalf("ListWebhooks: %v", err)
	}
	if len(hooks) != 1 || hooks[0].ID != "h1" {
		t.Errorf("hooks = %+v", hooks)
	}
}

func TestRESTClientUnregisterWebhook(t *testing.T) {
	var gotID string
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /api/v1/webhooks/{id}", func(w http.ResponseWriter, r *http.Request) {
		gotID = r.PathValue("id")
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	if err := c.UnregisterWebhook(context.Background(), "hook-abc"); err != nil {
		t.Fatalf("UnregisterWebhook: %v", err)
	}
	if gotID != "hook-abc" {
		t.Errorf("gotID = %q, want hook-abc", gotID)
	}
}

func TestRESTClientErrorMapping(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		wantIs error
	}{
		{"not_found", http.StatusNotFound, "channel not found\n", ErrNotFound},
		{"conflict", http.StatusConflict, "channel exists\n", ErrConflict},
		{"bad_request", http.StatusBadRequest, "name is required\n", ErrBadRequest},
		{"unauthorized", http.StatusUnauthorized, "unauthorized\n", ErrUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("POST /api/v1/channels/{channel}/join", func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, tc.body, tc.status)
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()

			c := NewRESTClient(srv.URL, WithAPIKey("tok"))
			err := c.JoinChannel(context.Background(), "general")
			if err == nil {
				t.Fatal("expected error")
			}
			if !errors.Is(err, tc.wantIs) {
				t.Errorf("errors.Is(err, %v) = false; err = %v", tc.wantIs, err)
			}
			var se *ServerError
			if !errors.As(err, &se) {
				t.Fatalf("expected *ServerError, got %T", err)
			}
			if se.Status != tc.status {
				t.Errorf("Status = %d, want %d", se.Status, tc.status)
			}
		})
	}
}

func TestRESTClientRoundTrip(t *testing.T) {
	// Minimal in-memory state — enough to prove the four calls
	// interlock correctly over REST only, without any WS connection.
	type chRecord struct {
		name     string
		public   bool
		members  map[string]bool
		messages []map[string]any
		nextID   int64
	}
	channels := map[string]*chRecord{}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/channels", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name   string `json:"name"`
			Public bool   `json:"public"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		if _, ok := channels[body.Name]; ok {
			http.Error(w, "channel exists", http.StatusConflict)
			return
		}
		channels[body.Name] = &chRecord{name: body.Name, public: body.Public, members: map[string]bool{"creator": true}}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{"id": 1, "name": body.Name, "public": body.Public})
	})
	mux.HandleFunc("POST /api/v1/channels/{channel}/join", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("channel")
		ch, ok := channels[name]
		if !ok {
			http.Error(w, "channel not found", http.StatusNotFound)
			return
		}
		ch.members["caller"] = true
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /api/v1/channels/{channel}/messages", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("channel")
		ch, ok := channels[name]
		if !ok {
			http.Error(w, "channel not found", http.StatusNotFound)
			return
		}
		var body struct {
			Body string `json:"body"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		ch.nextID++
		msg := map[string]any{"id": ch.nextID, "from": "caller", "body": body.Body, "sent_at": "2026-04-18T00:00:00Z"}
		ch.messages = append(ch.messages, msg)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{"id": ch.nextID, "body": body.Body, "sent_at": msg["sent_at"]})
	})
	mux.HandleFunc("GET /api/v1/channels/{channel}/messages", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("channel")
		ch, ok := channels[name]
		if !ok {
			http.Error(w, "channel not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(ch.messages)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	ctx := context.Background()

	if err := c.CreateChannel(ctx, "demo", true); err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	if err := c.JoinChannel(ctx, "demo"); err != nil {
		t.Fatalf("JoinChannel: %v", err)
	}
	id, err := c.SendMessage(ctx, "demo", "hello", nil)
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if id != 1 {
		t.Errorf("id = %d, want 1", id)
	}
	msgs, err := c.ListMessages(ctx, "demo", nil)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	if len(msgs) != 1 || msgs[0].Body != "hello" {
		t.Errorf("msgs = %+v", msgs)
	}
}

func TestRESTClientRenameChannel(t *testing.T) {
	var gotChannel, gotName string
	mux := http.NewServeMux()
	mux.HandleFunc("PATCH /api/v1/channels/{channel}", func(w http.ResponseWriter, r *http.Request) {
		gotChannel = r.PathValue("channel")
		var body struct {
			Name string `json:"name"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		gotName = body.Name
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"id": 1, "old_name": gotChannel, "new_name": gotName})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	if err := c.RenameChannel(context.Background(), "agent-ops", "ops"); err != nil {
		t.Fatalf("RenameChannel: %v", err)
	}
	if gotChannel != "agent-ops" || gotName != "ops" {
		t.Errorf("got (%q, %q), want (agent-ops, ops)", gotChannel, gotName)
	}
}

func TestRESTClientMoveAndArchiveChannel(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.Path+" "+strings.TrimSpace(string(raw)))
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"id":1}`))
	}))
	defer srv.Close()

	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	ctx := context.Background()
	for _, err := range []error{
		c.MoveChannel(ctx, "writers", "show"),
		c.MoveChannel(ctx, "writers", ""),
		c.ArchiveChannel(ctx, "writers"),
		c.UnarchiveChannel(ctx, "writers"),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		`PATCH /api/v1/channels/writers {"parent":"show"}`,
		`PATCH /api/v1/channels/writers {"parent":""}`,
		`POST /api/v1/channels/writers/archive `,
		`POST /api/v1/channels/writers/unarchive `,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("requests = %q, want %q", got, want)
	}
}

func TestRESTClientChannelAliases(t *testing.T) {
	var added, removed, listed string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/channels/{channel}/aliases", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Alias string `json:"alias"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		added = r.PathValue("channel") + "<-" + body.Alias
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{"alias": body.Alias, "channel_id": 3, "channel_name": r.PathValue("channel")})
	})
	mux.HandleFunc("GET /api/v1/channel-aliases", func(w http.ResponseWriter, r *http.Request) {
		listed = r.URL.Query().Get("channel")
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode([]map[string]any{{"alias": "agent-ops", "channel_id": 3, "channel_name": "ops", "channel_uuid": "u"}})
	})
	mux.HandleFunc("DELETE /api/v1/channel-aliases/{alias}", func(w http.ResponseWriter, r *http.Request) {
		removed = r.PathValue("alias")
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	a, err := c.AddChannelAlias(context.Background(), "ops", "agent-ops")
	if err != nil {
		t.Fatalf("AddChannelAlias: %v", err)
	}
	if added != "ops<-agent-ops" || a.ChannelName != "ops" || a.Alias != "agent-ops" {
		t.Errorf("add: got %q %+v", added, a)
	}
	list, err := c.ListChannelAliases(context.Background(), "ops")
	if err != nil {
		t.Fatalf("ListChannelAliases: %v", err)
	}
	if listed != "ops" || len(list) != 1 || list[0].Alias != "agent-ops" {
		t.Errorf("list: got %q %+v", listed, list)
	}
	if err := c.RemoveChannelAlias(context.Background(), "agent-ops"); err != nil {
		t.Fatalf("RemoveChannelAlias: %v", err)
	}
	if removed != "agent-ops" {
		t.Errorf("remove: got %q", removed)
	}
}

func TestRESTClientReadCursorsAndMarkRead(t *testing.T) {
	var gotReadID int64
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/channels/{channel}/read", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			MessageID int64 `json:"message_id"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		gotReadID = body.MessageID
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /api/v1/channels/{channel}/read-cursors", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"channel":           r.PathValue("channel"),
			"latest_message_id": 7,
			"cursors": []map[string]any{
				{"username": "kazw", "type": "user", "last_read_message_id": 7},
			},
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	id := int64(7)
	if err := c.MarkRead(context.Background(), "sharkfin", &id); err != nil {
		t.Fatalf("MarkRead: %v", err)
	}
	if gotReadID != 7 {
		t.Errorf("got message_id=%d, want 7", gotReadID)
	}
	res, err := c.ReadCursors(context.Background(), "sharkfin")
	if err != nil {
		t.Fatalf("ReadCursors: %v", err)
	}
	if res.LatestMessageID != 7 || len(res.Cursors) != 1 || res.Cursors[0].Username != "kazw" {
		t.Fatalf("unexpected ReadCursors: %+v", res)
	}
}

func TestSendOptsIdempotencyAndMentions(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = nil
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("server decode: %v", err)
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":7,"seq":3,"unresolved_mentions":["ghost"]}`))
	}))
	defer srv.Close()
	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	ctx := context.Background()

	sent, err := c.SendMessageResult(ctx, "general", "hi", &SendOpts{IdempotencyKey: "k1", Mentions: []string{}})
	if err != nil {
		t.Fatalf("SendMessageResult: %v", err)
	}
	if len(sent.UnresolvedMentions) != 1 || sent.UnresolvedMentions[0] != "ghost" {
		t.Errorf("UnresolvedMentions = %v", sent.UnresolvedMentions)
	}
	if got["idempotency_key"] != "k1" {
		t.Errorf("idempotency_key = %v", got["idempotency_key"])
	}
	if m, ok := got["mentions"].([]any); !ok || len(m) != 0 {
		t.Errorf("mentions = %#v, want an empty array on the wire", got["mentions"])
	}

	if _, err := c.SendMessage(ctx, "general", "hi", &SendOpts{}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	for _, k := range []string{"idempotency_key", "mentions"} {
		if _, ok := got[k]; ok {
			t.Errorf("%s sent although unset", k)
		}
	}

	// The WS client refuses instead of silently dropping the options.
	for _, opts := range []*SendOpts{{IdempotencyKey: "k1"}, {Mentions: []string{}}} {
		if _, err := (&Client{}).SendMessage(ctx, "general", "hi", opts); !errors.Is(err, ErrUnsupported) {
			t.Errorf("ws send with %+v: err = %v, want ErrUnsupported", opts, err)
		}
	}
}

func TestRESTClientGetChannel(t *testing.T) {
	var gotChannel string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/channels/{channel}", func(w http.ResponseWriter, r *http.Request) {
		gotChannel = r.PathValue("channel")
		if gotChannel == "missing" {
			http.Error(w, "channel not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"id": 7, "uuid": "0b9f1c4e-8f2d-4c3a-9a51-6a7b2c1d0e3f", "name": "infra",
			"public": false, "member": true, "notify_level": "mentions",
			"archived": true, "archived_at": "2026-12-18T09:00:00Z", "archived_by": "alice",
			"starred": true, "aliases": []string{"agent-infra"},
			"parent_id": 3, "parent_uuid": "p-uuid", "parent_name": "ops", "display_name": "Infra",
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewRESTClient(srv.URL, WithAPIKey("tok"))
	ch, err := c.GetChannel(context.Background(), "agent infra/x")
	if err != nil {
		t.Fatalf("GetChannel: %v", err)
	}
	if gotChannel != "agent infra/x" {
		t.Errorf("server saw channel %q", gotChannel)
	}
	if ch.ID != 7 || ch.UUID == "" || ch.Name != "infra" || ch.Public || !ch.Member ||
		ch.NotifyLevel != "mentions" || !ch.Archived || ch.ArchivedAt != "2026-12-18T09:00:00Z" ||
		ch.ArchivedBy != "alice" || !ch.Starred || len(ch.Aliases) != 1 || ch.Aliases[0] != "agent-infra" ||
		ch.ParentID == nil || *ch.ParentID != 3 || ch.ParentUUID != "p-uuid" || ch.ParentName != "ops" ||
		ch.DisplayName != "Infra" {
		t.Errorf("channel = %+v", ch)
	}

	if _, err := c.GetChannel(context.Background(), "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: err = %v, want ErrNotFound", err)
	}
}

func TestRESTClientChannelDisplayName(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.Path+" "+string(raw))
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := NewRESTClient(srv.URL)
	if err := c.CreateChannelWithDisplayName(context.Background(), "tangledcubed", "Tangled³", true); err != nil {
		t.Fatal(err)
	}
	if err := c.SetChannelDisplayName(context.Background(), "tangledcubed", ""); err != nil {
		t.Fatal(err)
	}
	want := []string{
		`POST /api/v1/channels {"display_name":"Tangled³","name":"tangledcubed","public":true}`,
		`PATCH /api/v1/channels/tangledcubed {"display_name":""}`,
	}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("requests = %q, want %q", got, want)
	}
}
