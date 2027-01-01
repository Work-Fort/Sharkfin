// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	commonv1 "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"
	flowv1 "github.com/Work-Fort/Proto/gen/go/workfort/flow/v1"
	"github.com/Work-Fort/Proto/wire"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite/sqlitetest"
)

const (
	testHoldTarget = "worker:wkr_wi_1"
	testHoldSecret = "whsec_dGVzdC1zZWNyZXQtdGVzdC1zZWNyZXQ="
)

type flowCall struct {
	method, uri, body, clientCN string
}

// fakeFlow answers every request with one configured response, over mTLS.
type fakeFlow struct {
	url string
	tls *WebhookTLSConfig

	mu     sync.Mutex
	status int
	body   string
	open   string // answers GET /v1/holds/{hold_id} when set
	calls  []flowCall
}

func newFakeFlow(t *testing.T) *fakeFlow {
	t.Helper()
	f := &fakeFlow{status: http.StatusOK, body: `{"active":false}`}
	ca := newTestCA(t, "step-b")
	pool := x509.NewCertPool()
	pool.AddCert(ca.cert)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls = append(f.calls, flowCall{r.Method, r.URL.RequestURI(), string(raw), r.TLS.PeerCertificates[0].Subject.CommonName})
		if f.status == 0 {
			panic(http.ErrAbortHandler) // drop the connection
		}
		w.Header().Set("Content-Type", "application/json")
		if f.open != "" && r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/holds/") {
			_, _ = io.WriteString(w, f.open)
			return
		}
		w.WriteHeader(f.status)
		_, _ = io.WriteString(w, f.body)
	}))
	srv.TLS = &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool}
	srv.StartTLS()
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	caFile := filepath.Join(dir, "flow-ca.pem")
	require.NoError(t, os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600))
	cert, key := ca.issueClient(t, "sharkfin")
	cf, kf := writePair(t, dir, cert, key)
	f.url, f.tls = srv.URL, &WebhookTLSConfig{CertFile: cf, KeyFile: kf, CAFile: caFile}
	return f
}

func (f *fakeFlow) answer(status int, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status, f.body, f.calls = status, body, nil
}

func (f *fakeFlow) requests() []flowCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]flowCall(nil), f.calls...)
}

type holdsFixture struct {
	store   domain.Store
	srv     *Server
	handler http.Handler
	issuer  *fakeIssuer
	tokens  map[string]string
	work    int64 // the message in #work that names testHoldTarget
}

// newHoldsFixture starts a server knowing the people kaz (admin) and bob (no
// permission), and the admins robot (agent) and svc (service), each with a
// session. Everyone can read #work.
func newHoldsFixture(t *testing.T, configure func(*ServerConfig)) *holdsFixture {
	t.Helper()
	store, err := sqlitetest.OpenAt(filepath.Join(t.TempDir(), "s.db"))
	require.NoError(t, err)
	issuer := newFakeIssuer(t)
	cfg := ServerConfig{
		Addr:        "127.0.0.1:0",
		Store:       store,
		PongTimeout: 20 * time.Second,
		Bus:         domain.NewEventBus(),
		Version:     "test",
		OIDC:        &auth.OIDCConfig{Issuer: issuer.url, ClientID: "sharkfin", CacheFile: filepath.Join(t.TempDir(), "oidc-cache.json")},
	}
	configure(&cfg)
	if cfg.PassportURL != "" {
		cfg.OIDC, cfg.PassportURL = nil, issuer.url
	}
	srv, err := NewServerWithConfig(t.Context(), cfg)
	require.NoError(t, err)
	t.Cleanup(func() { _ = srv.Shutdown(t.Context()) })

	fx := &holdsFixture{store: store, srv: srv, handler: srv.httpServer.Handler, issuer: issuer, tokens: map[string]string{}}
	for _, u := range []struct{ name, kind, role string }{
		{"kaz", "user", "admin"}, {"bob", "user", "user"}, {"robot", "agent", "admin"}, {"svc", "service", "admin"},
	} {
		ident, err := store.UpsertIdentity("sub-"+u.name, u.name, u.name, u.kind, u.role)
		require.NoError(t, err)
		require.NoError(t, store.SetUserRole(u.name, u.role))
		fx.tokens[u.name] = fx.exchange(t, fx.handler, "Bearer "+issuer.token(t, u.name, u.kind, ""), nil)
		if u.name == "kaz" {
			fx.tokens["kaz-key"], _, err = auth.NewSessionManager(store, time.Hour).CreateKey(ident.ID, "oidc", nil)
			require.NoError(t, err)
		}
	}
	fx.work = fx.say(t, "work", true, testHoldTarget)
	return fx
}

