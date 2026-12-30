// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

const cardCallEvent = `{"call_id":"c1","message_id":5,"channel_uuid":"u","channel":"design","seq":3,"revision":2,"actor_username":"kazw","deadline_at":"2026-12-30T21:00:25Z",` +
	`"call":{"version":"1.0","callAgentFunction":{"surfaceId":"main","functionCallId":"fc-1","callFunction":{"@call":"lookup","catalogId":"https://agents.example.com/orders.json","args":{"q":"Ada"}}}}}`

func TestCardFunctionCallAndResponse(t *testing.T) {
	answers := []string{
		`{"call_id":"c1","response":{"version":"1.0","agentFunctionResponse":{"functionCallId":"fc-1","value":null}}}`,
		`{"call_id":"c1","response":{"version":"1.0","agentFunctionResponse":{"functionCallId":"fc-1","error":{"code":"TIMEOUT","message":"late"}}}}`,
	}
	var paths []string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		body = nil
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(answers) == 0 {
			http.Error(w, `{"error":"waiting","code":"call_pending"}`, http.StatusConflict)
			return
		}
		_, _ = w.Write([]byte(answers[0]))
		answers = answers[1:]
	}))
	defer srv.Close()
	c := NewRESTClient(srv.URL)
	ctx := context.Background()
	req := CardFunctionRequest{Channel: "design", Seq: 3, Revision: 2, RequestID: "r1", Call: CallAgentFunction{
		SurfaceID: "main", FunctionCallID: "fc-1", Function: CardFunction{Name: "lookup", CatalogID: "https://agents.example.com/orders.json", Args: json.RawMessage(`{"q":"Ada"}`)},
	}}
	res, err := c.CallCardFunction(ctx, req)
	if err != nil || string(res.Value) != "null" || res.Error != nil || res.FunctionCallID != "fc-1" {
		t.Fatalf("void: %+v, %v", res, err)
	}
	if fn := body["call"].(map[string]any)["callAgentFunction"].(map[string]any)["callFunction"].(map[string]any); fn["@call"] != "lookup" || fn["args"].(map[string]any)["q"] != "Ada" {
		t.Fatalf("body = %v", body)
	}
	req.Channel, req.Seq, req.MessageID = "", 0, 5
	res, err = c.CallCardFunction(ctx, req)
	if err != nil || res.Value != nil || res.Error == nil || res.Error.Code != CardFunctionTimeout {
		t.Fatalf("error: %+v, %v", res, err)
	}
	if _, err = c.CallCardFunction(ctx, req); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "call_pending") {
		t.Fatalf("conflict: %v", err)
	}
	if paths[0] != "/api/v1/channels/design/messages/3/card-function-calls" || paths[1] != "/api/v1/messages/5/card-function-calls" {
		t.Fatalf("paths = %v", paths)
	}
	for _, bad := range []CardFunctionResponse{{}, {Value: json.RawMessage("1"), Error: &CardFunctionError{}}} {
		if _, err := c.RespondCardFunction(ctx, "c1", bad); err == nil {
			t.Errorf("%+v must be refused", bad)
		}
	}
}

// A handler answers each call, and is registered again after a reconnect.
func TestHandleCardFunctions(t *testing.T) {
	registered := make(chan *websocket.Conn, 4)
	responses := make(chan string, 4)
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{}
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			var env envelope
			if conn.ReadJSON(&env) != nil {
				return
			}
			if env.Type != "card_function_handler" || string(env.D) != `{"registered":true}` {
				t.Errorf("request = %s %s", env.Type, env.D)
			}
			ok := true
			_ = conn.WriteJSON(envelope{Type: "reply", Ref: env.Ref, OK: &ok, D: env.D})
			registered <- conn
		}
	})
	mux.HandleFunc("POST /api/v1/card-function-calls/{call_id}/respond", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Response json.RawMessage `json:"response"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		responses <- r.PathValue("call_id") + " " + string(body.Response)
		_, _ = w.Write([]byte(`{"accepted":true}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", WithReconnect(func(int) time.Duration { return time.Millisecond }))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	results := make(chan error, 3)
	results <- nil
	results <- &CardFunctionError{Code: "LOCKED", Message: "Not now."}
	results <- errors.New("secret detail")
	err = c.HandleCardFunctions(ctx, func(_ context.Context, call CardFunctionCall) (any, error) {
		if call.ActorUsername != "kazw" || call.Function().Name != "lookup" || string(call.Function().Args) != `{"q":"Ada"}` {
			t.Errorf("call = %+v", call)
		}
		return nil, <-results
	})
	if err != nil {
		t.Fatal(err)
	}
	conn := <-registered
	for i, want := range []string{`"value":null`, `"code":"LOCKED"`, `"code":"FUNCTION_FAILED"`} {
		if i == 1 {
			conn.Close() // the next call comes on a new connection
			conn = <-registered
		}
		if err := conn.WriteJSON(envelope{Type: CardFunctionCallEvent, D: json.RawMessage(cardCallEvent)}); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-responses:
			if !strings.HasPrefix(got, "c1 ") || !strings.Contains(got, want) || !strings.Contains(got, `"functionCallId":"fc-1"`) || strings.Contains(got, "secret") {
				t.Errorf("response = %s, want %s", got, want)
			}
		case <-ctx.Done():
			t.Fatal("no response")
		}
	}
}
