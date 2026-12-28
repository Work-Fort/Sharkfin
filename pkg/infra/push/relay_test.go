// SPDX-License-Identifier: Apache-2.0
package push

import (
	"crypto"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// dpopFixture is contract-tests/dpop_ed25519.json of Work-Fort/Proto, which the
// relay is tested with too.
type dpopFixture struct {
	Keys []struct {
		ID      string `json:"id"`
		Private struct {
			D string `json:"d"`
			X string `json:"x"`
		} `json:"private_key_jwk"`
		JKT string `json:"jkt"`
	} `json:"keys"`
	Registration struct {
		WakeToken string `json:"wake_token"`
		ATH       string `json:"ath"`
		BoundKey  string `json:"bound_key"`
	} `json:"registration"`
	Relay struct {
		Method string `json:"method"`
		URL    string `json:"url"`
		MaxAge int64  `json:"max_age_seconds"`
		Skew   int64  `json:"max_future_skew_seconds"`
	} `json:"relay"`
	Cases []struct {
		ID    string `json:"id"`
		Steps []struct {
			Now           int64  `json:"now"`
			Authorization string `json:"authorization"`
			ProofHeader   string `json:"proof_header"`
			ProofPayload  string `json:"proof_payload"`
			DPoP          string `json:"dpop"`
			Expect        struct {
				Status int `json:"http_status"`
			} `json:"expect"`
		} `json:"steps"`
	} `json:"cases"`
}

func loadFixture(t *testing.T) (f dpopFixture, keys map[string]domain.PushSenderKey) {
	t.Helper()
	raw, err := os.ReadFile("testdata/dpop_ed25519.json")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &f))
	keys = map[string]domain.PushSenderKey{}
	for _, k := range f.Keys {
		keys[k.ID] = domain.PushSenderKey{ID: k.JKT, Seed: domain.Secret(k.Private.D)}
	}
	return f, keys
}

// verifier checks proofs as the relay does.
type verifier struct {
	f    dpopFixture
	jkt  string
	url  string
	seen map[string]bool
}

func (v *verifier) check(authorization, proof string, now int64) error {
	token, ok := strings.CutPrefix(authorization, "DPoP ")
	if !ok || token != v.f.Registration.WakeToken {
		return errors.New("authorization")
	}
	tok, err := jwt.ParseSigned(proof, []jose.SignatureAlgorithm{jose.EdDSA})
	if err != nil {
		return err
	}
	h := tok.Headers[0]
	if h.ExtraHeaders[jose.HeaderType] != "dpop+jwt" || h.JSONWebKey == nil || !h.JSONWebKey.IsPublic() {
		return errors.New("header")
	}
	jkt, err := h.JSONWebKey.Thumbprint(crypto.SHA256)
	if err != nil || base64.RawURLEncoding.EncodeToString(jkt) != v.jkt {
		return errors.New("another key")
	}
	var c proofClaims
	if err := tok.Claims(h.JSONWebKey, &c); err != nil {
		return err
	}
	ath := sha256.Sum256([]byte(token))
	switch {
	case c.JTI == "" || v.seen[c.JTI]:
		return errors.New("jti")
	case c.HTM != v.f.Relay.Method, c.HTU != v.url:
		return errors.New("htm or htu")
	case c.ATH != base64.RawURLEncoding.EncodeToString(ath[:]):
		return errors.New("ath")
	case c.IAT == nil, int64(*c.IAT) < now-v.f.Relay.MaxAge, int64(*c.IAT) > now+v.f.Relay.Skew:
		return errors.New("iat")
	}
	v.seen[c.JTI] = true
	return nil
}

// The verifier that the tests below use agrees with every case of the fixture.
func TestFixtureCases(t *testing.T) {
	f, keys := loadFixture(t)
	require.NotEmpty(t, f.Cases)
	for _, c := range f.Cases {
		t.Run(c.ID, func(t *testing.T) {
			v := &verifier{f: f, jkt: keys[f.Registration.BoundKey].ID, url: f.Relay.URL, seen: map[string]bool{}}
			for i, s := range c.Steps {
				err := v.check(s.Authorization, s.DPoP, s.Now)
				if s.Expect.Status < 300 {
					require.NoError(t, err, "step %d", i)
				} else {
					require.Error(t, err, "step %d", i)
				}
			}
		})
	}
}

