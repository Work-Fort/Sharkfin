// SPDX-License-Identifier: Apache-2.0
package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestRESTMyMetadata(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got = r.Method + " " + r.URL.Path + " " + string(raw)
		_, _ = w.Write([]byte(`{"username":"me","metadata":{"model":"m1"}}`))
	}))
	defer srv.Close()
	c := NewRESTClient(srv.URL)
	ctx := context.Background()

	for _, tc := range []struct {
		call func() (map[string]any, error)
		want string
	}{
		{func() (map[string]any, error) { return c.GetMyMetadata(ctx) }, "GET /api/v1/me/metadata "},
		{func() (map[string]any, error) { return c.SetMyMetadata(ctx, nil) }, "PUT /api/v1/me/metadata {}"},
		{func() (map[string]any, error) { return c.PatchMyMetadata(ctx, map[string]any{"label": nil}) }, `PATCH /api/v1/me/metadata {"label":null}`},
	} {
		m, err := tc.call()
		if err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Errorf("request = %q, want %q", got, tc.want)
		}
		if m["model"] != "m1" {
			t.Errorf("metadata = %v", m)
		}
	}
}

func TestMetadataDecoding(t *testing.T) {
	var u User
	if err := json.Unmarshal([]byte(`{"username":"a","metadata":{"model":"m1"}}`), &u); err != nil {
		t.Fatal(err)
	}
	if u.Metadata["model"] != "m1" {
		t.Errorf("user metadata = %v", u.Metadata)
	}
	var m Message
	if err := json.Unmarshal([]byte(`{"from":"a","metadata":"{\"sender_metadata\":{\"model\":\"m1\"}}"}`), &m); err != nil {
		t.Fatal(err)
	}
	if m.Metadata == nil || *m.Metadata != `{"sender_metadata":{"model":"m1"}}` {
		t.Errorf("message metadata = %v", m.Metadata)
	}
}

// The wire fixture is shared with the server and client/ts tests.
func TestSenderMetadataWireFixture(t *testing.T) {
	raw, err := os.ReadFile("../../pkg/daemon/testdata/sender_metadata_wire.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases map[string]json.RawMessage
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string][2]any{
		"with_account":    {"claude-work", "13"},
		"without_account": {nil, nil},
	} {
		wire, err := json.Marshal(map[string]any{"from": "a", "metadata": string(cases[name])})
		if err != nil {
			t.Fatal(err)
		}
		var m Message
		if err := json.Unmarshal(wire, &m); err != nil {
			t.Fatal(err)
		}
		var meta struct {
			Sender map[string]any `json:"sender_metadata"`
		}
		if m.Metadata == nil {
			t.Fatalf("%s: no metadata", name)
		}
		if err := json.Unmarshal([]byte(*m.Metadata), &meta); err != nil {
			t.Fatal(err)
		}
		if got := [2]any{meta.Sender["account"], meta.Sender["profile_revision"]}; got != want {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
		if meta.Sender["model"] != "claude-opus-5-6" {
			t.Errorf("%s: model = %v", name, meta.Sender["model"])
		}
	}
}
