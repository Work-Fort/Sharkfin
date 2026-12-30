// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/charmbracelet/log"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite/sqlitetest"
)

type cwCheckStep struct {
	Do          string          `json:"do"`
	Change      json.RawMessage `json:"change"`
	Post        cwPost          `json:"post"`
	Events      []cwEvent       `json:"events"`
	MessageID   string          `json:"message_id"`
	Unavailable bool            `json:"unavailable"`
	Caller      string          `json:"caller"`
	Method      string          `json:"method"`
	Path        string          `json:"path"`
	Request     json.RawMessage `json:"request"`
	ProofOf     *struct {
		Subscriber string `json:"subscriber"`
		TargetID   string `json:"target_id"`
		MessageID  string `json:"message_id"`
	} `json:"proof_of"`
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body"`
}

// wakeCheckStore fails the reads named in fail.
type wakeCheckStore struct {
	domain.Store
	fail map[string]bool
}

var errStoreDown = errors.New("store is down")

func (s wakeCheckStore) GetSetting(key string) (string, error) {
	if s.fail["setting"] && key == domain.SettingWakeProofKey {
		return "", errStoreDown
	}
	return s.Store.GetSetting(key)
}

func (s wakeCheckStore) GetChannelWakeDelivery(messageID int64, identityID string) (*domain.ChannelWakeOptIn, error) {
	if s.fail["delivery"] {
		return nil, errStoreDown
	}
	return s.Store.GetChannelWakeDelivery(messageID, identityID)
}

func (s wakeCheckStore) GetChannelByID(id int64) (*domain.Channel, error) {
	if s.fail["channel"] {
		return nil, errStoreDown
	}
	return s.Store.GetChannelByID(id)
}

func (s wakeCheckStore) GetIdentityByID(id string) (*domain.Identity, error) {
	if s.fail["identity"] {
		return nil, errStoreDown
	}
	return s.Store.GetIdentityByID(id)
}

func (s wakeCheckStore) IsChannelMember(channelID int64, identityID string) (bool, error) {
	if s.fail["member"] {
		return false, errStoreDown
	}
	return s.Store.IsChannelMember(channelID, identityID)
}

// deliveries is what a check must not change.
func (e *cwEnv) deliveries() (out []string) {
	e.t.Helper()
	rows, err := e.db.Query("SELECT message_id || ' ' || identity_id || ' ' || opt_in_generation || ' ' || created_at FROM channel_wake_deliveries ORDER BY 1")
	require.NoError(e.t, err)
	defer rows.Close()
	for rows.Next() {
		var s string
		require.NoError(e.t, rows.Scan(&s))
		out = append(out, s)
	}
	require.NoError(e.t, rows.Err())
	return out
}

