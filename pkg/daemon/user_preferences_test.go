// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const preferencesPath = "/api/v1/me/preferences"

type preferencesVectors struct {
	Defaults json.RawMessage `json:"defaults"`
	Updates  []struct {
		ID     string          `json:"id"`
		Before json.RawMessage `json:"before"`
		Body   json.RawMessage `json:"body"`
		After  json.RawMessage `json:"after"`
		Event  json.RawMessage `json:"event"`
	} `json:"updates"`
	InvalidUpdates []struct {
		ID   string          `json:"id"`
		Body json.RawMessage `json:"body"`
	} `json:"invalid_updates"`
}

// loadPreferencesVectors reads Proto's contract vectors, and checks that the
// TypeScript client has the same ones.
func loadPreferencesVectors(t *testing.T) *preferencesVectors {
	t.Helper()
	const name = "sharkfin_user_preferences.json"
	dir, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/Work-Fort/Proto").Output()
	require.NoError(t, err)
	raw, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(dir)), "contract-tests", name))
	require.NoError(t, err)
	copied, err := os.ReadFile("../../client/ts/test/fixtures/" + name)
	require.NoError(t, err)
	require.True(t, bytes.Equal(raw, copied), "copy the vectors of the Proto version in go.mod to client/ts/test/fixtures")
	v := &preferencesVectors{}
	require.NoError(t, json.Unmarshal(raw, v))
	require.NotEmpty(t, v.Defaults)
	require.NotEmpty(t, v.Updates)
	require.NotEmpty(t, v.InvalidUpdates)
	return v
}

func TestUserPreferences(t *testing.T) {
	vectors := loadPreferencesVectors(t)
	profileBackends(t, nil, func(t *testing.T, e *profileEnv) {
		get := func(user string) string {
			return e.call(user, http.MethodGet, preferencesPath, "", http.StatusOK, &sharkfinv1.UserPreferences{})
		}
		patch := func(user, body string) string {
			return e.call(user, http.MethodPatch, preferencesPath, body, http.StatusOK, &sharkfinv1.UserPreferences{})
		}
		// Any role may: also an agent's.
		for user := range e.ids {
			require.JSONEq(t, string(vectors.Defaults), get(user), user)
		}
		require.JSONEq(t, `{"decisions_newest_first":false}`, patch("bot", `{"decisions_newest_first":false}`))

		phone, desktop, other := e.dial("sam", ""), e.dial("sam", ""), e.dial("ana", "")
		for _, v := range vectors.Updates {
			_, err := e.rest.hub.StoreUserPreferences(e.store, e.ids["sam"].ID, preferencesPatch(t, vectors.Defaults))
			require.NoError(t, err)
			if v.Before != nil {
				patch("sam", string(v.Before))
			}
			e.events(phone)
			e.events(desktop)
			require.JSONEq(t, string(v.After), patch("sam", string(v.Body)), v.ID)
			require.JSONEq(t, string(v.After), get("sam"), v.ID)
			require.JSONEq(t, string(vectors.Defaults), get("ana"), v.ID)
			for _, conn := range []string{"phone", "desktop"} {
				ws := phone
				if conn == "desktop" {
					ws = desktop
				}
				events := e.events(ws)
				if v.Event == nil {
					require.Empty(t, events, v.ID)
					continue
				}
				require.Len(t, events, 1, v.ID)
				require.Equal(t, eventUserPreferencesUpdated, events[0].Type)
				d, err := json.Marshal(events[0].D)
				require.NoError(t, err)
				require.JSONEq(t, string(v.Event), string(d), "%s on %s", v.ID, conn)
			}
		}
		for _, env := range e.events(other) {
			require.NotEqual(t, eventUserPreferencesUpdated, env.Type, "preferences are private")
		}

		patch("sam", `{"decisions_newest_first":false}`)
		for _, v := range vectors.InvalidUpdates {
			e.call("sam", http.MethodPatch, preferencesPath, string(v.Body), http.StatusBadRequest, nil)
		}
		e.call("sam", http.MethodPatch, preferencesPath, `{`, http.StatusBadRequest, nil)
		require.JSONEq(t, `{"decisions_newest_first":false}`, get("sam"))
		// Nobody is signed in.
		for _, method := range []string{http.MethodGet, http.MethodPatch} {
			res, _ := e.do("", method, preferencesPath, "application/json", []byte(`{}`))
			require.Equal(t, http.StatusUnauthorized, res.StatusCode, method)
		}
	})
}

func preferencesPatch(t *testing.T, body json.RawMessage) (p domain.UserPreferencesPatch) {
	t.Helper()
	var req sharkfinv1.UpdateUserPreferencesRequest
	requireProtoAnswer(t, body, &req)
	p.DecisionsNewestFirst = req.DecisionsNewestFirst
	return p
}
