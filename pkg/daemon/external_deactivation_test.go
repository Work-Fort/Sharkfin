// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const (
	deactivateExternalPath = "/api/v1/admin/external-identities/deactivate"
	// Nothing listens there: the daemon then only knows the issuer's settings.
	liveTesterIssuer = "http://127.0.0.1:1/testers"
	aliceExternal    = `{"issuer":"` + liveTesterIssuer + `","subject":"alice"}`
)

// makeAliceExternal turns alice into a user of an additional issuer.
func (d *liveDaemon) makeAliceExternal() {
	d.t.Helper()
	dir := d.t.TempDir()
	issuers, err := auth.NewOIDCIssuers(d.t.Context(),
		auth.OIDCConfig{Issuer: "http://127.0.0.1:1/primary", ClientID: "c", CacheFile: filepath.Join(dir, "a.json")},
		auth.OIDCConfig{
			Issuer: liveTesterIssuer, ClientID: "c", CacheFile: filepath.Join(dir, "b.json"), Hosts: []string{"testers.example"},
			Namespace: &auth.Namespace{PrincipalPrefix: "tester:", GroupPrefix: "tester:"},
		})
	require.NoError(d.t, err)
	d.t.Cleanup(issuers.Close)
	d.rest.issuers = issuers
	_, err = d.store.RebindIdentity("alice", "tester:alice")
	require.NoError(d.t, err)
	n, err := d.store.MarkExternalIdentities(func(id string) bool { return id == "tester:alice" })
	require.NoError(d.t, err)
	require.Equal(d.t, 1, n)
	require.NoError(d.t, d.store.SetUserRole("alice", domain.RoleUser)) // the first identity is an admin
	require.NoError(d.t, d.store.RecordExternalSignIn(domain.ExternalSignIn{
		IdentityID: d.ids["alice"].ID, AuthID: "tester:alice", Issuer: liveTesterIssuer, Subject: "alice",
	}))
}

func TestExternalDeactivationCutsEveryConnection(t *testing.T) {
	// "again" is a call after the account was already deactivated elsewhere.
	for _, name := range []string{"first call", "again"} {
		t.Run(name, func(t *testing.T) {
			d := newLiveDaemon(t, newLiveStore(t), noSweep)
			key, _ := d.key("alice", time.Time{})
			creds := []string{d.session("alice"), key}
			var alice []*liveClient
			for _, cred := range creds {
				alice = append(alice, d.open(cred)...)
			}
			bob := d.open("cert:bob", "ws", "notifications", "wake")
			d.makeAliceExternal()
			if name == "again" {
				_, err := d.store.DeactivateExternalIdentity(domain.ExternalSignIn{AuthID: "tester:alice", Issuer: liveTesterIssuer, Subject: "alice"}, nil)
				require.NoError(t, err)
			}
			d.do("cert:root", http.MethodPost, deactivateExternalPath, aliceExternal, http.StatusOK)
			require.False(t, d.hub.Connected("alice"), "nothing is delivered from here on")
			d.say(lateBody)
			d.requireCut(alice, "too-late")
			d.requireOpen(bob)
			for _, cred := range creds {
				d.requireRefused(cred)
			}
			d.do("cert:root", http.MethodPost, deactivateExternalPath, aliceExternal, http.StatusOK)
		})
	}
}

// failingDeactivation can't tell whether the transaction was committed.
type failingDeactivation struct{ domain.Store }

func (failingDeactivation) DeactivateExternalIdentity(domain.ExternalSignIn, func(domain.Identity) error) (*domain.Identity, error) {
	return nil, errors.New("commit: connection lost")
}

func TestExternalDeactivationIsNotConfirmedWhenUncertain(t *testing.T) {
	d := newLiveDaemon(t, newLiveStore(t), noSweep)
	d.makeAliceExternal()
	d.rest.store = failingDeactivation{d.store}
	d.do("cert:root", http.MethodPost, deactivateExternalPath, aliceExternal, http.StatusInternalServerError)
	d.rest.store = d.store
	hub := d.rest.hub
	d.rest.hub = nil
	d.do("cert:root", http.MethodPost, deactivateExternalPath, aliceExternal, http.StatusInternalServerError)
	d.rest.hub = hub
	d.do("cert:root", http.MethodPost, deactivateExternalPath, aliceExternal, http.StatusOK)
}

// A /presence connection may open before its caller has a stored identity, and
// the issuer can rename the caller before that is looked up.
func TestCutFindsUnresolvedConnectionByAuthID(t *testing.T) {
	c := &liveConn{username: "old-name", authID: "tester:1"}
	none := ""
	c.identityID.Store(&none)
	require.True(t, c.belongsTo(&domain.Identity{ID: "i1", AuthID: "tester:1", Username: "new-name"}))
	require.False(t, c.belongsTo(&domain.Identity{ID: "i2", AuthID: "tester:2", Username: "other"}))
	c.authID = ""
	require.False(t, c.belongsTo(&domain.Identity{ID: "i3", Username: "other"}))
	other := "i4"
	c.identityID.Store(&other)
	require.False(t, c.belongsTo(&domain.Identity{ID: "i1", Username: "old-name"}), "the ID decides once known")
}