func TestChannelWakeVectors_CheckTarget(t *testing.T) {
	v := loadChannelWakeVectors(t)
	var logs bytes.Buffer
	log.SetOutput(&logs)
	log.SetLevel(log.DebugLevel)
	defer func() { log.SetOutput(os.Stderr); log.SetLevel(log.InfoLevel) }()
	var mu sync.Mutex
	secrets := map[string]bool{}
	secret := func(s string) {
		mu.Lock()
		defer mu.Unlock()
		secrets[s] = true
	}
	t.Run("cases", func(t *testing.T) { // returns when all of them are done
		for _, c := range v.CheckTarget {
			t.Run(c.ID, func(t *testing.T) {
				t.Parallel()
				e := newCWEnv(t, v, c.OptIns)
				ids := map[string]int64{} // the message IDs of the vectors
				type sentTo struct{ subscriber, target, message string }
				proofs := map[sentTo]string{}
				for n, step := range c.Steps {
					where := fmt.Sprintf("step %d: %s", n+1, step.Do)
					e.apply(step.Change)
					switch step.Do {
					case "post":
						msg := e.post(step.Post, v.Now)
						ids[step.Post.MessageID] = msg.MessageID
						for _, subscriber := range e.state.Policy.Subscribers {
							got := e.rest.wakeEventsForSubscriber(e.rel.Current(), msg, subscriber)
							require.Len(t, got, len(step.Events), where)
							slices.SortFunc(got, func(a, b WakeEvent) int { return strings.Compare(a.TargetID, b.TargetID) })
							for i, want := range step.Events {
								require.Equal(t, want, cwEvent{got[i].Event, got[i].TargetID, got[i].ResolvedHandle}, where)
								raw, err := json.Marshal(got[i])
								require.NoError(t, err)
								channel := want.Event == wakeEventOfflineChannelMessage
								require.Equal(t, channel, got[i].TargetProof != "", where)
								require.Equal(t, channel, strings.Contains(string(raw), "target_proof"), where)
								requireProtoAnswer(t, raw, &sharkfinv1.WakeEvent{})
								proofs[sentTo{subscriber, want.TargetID, step.Post.MessageID}] = got[i].TargetProof
							}
						}
					case "request":
						require.Equal(t, step.Status, e.call(step.Caller, step.Method, step.Path, "").Code, where)
					case "prune":
						e.exec("UPDATE channel_wake_deliveries SET created_at = ? WHERE message_id = ?", time.Now().UTC().Add(-time.Hour), ids[step.MessageID])
						removed, err := e.store.PruneChannelWakeDeliveries(time.Now().Add(-time.Minute), 100)
						require.NoError(t, err)
						require.EqualValues(t, 1, removed, where)
					case "restart":
						e.stop()
						e.start()
						e.apply(nil)
					case "check":
						body := string(step.Request)
						var fields map[string]any
						if json.Unmarshal(step.Request, &fields) == nil {
							switch id := fields["message_id"].(type) {
							case string:
								if real, ok := ids[id]; ok {
									fields["message_id"] = strconv.FormatInt(real, 10)
								}
							case float64:
								if real, ok := ids[strconv.FormatFloat(id, 'f', -1, 64)]; ok {
									fields["message_id"] = real
								}
							}
							if p := step.ProofOf; p != nil {
								proof := proofs[sentTo{p.Subscriber, p.TargetID, p.MessageID}]
								require.NotEmpty(t, proof, where)
								fields["target_proof"] = proof
							}
							raw, err := json.Marshal(fields)
							require.NoError(t, err)
							body = string(raw)
						}
						if step.Unavailable {
							e.rest.store = wakeCheckStore{e.store, map[string]bool{"setting": true, "delivery": true, "channel": true}}
						}
						before := e.deliveries()
						w := e.call(step.Caller, http.MethodPost, "/api/v1/wake/check-target", body)
						e.rest.store = e.store
						require.Equal(t, step.Status, w.Code, "%s: %s", where, w.Body)
						require.Equal(t, v.CheckCacheControl, w.Header().Get("Cache-Control"), where)
						require.Equal(t, before, e.deliveries(), where)
						if step.Body != nil {
							// The exact bytes: false is written too, and there is nothing else.
							var want bytes.Buffer
							require.NoError(t, json.Compact(&want, step.Body))
							require.Equal(t, want.String(), strings.ReplaceAll(strings.TrimSpace(w.Body.String()), " ", ""), where)
						}
					default:
						t.Fatalf("unknown step %q", step.Do)
					}
				}
				if key, err := e.store.GetSetting(domain.SettingWakeProofKey); err == nil {
					secret(key)
				}
				for _, proof := range proofs {
					if proof != "" {
						secret(proof)
					}
				}
			})
		}
	})
	require.NotEmpty(t, secrets)
	require.Contains(t, logs.String(), "wake: check target", "logs are captured")
	for s := range secrets {
		require.NotContains(t, logs.String(), s)
	}
}

// checkEnv has one post that woke id-build through a private channel, and the
// request that id-flow would send about it.
func checkEnv(t *testing.T) (e *cwEnv, body string) {
	t.Helper()
	v := loadChannelWakeVectors(t)
	const secret = "00000000-0000-4000-8000-000000000002"
	e = newCWEnv(t, v, []cwOptIn{{Channel: secret, Identity: "id-build", CreatedAt: v.Now}})
	msg := e.post(cwPost{Channel: secret, From: "id-alice", FromType: "user", Body: "look"}, v.Now)
	events := e.rest.wakeEventsForSubscriber(e.rel.Current(), msg, "id-flow")
	require.Len(t, events, 1)
	ev := events[0]
	raw, err := json.Marshal(map[string]any{
		"channel_uuid": ev.ChannelUUID, "target_id": ev.TargetID, "target": ev.Target, "message_id": ev.MessageID, "target_proof": ev.TargetProof,
	})
	require.NoError(t, err)
	return e, string(raw)
}

func (e *cwEnv) check(body string) (int, string) {
	e.t.Helper()
	w := e.call("id-flow", http.MethodPost, "/api/v1/wake/check-target", body)
	return w.Code, strings.ReplaceAll(strings.TrimSpace(w.Body.String()), " ", "")
}

func (e *cwEnv) requireCheck(body, want string) {
	e.t.Helper()
	code, got := e.check(body)
	require.Equal(e.t, http.StatusOK, code, got)
	require.Equal(e.t, want, got)
}