// Our proof of the fixture's request is the fixture's, but for jti and the
// order of the members.
func TestProofMatchesFixture(t *testing.T) {
	f, keys := loadFixture(t)
	step := f.Cases[0].Steps[0]
	require.Equal(t, "valid", f.Cases[0].ID)
	key := keys[f.Registration.BoundKey]
	proof, err := newProof(key, f.Relay.Method, f.Relay.URL, f.Registration.WakeToken, time.Unix(step.Now, 0))
	require.NoError(t, err)

	parts := strings.Split(proof, ".")
	require.Len(t, parts, 3)
	header, err := base64.RawURLEncoding.DecodeString(parts[0])
	require.NoError(t, err)
	require.JSONEq(t, step.ProofHeader, string(header), "no kid, no private member")
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, err)
	var got, want map[string]any
	require.NoError(t, json.Unmarshal(payload, &got))
	require.NoError(t, json.Unmarshal([]byte(step.ProofPayload), &want))
	require.NotEmpty(t, got["jti"])
	got["jti"] = want["jti"]
	require.Equal(t, want, got)

	v := &verifier{f: f, jkt: key.ID, url: f.Relay.URL, seen: map[string]bool{}}
	require.NoError(t, v.check("DPoP "+f.Registration.WakeToken, proof, step.Now))

	// The key signs the fixture's own text to the same bytes.
	private, err := key.Private()
	require.NoError(t, err)
	i := strings.LastIndex(step.DPoP, ".")
	require.Equal(t, step.DPoP[i+1:], base64.RawURLEncoding.EncodeToString(ed25519.Sign(private, []byte(step.DPoP[:i]))))
}

// The key ID that clients bind is the RFC 7638 thumbprint.
func TestSenderKeyThumbprint(t *testing.T) {
	key, err := domain.NewPushSenderKey()
	require.NoError(t, err)
	private, err := key.Private()
	require.NoError(t, err)
	want, err := (&jose.JSONWebKey{Key: private.Public()}).Thumbprint(crypto.SHA256)
	require.NoError(t, err)
	require.Equal(t, base64.RawURLEncoding.EncodeToString(want), key.ID)
}

// fakeRelay answers with status and headers, and records what it got.
type fakeRelay struct {
	*httptest.Server
	mu      sync.Mutex
	status  int
	header  map[string]string
	reqs    []*http.Request
	bodies  []string
	onProof func(*http.Request) error
}

func newFakeRelay(t *testing.T) *fakeRelay {
	r := &fakeRelay{status: http.StatusAccepted}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		b, _ := io.ReadAll(req.Body)
		r.reqs, r.bodies = append(r.reqs, req), append(r.bodies, string(b))
		if r.onProof != nil {
			if err := r.onProof(req); err != nil {
				t.Errorf("proof refused: %v", err)
			}
		}
		for k, v := range r.header {
			w.Header().Set(k, v)
		}
		w.WriteHeader(r.status)
	}))
	t.Cleanup(r.Close)
	return r
}

func TestRelayWake(t *testing.T) {
	f, keys := loadFixture(t)
	key := keys["fort"]
	srv := newFakeRelay(t)
	relay, err := NewRelay(srv.URL+"/", func() (domain.PushSenderKey, error) { return key, nil })
	require.NoError(t, err)
	require.Equal(t, srv.URL, relay.Origin())
	v := &verifier{f: f, jkt: key.ID, url: srv.URL + "/v1/wake", seen: map[string]bool{}}
	srv.onProof = func(r *http.Request) error {
		return v.check(r.Header.Get("Authorization"), r.Header.Get("DPoP"), time.Now().Unix())
	}

	expires := time.Now().Add(time.Hour)
	reg := domain.PushRegistration{
		IdentityID: "secret-identity", ID: "reg-secret-route", Generation: 1, Transport: domain.PushTransportRelay,
		Target: domain.Secret(f.Registration.WakeToken), DeviceLabel: "Secret Phone", ExpiresAt: &expires,
	}
	// A retry: the verifier would refuse a proof that it had before.
	for range 2 {
		require.NoError(t, relay.Wake(t.Context(), reg, domain.PushWake{High: true, IdempotencyKey: "wake-1"}))
	}
	require.NoError(t, relay.Wake(t.Context(), reg, domain.PushWake{IdempotencyKey: "wake-2"}))

	require.Len(t, srv.reqs, 3)
	require.JSONEq(t, `{"urgency":"WAKE_URGENCY_HIGH"}`, srv.bodies[0])
	require.JSONEq(t, `{"urgency":"WAKE_URGENCY_NORMAL"}`, srv.bodies[2])
	for i, r := range srv.reqs {
		require.Equal(t, "POST /v1/wake", r.Method+" "+r.URL.String())
		require.Equal(t, []string{"DPoP " + f.Registration.WakeToken}, r.Header.Values("Authorization"))
		require.Len(t, r.Header.Values("DPoP"), 1)
		all := srv.bodies[i]
		for name, values := range r.Header {
			if name != "Authorization" {
				all += name + strings.Join(values, " ")
			}
		}
		for _, secret := range []string{f.Registration.WakeToken, reg.ID, reg.IdentityID, reg.DeviceLabel, "Bearer"} {
			require.NotContains(t, all, secret)
		}
	}
	require.Equal(t, "wake-1", srv.reqs[0].Header.Get("Idempotency-Key"))
	require.Equal(t, "wake-1", srv.reqs[1].Header.Get("Idempotency-Key"))
	require.NotEqual(t, srv.reqs[0].Header.Get("DPoP"), srv.reqs[1].Header.Get("DPoP"))

	// A rotated key is used at once.
	key = keys["other-fort"]
	v.jkt = key.ID
	require.NoError(t, relay.Wake(t.Context(), reg, domain.PushWake{IdempotencyKey: "wake-3"}))
}