// exchange trades a credential (a header or a client certificate) for a session token.
func (fx *holdsFixture) exchange(t *testing.T, handler http.Handler, authorization string, state *tls.ConnectionState) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/session", nil)
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	req.TLS = state
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var out struct {
		Token string `json:"token"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	require.True(t, strings.HasPrefix(out.Token, auth.SessionTokenPrefix))
	return out.Token
}

// say posts a message by robot that names target, in a channel only robot is in.
func (fx *holdsFixture) say(t *testing.T, channel string, public bool, target string) int64 {
	t.Helper()
	robot, err := fx.store.GetIdentityByUsername("robot")
	require.NoError(t, err)
	ch, err := fx.store.GetChannelByName(channel)
	if err != nil {
		id, err := fx.store.CreateChannel(channel, public, []string{robot.ID}, "channel")
		require.NoError(t, err)
		ch = &domain.Channel{ID: id}
	}
	metadata := `{"sender_metadata":{"model":"m"}}`
	if target != "" {
		metadata = `{"sender_metadata":{"hold_target":"` + target + `"}}`
	}
	id, _, err := fx.store.SendMessage(ch.ID, robot.ID, "working", nil, nil, &metadata)
	require.NoError(t, err)
	return id
}

// holdBody asks to hold the sender of a message. It also names a target, which must not count.
func holdBody(message int64) string {
	return fmt.Sprintf(`{"message_id":%d,"target":"%s","reason":"looping"}`, message, testHoldTarget)
}

func releaseBody(message int64, generation int) string {
	return fmt.Sprintf(`{"message_id":%d,"generation":%d}`, message, generation)
}

func holdQuery(message int64) string {
	return fmt.Sprintf("/api/v1/agent-holds?message_id=%d&target=%s", message, testHoldTarget)
}

func (fx *holdsFixture) do(user, method, target, body string) *httptest.ResponseRecorder {
	return fx.doAs("Bearer "+fx.tokens[user], method, target, body)
}

func (fx *holdsFixture) doAs(authorization, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Authorization", authorization)
	rec := httptest.NewRecorder()
	fx.handler.ServeHTTP(rec, req)
	return rec
}

// connect opens a WebSocket as user.
func (fx *holdsFixture) connect(t *testing.T, user string) *websocket.Conn {
	t.Helper()
	ts := httptest.NewServer(fx.handler)
	t.Cleanup(ts.Close)
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/ws",
		http.Header{"Authorization": {"Bearer " + fx.tokens[user]}})
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	return conn
}

// permissions returns what the capabilities request reports to user.
func (fx *holdsFixture) permissions(t *testing.T, user string) []string {
	t.Helper()
	conn := fx.connect(t, user)
	require.NoError(t, conn.WriteJSON(map[string]any{"type": "capabilities", "ref": "caps"}))
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	for {
		var env struct {
			Ref string `json:"ref"`
			D   struct {
				Permissions []string `json:"permissions"`
			} `json:"d"`
		}
		require.NoError(t, conn.ReadJSON(&env))
		if env.Ref == "caps" {
			return env.D.Permissions
		}
	}
}

func testHold(state string, generation uint32) *flowv1.Hold {
	return &flowv1.Hold{
		HoldId: "hld_1", Generation: generation, State: state, Reason: "looping", Origin: "flow",
		Target:    &flowv1.HoldTarget{Kind: "worker", Id: "wkr_wi_1"},
		UpdatedAt: timestamppb.New(time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)),
	}
}

func holdJSON(t *testing.T, m proto.Message) string {
	t.Helper()
	raw, err := wire.Marshal(m)
	require.NoError(t, err)
	return string(raw)
}

func withFlow(f *fakeFlow) func(*ServerConfig) {
	return func(c *ServerConfig) {
		c.FlowURL, c.WebhookTLS, c.FlowWebhookSecret = f.url, f.tls, testHoldSecret
	}
}

func TestAgentHoldPeopleOnly(t *testing.T) {
	flow := newFakeFlow(t)
	fx := newHoldsFixture(t, withFlow(flow))
	// Whatever the roles say: agents and services are refused.
	for _, role := range []string{"agent", "bot"} {
		require.NoError(t, fx.store.GrantPermission(role, "agent_control:hold"))
		require.NoError(t, fx.store.GrantPermission(role, "agent_control:release"))
	}
	flow.answer(http.StatusCreated, holdJSON(t, testHold("accepted", 1)))
	for _, user := range []string{"robot", "svc", "kaz-key", "bob"} {
		t.Run(user, func(t *testing.T) {
			require.Equal(t, http.StatusForbidden, fx.do(user, http.MethodPost, "/api/v1/agent-holds", holdBody(fx.work)).Code)
			require.Equal(t, http.StatusForbidden, fx.do(user, http.MethodPost, "/api/v1/agent-holds/hld_1/release", releaseBody(fx.work, 1)).Code)
			require.Equal(t, http.StatusForbidden, fx.do(user, http.MethodGet, holdQuery(fx.work), "").Code)
			for _, p := range fx.permissions(t, user) {
				require.NotContains(t, p, "agent_control:")
			}
		})
	}
	require.Empty(t, flow.requests(), "refused requests never reach Flow")

	perms := fx.permissions(t, "kaz")
	require.Contains(t, perms, "agent_control:hold")
	require.Contains(t, perms, "agent_control:release")
}

func TestAgentHoldPermissionsAreSeparate(t *testing.T) {
	flow := newFakeFlow(t)
	fx := newHoldsFixture(t, withFlow(flow))
	require.NoError(t, fx.store.GrantPermission("user", "agent_control:release"))
	flow.open = holdJSON(t, testHold("holding", 1))
	flow.answer(http.StatusOK, holdJSON(t, testHold("released", 1)))
	require.Equal(t, http.StatusForbidden, fx.do("bob", http.MethodPost, "/api/v1/agent-holds", holdBody(fx.work)).Code)
	require.Equal(t, http.StatusOK, fx.do("bob", http.MethodPost, "/api/v1/agent-holds/hld_1/release", releaseBody(fx.work, 1)).Code)
}

func TestAgentHoldDelegatesToFlow(t *testing.T) {
	flow := newFakeFlow(t)
	fx := newHoldsFixture(t, withFlow(flow))

	// 201 is a new hold, 200 the one that was already open.
	for _, status := range []int{http.StatusCreated, http.StatusOK} {
		flow.answer(status, holdJSON(t, testHold("accepted", 3)))
		rec := fx.do("kaz", http.MethodPost, "/api/v1/agent-holds", fmt.Sprintf(`{"message_id":%d,"reason":" looping "}`, fx.work))
		require.Equal(t, status, rec.Code, rec.Body.String())
		var got flowv1.Hold
		require.NoError(t, wire.Unmarshal(rec.Body.Bytes(), &got))
		require.Equal(t, uint32(3), got.GetGeneration())

		calls := flow.requests()
		require.Len(t, calls, 1)
		require.Equal(t, "POST /v1/delegated/holds", calls[0].method+" "+calls[0].uri)
		require.Equal(t, "sharkfin", calls[0].clientCN, "uses Sharkfin's own mTLS identity")
		var req flowv1.CreateDelegatedHoldRequest
		require.NoError(t, wire.Unmarshal([]byte(calls[0].body), &req))
		require.Equal(t, "worker", req.GetTargetKind())
		require.Equal(t, "wkr_wi_1", req.GetTargetId())
		require.Equal(t, "looping", req.GetReason())
		require.Equal(t, fx.issuer.url, req.GetActor().GetActorIssuer())
		require.Equal(t, "sub-kaz", req.GetActor().GetActorSubject())
	}

	flow.open = holdJSON(t, testHold("holding", 3))
	flow.answer(http.StatusOK, holdJSON(t, testHold("released", 3)))
	rec := fx.do("kaz", http.MethodPost, "/api/v1/agent-holds/hld_1/release", releaseBody(fx.work, 3))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	calls := flow.requests()
	require.Len(t, calls, 2)
	require.Equal(t, "GET /v1/holds/hld_1", calls[0].method+" "+calls[0].uri, "checks what the hold is on first")
	require.Equal(t, "POST /v1/delegated/holds/hld_1/release", calls[1].method+" "+calls[1].uri)
	var rel flowv1.ReleaseDelegatedHoldRequest
	require.NoError(t, wire.Unmarshal([]byte(calls[1].body), &rel))
	require.Equal(t, uint32(3), rel.GetGeneration())
	require.Equal(t, "hld_1", rel.GetHoldId())
	require.Equal(t, fx.issuer.url, rel.GetActor().GetActorIssuer())
	require.Equal(t, "sub-kaz", rel.GetActor().GetActorSubject())

	flow.answer(http.StatusOK, `{"active":false}`)
	rec = fx.do("kaz", http.MethodGet, holdQuery(fx.work), "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.JSONEq(t, `{"active":false}`, rec.Body.String())
	require.Equal(t, "/v1/holds?active=true&target=worker%3Awkr_wi_1", flow.requests()[0].uri)
}

func TestAgentHoldReleaseConflictReturnsCurrentHold(t *testing.T) {
	flow := newFakeFlow(t)
	fx := newHoldsFixture(t, withFlow(flow))
	flow.open = holdJSON(t, testHold("holding", 4))
	flow.answer(http.StatusConflict, holdJSON(t, &flowv1.HoldConflict{Code: "stale_generation", Hold: testHold("holding", 4)}))
	rec := fx.do("kaz", http.MethodPost, "/api/v1/agent-holds/hld_1/release", releaseBody(fx.work, 3))
	require.Equal(t, http.StatusConflict, rec.Code)
	var got flowv1.HoldConflict
	require.NoError(t, wire.Unmarshal(rec.Body.Bytes(), &got))
	require.Equal(t, "stale_generation", got.GetCode())
	require.Equal(t, uint32(4), got.GetHold().GetGeneration())
	require.Len(t, flow.requests(), 2, "the newer hold is not released")
}

// The answer to a release must be about the hold and generation it named.
func TestAgentHoldReleaseChecksTheAnswer(t *testing.T) {
	flow := newFakeFlow(t)
	fx := newHoldsFixture(t, withFlow(flow))
	flow.open = holdJSON(t, testHold("holding", 3))
	other := testHold("released", 3)
	other.HoldId = "hld_2"
	for name, answer := range map[string]*flowv1.Hold{"other hold": other, "other generation": testHold("released", 4)} {
		t.Run(name, func(t *testing.T) {
			flow.answer(http.StatusOK, holdJSON(t, answer))
			rec := fx.do("kaz", http.MethodPost, "/api/v1/agent-holds/hld_1/release", releaseBody(fx.work, 3))
			require.Equal(t, http.StatusBadGateway, rec.Code, rec.Body.String())
			require.Len(t, flow.requests(), 2, "one attempt only")
		})
	}
}

// A Flow without the delegated routes must not get the request on the old ones.
func TestAgentHoldHasNoFallbackForAnOlderFlow(t *testing.T) {
	flow := newFakeFlow(t)
	fx := newHoldsFixture(t, withFlow(flow))
	flow.open = holdJSON(t, testHold("holding", 1))
	for _, status := range []int{http.StatusNotFound, http.StatusMethodNotAllowed} {
		for _, call := range []struct{ path, body, want string }{
			{"/api/v1/agent-holds", holdBody(fx.work), "/v1/delegated/holds"},
			{"/api/v1/agent-holds/hld_1/release", releaseBody(fx.work, 1), "/v1/delegated/holds/hld_1/release"},
		} {
			t.Run(fmt.Sprint(status, call.want), func(t *testing.T) {
				flow.answer(status, "404 page not found\n")
				rec := fx.do("kaz", http.MethodPost, call.path, call.body)
				require.Equal(t, http.StatusBadGateway, rec.Code, rec.Body.String())
				require.Contains(t, rec.Body.String(), "may need an update")
				var posts []string
				for _, c := range flow.requests() {
					if c.method != http.MethodGet {
						posts = append(posts, c.uri)
					}
				}
				require.Equal(t, []string{call.want}, posts)
			})
		}
	}
}

// A 200 is a hold somebody else may have made: it is shown as it is.
func TestAgentHoldKeepsWhoMadeAnOpenHold(t *testing.T) {
	flow := newFakeFlow(t)
	fx := newHoldsFixture(t, withFlow(flow))
	for name, issuer := range map[string]*string{"with an issuer": proto.String("https://login.example.org/"), "legacy, without one": nil} {
		t.Run(name, func(t *testing.T) {
			open := testHold("holding", 2)
			open.Reason = "their reason"
			open.Actor = &commonv1.ActorRef{Id: "usr-2", Username: "someone", Kind: "user", Subject: "sub-kaz", Issuer: issuer}
			open.Delegate = &commonv1.ActorRef{Id: "svc-other", Username: "other-service", Kind: "service"}
			flow.answer(http.StatusOK, holdJSON(t, open))
			rec := fx.do("kaz", http.MethodPost, "/api/v1/agent-holds", holdBody(fx.work))
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.JSONEq(t, holdJSON(t, open), rec.Body.String())
		})
	}
}

func TestAgentHoldErrorsAreShownNotRetried(t *testing.T) {
	flow := newFakeFlow(t)
	fx := newHoldsFixture(t, withFlow(flow))
	for _, tc := range []struct {
		name         string
		status       int
		body         string
		want         int
		wantContains string
	}{
		{"connection dropped", 0, "", http.StatusBadGateway, "Workflows could not be reached or did not answer."},
		{"server error", 500, `{"detail":"hold request failed"}`, http.StatusBadGateway, "hold request failed"},
		{"cannot check yet", 503, `{"detail":"try again"}`, http.StatusBadGateway, "try again"},
		{"Sharkfin not trusted", 401, `{}`, http.StatusBadGateway, "Workflows refused the request."},
		{"person refused", 403, `{"detail":"forbidden"}`, http.StatusForbidden, "Workflows refused the request: forbidden"},
		{"unknown target", 404, `{"detail":"no such target"}`, http.StatusNotFound, "no such target"},
		{"older service", 405, "", http.StatusBadGateway, "Workflows does not support this request; it may need an update."},
		{"not a hold", 201, `<html>`, http.StatusBadGateway, "Workflows sent an answer Chat does not understand."},
		{"empty hold", 201, `{}`, http.StatusBadGateway, "Workflows sent an answer Chat does not understand."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, call := range []struct{ path, body string }{
				{"/api/v1/agent-holds", holdBody(fx.work)},
				{"/api/v1/agent-holds/hld_1/release", releaseBody(fx.work, 1)},
			} {
				flow.answer(tc.status, tc.body)
				rec := fx.do("kaz", http.MethodPost, call.path, call.body)
				require.Equal(t, tc.want, rec.Code, rec.Body.String())
				require.Contains(t, rec.Body.String(), tc.wantContains)
				require.NotContains(t, rec.Body.String(), strings.TrimPrefix(flow.url, "https://"), "no internal addresses")
				require.Len(t, flow.requests(), 1, "one attempt only")
			}
		})
	}
}

func TestAgentHoldRejectsBadRequests(t *testing.T) {
	flow := newFakeFlow(t)
	fx := newHoldsFixture(t, withFlow(flow))
	flow.answer(http.StatusCreated, holdJSON(t, testHold("accepted", 1)))
	for name, body := range map[string]string{
		"no message":     `{"target":"worker:wkr_wi_1","reason":"x"}`,
		"reason too big": fmt.Sprintf(`{"message_id":%d,"reason":"%s"}`, fx.work, strings.Repeat("x", 501)),
		"not JSON":       `{`,
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, http.StatusBadRequest, fx.do("kaz", http.MethodPost, "/api/v1/agent-holds", body).Code)
		})
	}
	require.Equal(t, http.StatusBadRequest, fx.do("kaz", http.MethodPost, "/api/v1/agent-holds/hld_1/release", fmt.Sprintf(`{"message_id":%d}`, fx.work)).Code)
	require.Equal(t, http.StatusBadRequest, fx.do("kaz", http.MethodPost, "/api/v1/agent-holds/a%2Fb/release", releaseBody(fx.work, 1)).Code)
	require.Equal(t, http.StatusBadRequest, fx.do("kaz", http.MethodGet, "/api/v1/agent-holds?target=worker:wkr_wi_1", "").Code)
	require.Empty(t, flow.requests())
}

func TestAgentHoldOffWithoutFlow(t *testing.T) {
	fx := newHoldsFixture(t, func(*ServerConfig) {})
	require.Equal(t, http.StatusNotFound, fx.do("kaz", http.MethodPost, "/api/v1/agent-holds", holdBody(fx.work)).Code)
	require.Equal(t, http.StatusNotFound, fx.do("kaz", http.MethodPost, "/api/v1/webhooks/flow", `{}`).Code)
	for _, p := range fx.permissions(t, "kaz") {
		require.NotContains(t, p, "agent_control:", "no buttons")
	}
}

func TestFlowSettingsAreChecked(t *testing.T) {
	for name, tc := range map[string]struct{ url, secret string }{
		"plain HTTP":             {"http://flow.example.com", ""},
		"HTTPS without a cert":   {"https://flow.example.com", ""},
		"not a URL":              {"flow", ""},
		"secret not base64":      {"", "whsec_***"},
		"secret far too short":   {"", "whsec_YWJj"},
		"loopback is not a CIDR": {"http://127.0.0.1.example.com", ""},
	} {
		t.Run(name, func(t *testing.T) {
			store, err := sqlitetest.Open(t)
			require.NoError(t, err)
			defer store.Close()
			_, err = NewServerWithConfig(t.Context(), ServerConfig{
				Addr: "127.0.0.1:0", Store: store, PongTimeout: time.Second, Version: "test",
				OIDC:    &auth.OIDCConfig{Issuer: "https://issuer.example.com", ClientID: "test", CacheFile: filepath.Join(t.TempDir(), "c.json")},
				FlowURL: tc.url, FlowWebhookSecret: tc.secret,
			})
			require.Error(t, err)
			require.Contains(t, err.Error(), "Flow")
			if tc.secret != "" {
				require.NotContains(t, err.Error(), tc.secret)
			}
		})
	}
}

// flowEvent signs a hold event the way Flow does.
func flowEvent(t *testing.T, id string, at time.Time, hold *flowv1.Hold) *http.Request {
	t.Helper()
	body, err := wire.MarshalStandardWebhook("hold."+hold.GetState(), at, &flowv1.HoldEvent{Hold: hold, Timestamp: timestamppb.New(at)})
	require.NoError(t, err)
	return signedFlowRequest(t, id, at, string(body))
}

func signedFlowRequest(t *testing.T, id string, at time.Time, body string) *http.Request {
	t.Helper()
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(testHoldSecret, "whsec_"))
	require.NoError(t, err)
	ts := strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, key)
	fmt.Fprintf(mac, "%s.%s.%s", id, ts, body)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/flow", strings.NewReader(body))
	req.Header.Set("webhook-id", id)
	req.Header.Set("webhook-timestamp", ts)
	req.Header.Set("webhook-signature", "v1,AAAA v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	return req
}

func TestFlowWebhookVerifiesSignature(t *testing.T) {
	fx := newHoldsFixture(t, withFlow(newFakeFlow(t)))
	send := func(req *http.Request) int {
		rec := httptest.NewRecorder()
		fx.handler.ServeHTTP(rec, req)
		return rec.Code
	}
	now := time.Now()
	require.Equal(t, http.StatusNoContent, send(flowEvent(t, "msg_ok", now, testHold("holding", 1))))

	for name, change := range map[string]func(*http.Request){
		"no signature": func(r *http.Request) { r.Header.Del("webhook-signature") },
		"no ID":        func(r *http.Request) { r.Header.Del("webhook-id") },
		"other ID":     func(r *http.Request) { r.Header.Set("webhook-id", "msg_other") },
		"other body":   func(r *http.Request) { r.Body = io.NopCloser(strings.NewReader(`{}`)) },
		"other version": func(r *http.Request) {
			r.Header.Set("webhook-signature", strings.ReplaceAll(r.Header.Get("webhook-signature"), "v1,", "v2,"))
		},
		"bad timestamp":   func(r *http.Request) { r.Header.Set("webhook-timestamp", "soon") },
		"other timestamp": func(r *http.Request) { r.Header.Set("webhook-timestamp", strconv.FormatInt(now.Unix()+1, 10)) },
	} {
		t.Run(name, func(t *testing.T) {
			req := flowEvent(t, "msg_bad", now, testHold("holding", 1))
			change(req)
			require.Equal(t, http.StatusUnauthorized, send(req))
		})
	}
	for _, skew := range []time.Duration{-6 * time.Minute, 6 * time.Minute} {
		require.Equal(t, http.StatusUnauthorized, send(flowEvent(t, "msg_old", now.Add(skew), testHold("holding", 1))), "replay window")
	}
	require.Equal(t, http.StatusBadRequest, send(signedFlowRequest(t, "msg_junk", now, `{"type":"hold.holding"}`)))
	require.Equal(t, http.StatusBadRequest, send(signedFlowRequest(t, "msg_empty", now,
		`{"type":"hold.holding","timestamp":"2026-12-23T09:00:00Z","data":{}}`)))
	// An event type Sharkfin doesn't use is accepted, so Flow doesn't retry it.
	require.Equal(t, http.StatusNoContent, send(signedFlowRequest(t, "msg_other", now,
		`{"type":"schedule.fired","timestamp":"2026-12-23T09:00:00Z","data":{"x":1}}`)))
}

func TestFlowWebhookReachesPermittedPeopleOnce(t *testing.T) {
	fx := newHoldsFixture(t, withFlow(newFakeFlow(t)))
	kaz, bob, robot := fx.connect(t, "kaz"), fx.connect(t, "bob"), fx.connect(t, "robot")
	require.Eventually(t, func() bool { return fx.srv.hub.ClientCount() == 3 }, 5*time.Second, 10*time.Millisecond)

	send := func(id, state string) {
		rec := httptest.NewRecorder()
		fx.handler.ServeHTTP(rec, flowEvent(t, id, time.Now(), testHold(state, 2)))
		require.Equal(t, http.StatusNoContent, rec.Code)
	}
	send("msg_1", "paused_unconfirmed")
	send("msg_1", "paused_unconfirmed") // Flow retried it with the same ID
	send("msg_2", "released")

	require.Equal(t, []string{"paused_unconfirmed", "released"}, holdStates(t, kaz))
	require.Empty(t, holdStates(t, bob))
	require.Empty(t, holdStates(t, robot))
}

// holdStates returns the states of the holds a connection got before the reply
// to its version request.
func holdStates(t *testing.T, conn *websocket.Conn) []string {
	t.Helper()
	require.NoError(t, conn.WriteJSON(map[string]any{"type": "version", "ref": "end"}))
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	var out []string
	for {
		var env struct {
			Type string          `json:"type"`
			Ref  string          `json:"ref"`
			D    json.RawMessage `json:"d"`
		}
		require.NoError(t, conn.ReadJSON(&env))
		if env.Ref == "end" {
			return out
		}
		if env.Type == "hold.changed" {
			var h flowv1.Hold
			require.NoError(t, wire.Unmarshal(env.D, &h))
			out = append(out, h.GetState())
		}
	}
}

// kaz may hold and release agents, but only hears of holds on agents that
// posted where kaz can read.
func TestFlowWebhookNeedsAReadableChannel(t *testing.T) {
	fx := newHoldsFixture(t, withFlow(newFakeFlow(t)))
	makeOperator(t, fx.store, "kaz") // an admin reads every private channel
	fx.say(t, "secret", false, "worker:wkr_secret")
	fx.say(t, "secret", false, testHoldTarget) // also posted in #work
	fx.say(t, "joined", false, "agent:wkr_joined")
	kaz, err := fx.store.GetIdentityByUsername("kaz")
	require.NoError(t, err)
	joined, err := fx.store.GetChannelByName("joined")
	require.NoError(t, err)
	require.NoError(t, fx.store.AddChannelMember(joined.ID, kaz.ID))
	robot, err := fx.store.GetIdentityByUsername("robot")
	require.NoError(t, err)
	bob, err := fx.store.GetIdentityByUsername("bob")
	require.NoError(t, err)
	dm, err := fx.store.CreateChannel("dm-robot-bob", false, []string{robot.ID, bob.ID}, "dm")
	require.NoError(t, err)
	metadata := `{"sender_metadata":{"hold_target":"worker:wkr_dm"}}`
	_, _, err = fx.store.SendMessage(dm, robot.ID, "working", nil, nil, &metadata)
	require.NoError(t, err)

	conn := fx.connect(t, "kaz")
	require.Eventually(t, func() bool { return fx.srv.hub.ClientCount() == 1 }, 5*time.Second, 10*time.Millisecond)
	for name, tc := range map[string]struct {
		kind, id string
		want     []string
	}{
		"private channel":            {"worker", "wkr_secret", nil},
		"someone else's DM":          {"worker", "wkr_dm", nil},
		"never posted":               {"worker", "wkr_unknown", nil},
		"same ID, other kind":        {"worker", "wkr_joined", nil},
		"public channel":             {"worker", "wkr_wi_1", []string{"holding"}},
		"private channel, as member": {"agent", "wkr_joined", []string{"holding"}},
	} {
		t.Run(name, func(t *testing.T) {
			hold := testHold("holding", 1)
			hold.Target.Kind, hold.Target.Id = tc.kind, tc.id
			rec := httptest.NewRecorder()
			fx.handler.ServeHTTP(rec, flowEvent(t, "msg_"+tc.kind+tc.id, time.Now(), hold))
			require.Equal(t, http.StatusNoContent, rec.Code)
			require.Equal(t, tc.want, holdStates(t, conn))
		})
	}
}