func TestCheckWakeTarget_Unavailable(t *testing.T) {
	e, body := checkEnv(t)
	e.requireCheck(body, `{"eligible":true}`)
	for _, part := range []string{"setting", "delivery", "channel", "identity", "member"} {
		e.rest.store = wakeCheckStore{e.store, map[string]bool{part: true}}
		code, got := e.check(body)
		require.Equal(t, http.StatusServiceUnavailable, code, "%s: %s", part, got)
		require.NotContains(t, got, "store is down", part)
	}
	e.rest.store = e.store

	// Without a policy only a super admin gets that far, and nothing is known
	// about who may be woken.
	require.NoError(t, e.store.SetUserRole("flow", domain.RoleSuperAdmin))
	e.rel.SetPolicy(nil, nil)
	code, _ := e.check(body)
	require.Equal(t, http.StatusServiceUnavailable, code)
}

func TestCheckWakeTarget_LostMembership(t *testing.T) {
	e, body := checkEnv(t)
	e.requireCheck(body, `{"eligible":true}`)
	e.exec("DELETE FROM channel_members WHERE channel_id = ? AND identity_id = ?", e.channel("secret").ID, "id-build")
	e.requireCheck(body, `{"eligible":false}`)
}

func TestCheckWakeTarget_Body(t *testing.T) {
	e, body := checkEnv(t)
	for _, bad := range []string{"", "null", "{", `"x"`, strings.Replace(body, `"build"`, "\"build\xff\"", 1), `{"target":"` + strings.Repeat("x", maxWakeCheckBytes) + `"}`} {
		code, _ := e.check(bad)
		require.Equal(t, http.StatusBadRequest, code, "%.40q", bad)
	}
}

func TestWakeProofKey(t *testing.T) {
	e, body := checkEnv(t)
	raw, err := e.store.GetSetting(domain.SettingWakeProofKey)
	require.NoError(t, err)
	require.Len(t, raw, 2*wakeProofKeyBytes)

	// A check before the first event makes no key.
	e.exec("DELETE FROM settings WHERE key = ?", domain.SettingWakeProofKey)
	e.requireCheck(body, `{"eligible":false}`)
	_, err = e.store.GetSetting(domain.SettingWakeProofKey)
	require.ErrorIs(t, err, domain.ErrSettingNotFound)

	// A new key makes the old proofs worthless.
	key, err := ensureWakeProofKey(e.store)
	require.NoError(t, err)
	again, err := ensureWakeProofKey(e.store)
	require.NoError(t, err)
	require.Equal(t, key, again)
	e.requireCheck(body, `{"eligible":false}`)

	// A damaged key is no key and isn't replaced. Mentions don't need one.
	for _, damaged := range []string{"", "00", strings.Repeat("zz", wakeProofKeyBytes)} {
		require.NoError(t, e.store.SetSetting(domain.SettingWakeProofKey, damaged))
		code, _ := e.check(body)
		require.Equal(t, http.StatusServiceUnavailable, code)
		ch := e.channel("secret")
		msg := domain.MessageEvent{
			ChannelUUID: ch.UUID, From: "alice", FromSubject: "sub-id-alice", MessageID: 999, MessageSeq: 9, MentionsExplicit: true,
			Mentions: []string{"build"}, MentionIdentityIDs: []string{"id-build"},
			ChannelWakes: []domain.ChannelWake{{IdentityID: "id-test", Username: "test", Generation: 1}},
		}
		events := e.rest.wakeEventsForSubscriber(e.rel.Current(), msg, "id-flow")
		require.Len(t, events, 1)
		require.Equal(t, wakeEventOfflineMention, events[0].Event)
		stored, err := e.store.GetSetting(domain.SettingWakeProofKey)
		require.NoError(t, err)
		require.Equal(t, damaged, stored)
	}
}

// Each part of the binding changes the proof.
func TestWakeBindingProof(t *testing.T) {
	key := bytes.Repeat([]byte{1}, wakeProofKeyBytes)
	base := wakeBinding{"sub", "ch", "id", "name", 7, 3}
	seen := map[string]bool{}
	for _, b := range []wakeBinding{
		base, {"sub2", "ch", "id", "name", 7, 3}, {"sub", "ch2", "id", "name", 7, 3}, {"sub", "ch", "id2", "name", 7, 3},
		{"sub", "ch", "id", "name2", 7, 3}, {"sub", "ch", "id", "name", 8, 3}, {"sub", "ch", "id", "name", 7, 4},
		{"sub", "chid", "", "name", 7, 3}, {"sub", `ch","id`, "", "name", 7, 3},
	} {
		p, err := b.proof(key)
		require.NoError(t, err)
		require.False(t, seen[p], "%+v", b)
		seen[p] = true
	}
	p, err := base.proof(bytes.Repeat([]byte{2}, wakeProofKeyBytes))
	require.NoError(t, err)
	require.False(t, seen[p])
}