func TestRelayAnswers(t *testing.T) {
	_, keys := loadFixture(t)
	srv := newFakeRelay(t)
	relay, err := NewRelay(srv.URL, func() (domain.PushSenderKey, error) { return keys["fort"], nil })
	require.NoError(t, err)
	special := []error{domain.ErrPushGone, domain.ErrPushGrantRefused, domain.ErrPushRejected}
	for _, c := range []struct {
		name   string
		status int
		header map[string]string
		want   error // nil: temporary
		after  time.Duration
	}{
		{name: "gone", status: 410, want: domain.ErrPushGone},
		{name: "token refused", status: 401, header: map[string]string{"WWW-Authenticate": `DPoP realm="x", error="invalid_token"`}, want: domain.ErrPushGrantRefused},
		{name: "proof refused", status: 401, header: map[string]string{"WWW-Authenticate": `DPoP error="invalid_dpop_proof", error_description="not error=\"invalid_token\""`}},
		{name: "another scheme", status: 401, header: map[string]string{"WWW-Authenticate": `Bearer error="invalid_token"`}},
		{name: "no challenge", status: 401},
		{name: "not found", status: 404, want: domain.ErrPushRejected},
		{name: "bad request", status: 400, want: domain.ErrPushRejected},
		{name: "redirect", status: 307, header: map[string]string{"Location": srv.URL + "/elsewhere"}, want: domain.ErrPushRejected},
		{name: "rate limited", status: 429, header: map[string]string{"Retry-After": "30"}, after: 30 * time.Second},
		{name: "rate limited for ages", status: 429, header: map[string]string{"Retry-After": "99999999999"}, after: maxRetryAfter},
		{name: "rate limited, no time", status: 429},
		{name: "server error", status: 500},
		{name: "unavailable", status: 503, header: map[string]string{"Retry-After": "5"}, after: 5 * time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv.status, srv.header, srv.reqs = c.status, c.header, nil
			err := relay.Wake(t.Context(), domain.PushRegistration{ID: "r", Target: "wake-token"}, domain.PushWake{IdempotencyKey: "k"})
			require.Error(t, err)
			require.Len(t, srv.reqs, 1)
			for _, s := range special {
				require.Equal(t, c.want == s, errors.Is(err, s), "%v", err)
			}
			var later *domain.PushRetryLaterError
			require.Equal(t, c.after > 0, errors.As(err, &later))
			if c.after > 0 {
				require.Equal(t, c.after, later.After)
			}
			require.NotContains(t, err.Error(), "wake-token")
		})
	}
	now := time.Now()
	require.InDelta(t, 90, retryAfter(now.Add(90*time.Second).UTC().Format(http.TimeFormat), now).Seconds(), 1)
	require.Zero(t, retryAfter(now.Add(-time.Hour).UTC().Format(http.TimeFormat), now))

	srv.Close()
	err = relay.Wake(t.Context(), domain.PushRegistration{ID: "r", Target: "wake-token"}, domain.PushWake{IdempotencyKey: "k"})
	require.Error(t, err)
	for _, s := range special {
		require.NotErrorIs(t, err, s)
	}
}

func TestRelayOrigin(t *testing.T) {
	for raw, want := range map[string]string{
		"https://push.example.com":       "https://push.example.com",
		"https://Push.Example.com:8443/": "https://push.example.com:8443",
		"http://127.0.0.1:8787":          "http://127.0.0.1:8787",
		"http://localhost:8787":          "http://localhost:8787",
		"http://push.example.com":        "",
		"https://push.example.com/base":  "",
		"https://u:p@push.example.com":   "",
		"https://push.example.com?a=b":   "",
		"push.example.com":               "",
		"":                               "",
	} {
		r, err := NewRelay(raw, nil)
		if want == "" {
			require.Error(t, err, raw)
			continue
		}
		require.NoError(t, err, raw)
		require.Equal(t, want, r.Origin())
	}
}
