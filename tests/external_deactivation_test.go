// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/cmd/admin"
	"github.com/Work-Fort/sharkfin/pkg/auth"
	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

const deactivateExternalPath = "/api/v1/admin/external-identities/deactivate"

func TestDeactivateExternalIdentity(t *testing.T) {
	forEachDSN(t, func(t *testing.T, dsn string) {
		var guests *testIdP
		s := startTwoIssuerServer(t, dsn, "", func(t *testing.T, store domain.Store, cfg *pkgdaemon.ServerConfig) {
			guests = startTestIdP(t, "guest-client", claimsOf("sub-same", "gus"))
			cfg.ExtraOIDC[0].Namespace.UsernamePrefix = ""
			cfg.ExtraOIDC = append(cfg.ExtraOIDC, auth.OIDCConfig{
				Issuer: guests.URL, ClientID: guests.client, Hosts: []string{"guests.example"},
				CacheFile: filepath.Join(t.TempDir(), "guests.json"),
				Namespace: &auth.Namespace{PrincipalPrefix: "guest:", GroupPrefix: "guest:"},
			})
			cfg.BootstrapSuperAdmins = auth.ParseBootstrapSuperAdmins("sub:sub-root,sub:tester:sub-boot")
		})
		root := s.as(s.internal.sign(claimsOf("sub-root", "root")))
		s.session(http.MethodGet, root.token, http.StatusOK)
		body := func(issuer, subject string) string {
			raw, err := json.Marshal(map[string]string{"issuer": issuer, "subject": subject})
			require.NoError(t, err)
			return string(raw)
		}
		call := func(c credential, body string, want int) string {
			t.Helper()
			code, out, err := c.do(http.MethodPost, deactivateExternalPath, body)
			require.NoError(t, err)
			require.Equal(t, want, code, "%s: %s", body, out)
			return out
		}
		signIn := func(idp *testIdP, sub, name string) (string, *domain.Identity) {
			t.Helper()
			token := s.session(http.MethodPost, idp.sign(claimsOf(sub, name)), http.StatusCreated).Token
			return token, s.identityOf(token)
		}
		active := func(id string) bool {
			t.Helper()
			ident, err := s.store.GetIdentityByID(id)
			require.NoError(t, err)
			return !ident.IsDeactivated()
		}

		// The same subject at both additional issuers and the primary one.
		kevinToken, kevin := signIn(s.testers, "sub-same", "kevin")
		gusToken, gus := signIn(guests, "sub-same", "gus")
		_, nia := signIn(s.internal, "sub-same", "nia")
		require.Equal(t, "tester:sub-same", kevin.AuthID)
		require.Equal(t, "guest:sub-same", gus.AuthID)

		testers := s.testers.URL
		for _, tc := range []struct {
			body string
			want int
		}{
			{body(testers+"/", "sub-same"), http.StatusBadRequest},
			{body(" "+testers, "sub-same"), http.StatusBadRequest},
			{body(strings.Replace(testers, "http", "HTTP", 1), "sub-same"), http.StatusBadRequest},
			{body("https://unknown.example", "sub-same"), http.StatusBadRequest},
			{body("", "sub-same"), http.StatusBadRequest},
			{body(testers, ""), http.StatusBadRequest},
			{body(testers, "sub-same\n"), http.StatusBadRequest},
			{body(testers, "sub\u0000same"), http.StatusBadRequest},
			{body(testers, "sub\u0085same"), http.StatusBadRequest},
			{`{"issuer":"` + testers + `","subject":"\ud800"}`, http.StatusBadRequest},
			{`{"issuer":"` + testers + `","subject":"` + "\xff" + `"}`, http.StatusBadRequest},
			{`{"issuer":"` + testers + `","subject":"sub-same","username":"kevin"}`, http.StatusBadRequest},
			{`{"username":"kevin"}`, http.StatusBadRequest},
			{``, http.StatusBadRequest},
			{body(s.internal.URL, "sub-same"), http.StatusForbidden},
			{body(testers, "sub-unknown"), http.StatusNotFound},
			{body(testers, "SUB-SAME"), http.StatusNotFound},
			{body(testers, " sub-same"), http.StatusNotFound},
			{body(testers, "sub-same "), http.StatusNotFound},
			{body(testers, "tester:sub-same"), http.StatusNotFound},
			{body(testers, "kevin"), http.StatusNotFound},
		} {
			call(root, tc.body, tc.want)
		}
		call(s.as(kevinToken), body(testers, "sub-same"), http.StatusForbidden)
		call(s.as(gusToken), body(testers, "sub-same"), http.StatusForbidden)
		require.True(t, active(kevin.ID) && active(gus.ID) && active(nia.ID))

		// Protected targets.
		for name, protect := range map[string]func(*domain.Identity) error{
			"agent":       func(i *domain.Identity) error { return s.store.SetUserType(i.Username, "agent") },
			"service":     func(i *domain.Identity) error { return s.store.SetUserType(i.Username, "service") },
			"admin":       func(i *domain.Identity) error { return s.store.SetUserRole(i.Username, "admin") },
			"super-admin": func(i *domain.Identity) error { return s.store.SetUserRole(i.Username, "super_admin") },
			"internal": func(i *domain.Identity) error {
				_, err := s.store.UpsertIdentity(i.AuthID, i.Username, "", "user", "user")
				return err
			},
			"boot": func(*domain.Identity) error { return nil },
		} {
			_, ident := signIn(s.testers, "sub-"+name, "x-"+name)
			require.NoError(t, protect(ident))
			call(root, body(testers, "sub-"+name), http.StatusForbidden)
			require.True(t, active(ident.ID), name)
		}

		// An account whose sign-in was never recorded, and one of an issuer that
		// had the prefix before.
		for sub, issuer := range map[string]string{"sub-old": "", "sub-reused": "https://former.example"} {
			ident, err := s.store.UpsertExternalIdentity("tester:"+sub, "x-"+sub, "", "user", "user")
			require.NoError(t, err)
			if issuer != "" {
				require.NoError(t, s.store.RecordExternalSignIn(domain.ExternalSignIn{IdentityID: ident.ID, AuthID: ident.AuthID, Issuer: issuer, Subject: sub}))
			}
			call(root, body(testers, sub), http.StatusConflict)
			require.True(t, active(ident.ID))
		}

		// It works for whoever has the subject now, whatever the name.
		conn, _, err := websocket.DefaultDialer.Dial("ws://"+s.addr+"/ws", http.Header{"Authorization": {"Bearer " + kevinToken}})
		require.NoError(t, err)
		defer conn.Close()
		signIn(s.testers, "sub-same", "kevin-renamed")
		_, taker := signIn(s.testers, "sub-taker", "kevin")
		var first, second struct {
			Username      string `json:"username"`
			Deactivated   bool   `json:"deactivated"`
			DeactivatedAt string `json:"deactivated_at"`
		}
		require.NoError(t, json.Unmarshal([]byte(call(root, body(testers, "sub-same"), http.StatusOK)), &first))
		require.True(t, first.Deactivated)
		require.NotEmpty(t, first.DeactivatedAt)
		require.Equal(t, "kevin-renamed", first.Username)
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(10*time.Second)))
		for err == nil {
			_, _, err = conn.ReadMessage()
		}
		require.NotContains(t, err.Error(), "timeout")
		require.NoError(t, json.Unmarshal([]byte(call(root, body(testers, "sub-same"), http.StatusOK)), &second))
		require.Equal(t, first, second)

		require.False(t, active(kevin.ID))
		require.True(t, active(gus.ID) && active(nia.ID) && active(taker.ID))
		for token, want := range map[string]int{
			kevinToken: http.StatusUnauthorized,
			s.testers.sign(claimsOf("sub-same", "kevin-renamed")): http.StatusForbidden,
		} {
			code, _, err := s.as(token).do(http.MethodGet, "/api/v1/auth/session", "")
			require.NoError(t, err)
			require.Equal(t, want, code)
		}
		s.session(http.MethodGet, gusToken, http.StatusOK)

		// A browser sign-in is recorded too, and the command calls the daemon.
		s.testers.user = claimsOf("sub-browser", "bea")
		bea := s.identityOf(s.browserSignIn(testerHost, s.testers))
		cred := filepath.Join(t.TempDir(), "cred")
		require.NoError(t, os.WriteFile(cred, []byte(root.token), 0600))
		viper.Set("daemon", "http://"+s.addr)
		t.Cleanup(func() { viper.Set("daemon", nil) })
		for _, name := range []string{"SHARKFIN_CLIENT_CERT", "SHARKFIN_CLIENT_KEY", "SHARKFIN_CA_CERT"} {
			t.Setenv(name, "")
		}
		run := func(issuer string) (string, error) {
			cmd := admin.NewAdminCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			cmd.SetArgs([]string{"deactivate-external", "--credentials-file", cred, "--issuer", issuer, "--subject", "sub-browser"})
			err := cmd.Execute()
			return out.String(), err
		}
		_, err = run(testers + "/")
		require.ErrorContains(t, err, "400")
		require.True(t, active(bea.ID))
		out, err := run(testers)
		require.NoError(t, err)
		require.Contains(t, out, `"bea"`)
		require.False(t, active(bea.ID))
	})
}