func TestWakeProofKeyIsSecret(t *testing.T) {
	e, _ := checkEnv(t)
	key, err := e.store.GetSetting(domain.SettingWakeProofKey)
	require.NoError(t, err)
	require.NoError(t, e.store.SetUserRole("alice", domain.RoleSuperAdmin))
	e.mux.HandleFunc("GET /api/v1/admin/settings", e.rest.handleAdminGetSettings)
	e.mux.HandleFunc("PUT /api/v1/admin/settings", e.rest.handleAdminSetSetting)
	w := e.call("id-alice", http.MethodGet, "/api/v1/admin/settings", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body)
	require.NotContains(t, w.Body.String(), key)
	require.NotContains(t, w.Body.String(), domain.WakeProofKeySettingPrefix)

	planted := strings.Repeat("ab", wakeProofKeyBytes)
	for _, name := range []string{domain.SettingWakeProofKey, domain.WakeProofKeySettingPrefix + "_previous"} {
		w = e.call("id-alice", http.MethodPut, "/api/v1/admin/settings", fmt.Sprintf(`{"key":%q,"value":%q}`, name, planted))
		require.Equal(t, http.StatusBadRequest, w.Code, w.Body)
		require.NotContains(t, w.Body.String(), planted)
		_, err = SetServerSetting(e.store, name, planted)
		require.ErrorContains(t, err, "is reserved")
		require.NotContains(t, err.Error(), planted)
	}
	stored, err := e.store.GetSetting(domain.SettingWakeProofKey)
	require.NoError(t, err)
	require.Equal(t, key, stored)
}

// The stream itself carries the proof, a different one for each subscriber.
func TestWakeStreamTargetProof(t *testing.T) {
	env := newWakeEnv(t, "")
	env.setPolicy(strings.Replace(fmt.Sprintf(wakeTestPolicy, ""), `"subscribers": ["group:flow"]`, `"subscribers": ["group:flow", "svc"]`, 1))
	env.optIn("offline", "lobby")
	flow, svc := env.subscribe("flow"), env.subscribe("svc")
	env.send("kazw", "lobby", "look")
	a, b := flow.next(), svc.next()
	require.Equal(t, wakeEventOfflineChannelMessage, a.Event)
	require.NotEmpty(t, a.TargetProof)
	require.NotEmpty(t, b.TargetProof)
	require.NotEqual(t, a.TargetProof, b.TargetProof)
	env.send("kazw", "lobby", "@offline look")
	a = flow.next()
	require.Equal(t, wakeEventOfflineMention, a.Event)
	require.Empty(t, a.TargetProof)
}

// Also the sign-in middleware's refusal stays out of caches.
func TestCheckWakeTargetRoute(t *testing.T) {
	store, err := sqlitetest.OpenAt(filepath.Join(t.TempDir(), "s.db"))
	require.NoError(t, err)
	_, err = store.SavePolicyRevision(fmt.Sprintf(wakeTestPolicy, ""), "test", "wake")
	require.NoError(t, err)
	flow, err := store.UpsertIdentity("sub-flow", "flow", "flow", "service", "user")
	require.NoError(t, err)
	ln := listenLocal(t)
	srv, err := NewServerWithConfig(t.Context(), ServerConfig{
		Addr: ln.Addr().String(), Listener: ln, Store: store, PongTimeout: 20 * time.Second, Bus: domain.NewEventBus(), Version: "test",
		OIDC: &auth.OIDCConfig{Issuer: "https://issuer.example.com", ClientID: "test", CacheFile: filepath.Join(t.TempDir(), "oidc-cache.json")},
	})
	require.NoError(t, err)
	startDaemon(t, srv)
	token, _, err := auth.NewSessionManager(store, time.Hour).Create(flow.ID, "test", nil)
	require.NoError(t, err)
	for header, want := range map[string]int{"": http.StatusUnauthorized, "Bearer " + token: http.StatusOK} {
		req := httptest.NewRequest(http.MethodPost, "http://"+ln.Addr().String()+"/api/v1/wake/check-target",
			strings.NewReader(`{"channel_uuid":"c","target_id":"i","target":"t","message_id":"1"}`))
		req.RequestURI = ""
		if header != "" {
			req.Header.Set("Authorization", header)
		}
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		resp.Body.Close()
		require.Equal(t, want, resp.StatusCode)
		require.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	}
}
