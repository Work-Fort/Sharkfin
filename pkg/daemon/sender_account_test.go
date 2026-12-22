// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// wireFixture returns a message metadata object from the fixture shared with
// the client/go and client/ts tests.
func wireFixture(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/sender_metadata_wire.json")
	require.NoError(t, err)
	var cases map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &cases))
	require.Contains(t, cases, name)
	var out bytes.Buffer
	require.NoError(t, json.Compact(&out, cases[name]))
	return out.String()
}

// account and profile_revision are stored as sent, and a later send with
// another account leaves the earlier message alone.
func TestSendRecordsAccount(t *testing.T) {
	e := newMetadataEnv(t)
	with, without := wireFixture(t, "with_account"), wireFixture(t, "without_account")
	const other = `{"sender_metadata":{"account":"claude-home","profile_revision":"14"}}`
	for name, send := range e.sendPaths() {
		t.Run(name, func(t *testing.T) {
			require.Empty(t, send(name+"-with", with))
			require.Empty(t, send(name+"-without", without))
			require.Empty(t, send(name+"-other", other))
			require.Contains(t, send(name+"-bad", `{"sender_metadata":{"profile_revision":13}}`), "profile_revision")
			got := e.stored()
			require.JSONEq(t, with, *got[name+"-with"])
			require.JSONEq(t, without, *got[name+"-without"])
			require.JSONEq(t, other, *got[name+"-other"])
			require.NotContains(t, got, name+"-bad")
		})
	}
}

// Workers share one identity, so its account is never copied onto a message
// that does not carry its own.
func TestIdentityAccountIsNotCopied(t *testing.T) {
	e := newMetadataEnv(t)
	live := `{"model":"m1","account":"claude-work","profile_revision":"13"}`
	e.publish(live)
	require.JSONEq(t, `{"username":"alice","metadata":`+live+`}`,
		e.http(http.MethodGet, "/api/v1/me/metadata", "").Body.String(), "the identity still publishes both")
	for name, send := range e.sendPaths() {
		require.Empty(t, send(name+"-none", ""))
		require.Empty(t, send(name+"-own", `{"sender_metadata":{"model":"m2"}}`))
		got := e.stored()
		require.JSONEq(t, `{"sender_metadata":{"model":"m1"}}`, *got[name+"-none"])
		require.JSONEq(t, `{"sender_metadata":{"model":"m2"}}`, *got[name+"-own"])
	}
	for name, ask := range e.askPaths() {
		require.Empty(t, ask(name+"-ask-none", ""))
		require.Empty(t, ask(name+"-ask-own", `{"account":"claude-home","profile_revision":"14"}`))
		got := e.storedSender()
		require.JSONEq(t, `{"model":"m1"}`, got[name+"-ask-none"])
		require.JSONEq(t, `{"account":"claude-home","profile_revision":"14"}`, got[name+"-ask-own"])
	}
}

func TestIdempotentRetryKeepsAccount(t *testing.T) {
	e := newMetadataEnv(t)
	const first = `{"sender_metadata":{"account":"claude-work","profile_revision":"13"}}`
	const second = `{"sender_metadata":{"account":"claude-home","profile_revision":"14"}}`
	for i, metadata := range []string{first, second} {
		rec := e.http(http.MethodPost, "/api/v1/channels/dev/messages",
			`{"body":"once","idempotency_key":"k1","metadata":`+metadata+`}`)
		require.Equal(t, []int{http.StatusCreated, http.StatusOK}[i], rec.Code, rec.Body.String())
		var resp struct {
			Metadata json.RawMessage `json:"metadata"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		require.JSONEq(t, first, string(resp.Metadata))
	}
	require.JSONEq(t, first, *e.stored()["once"])
}

// hold_target is stored only when the send or question carries it, and a bad
// one refuses the send.
func TestSendRecordsHoldTarget(t *testing.T) {
	e := newMetadataEnv(t)
	e.publish(`{"model":"m1","hold_target":"worker:wkr_other"}`)
	const own = `{"model":"m2","hold_target":"worker:wkr_wi_1234abcd"}`
	bad := []string{"wkr_1", "team:x", "worker:", "worker:*", "agent:" + strings.Repeat("x", 129)}
	paths := e.askPaths()
	for name, send := range e.sendPaths() {
		paths[name+"-send"] = func(body, sender string) string {
			if sender != "" {
				sender = `{"sender_metadata":` + sender + `}`
			}
			return send(body, sender)
		}
	}
	require.Len(t, paths, 5)
	for name, post := range paths {
		t.Run(name, func(t *testing.T) {
			require.Empty(t, post(name+"-own", own))
			require.Empty(t, post(name+"-none", ""))
			require.Empty(t, post(name+"-without", `{"model":"m3"}`))
			for _, v := range bad {
				require.Contains(t, post(name+"-bad", `{"hold_target":"`+v+`"}`), "hold_target", v)
			}
			got := e.storedSender()
			require.JSONEq(t, own, got[name+"-own"])
			require.JSONEq(t, `{"model":"m1"}`, got[name+"-none"])
			require.JSONEq(t, `{"model":"m3"}`, got[name+"-without"])
			require.NotContains(t, got, name+"-bad")
		})
	}
}
