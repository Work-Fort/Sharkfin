// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// t-kazw is named, so only its issuer sets it apart from internal callers.
// stranger gets in only through "*".
const webhookPolicy = `{
	"groups": {"human": ["kazw", "ann", "t-kazw"], "agent-operations": ["flow-svc"]},
	"channels": [{"channel": "talk", "read": ["*"], "write": ["*"]}],
}`

const hooksPath = "/api/v1/webhooks"

// forEachPrincipalPrefix runs fn on every backend with the default namespace
// for testers and with one of the operator's own.
func forEachPrincipalPrefix(t *testing.T, fn func(t *testing.T, s *twoIssuerServer)) {
	for _, prefix := range []string{"tester:", "guest:"} {
		t.Run(prefix, func(t *testing.T) {
			forEachDSN(t, func(t *testing.T, dsn string) {
				fn(t, startTwoIssuerServer(t, dsn, webhookPolicy, func(t *testing.T, store domain.Store, cfg *pkgdaemon.ServerConfig) {
					cfg.ExtraOIDC[0].Namespace.PrincipalPrefix = prefix
					_, err := store.CreateChannel("talk", true, nil, "channel")
					require.NoError(t, err)
				}))
			})
		})
	}
}

func (s *twoIssuerServer) internalToken(name, kind string) string {
	return s.internal.sign(map[string]any{"sub": "sub-" + name, "preferred_username": name, "type": kind})
}

func (s *twoIssuerServer) identityOf(token string) *domain.Identity {
	s.t.Helper()
	name := s.session(http.MethodGet, token, http.StatusOK).Identity.Username
	ident, err := s.store.GetIdentityByUsername(name)
	require.NoError(s.t, err)
	return ident
}

func TestOutsidersCannotRegisterWebhooks(t *testing.T) {
	forEachPrincipalPrefix(t, func(t *testing.T, s *twoIssuerServer) {
		tester := s.testers.sign(s.testers.user)
		for name, token := range map[string]string{
			"token":             tester,
			"exchanged session": s.session(http.MethodPost, tester, http.StatusCreated).Token,
			"browser session":   s.browserSignIn(testerHost, s.testers),
			"limited by policy": s.internalToken("stranger", "user"),
		} {
			// As if registered before outsiders were refused.
			owner := s.identityOf(token)
			old, err := s.store.RegisterWebhook(owner.ID, "http://old.invalid/", domain.WebhookFormatLegacy)
			require.NoError(t, err)
			c := s.as(token)

			code, body, err := c.do(http.MethodPost, hooksPath, `{"url":"http://new.invalid/"}`)
			require.NoError(t, err)
			require.Equal(t, http.StatusForbidden, code, "%s: %s", name, body)
			require.Contains(t, body, "webhooks", name)
			code, body, err = c.do(http.MethodPatch, hooksPath+"/"+old.ID, `{"format":"proto"}`)
			require.NoError(t, err)
			require.Equal(t, http.StatusForbidden, code, "%s: %s", name, body)

			tool := c.mcp(t)
			ok, text := tool("register_webhook", map[string]any{"url": "http://new.invalid/"})
			require.False(t, ok, "%s: %s", name, text)
			require.Contains(t, text, "webhooks", name)
			ok, text = tool("update_webhook", map[string]any{"webhook_id": old.ID, "format": "proto"})
			require.False(t, ok, "%s: %s", name, text)

			hooks, err := s.store.GetActiveWebhooksForIdentity(owner.ID)
			require.NoError(t, err)
			require.Equal(t, []domain.IdentityWebhook{*old}, hooks, name)

			// They may still clean up.
			code, body, err = c.do(http.MethodDelete, hooksPath+"/"+old.ID, "")
			require.NoError(t, err)
			require.Equal(t, http.StatusNoContent, code, "%s: %s", name, body)
		}

		for name, token := range map[string]string{
			"user":            s.internalToken("ann", "user"),
			"service":         s.internalToken("flow-svc", "service"),
			"service session": s.session(http.MethodPost, s.internalToken("flow-svc", "service"), http.StatusCreated).Token,
		} {
			c := s.as(token)
			code, body, err := c.do(http.MethodPost, hooksPath, `{"url":"http://rest.invalid/"}`)
			require.NoError(t, err)
			require.Equal(t, http.StatusCreated, code, "%s: %s", name, body)
			ok, text := c.mcp(t)("register_webhook", map[string]any{"url": "http://mcp.invalid/"})
			require.True(t, ok, "%s: %s", name, text)
		}
	})
}

func TestStoredWebhooksOfOutsidersDoNotFire(t *testing.T) {
	forEachPrincipalPrefix(t, func(t *testing.T, s *twoIssuerServer) {
		hits := make(chan string, 10)
		sink := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			hits <- r.URL.Path
		}))
		t.Cleanup(sink.Close)

		// ann's webhook shows when an answer has been delivered.
		answerer := s.as(s.internalToken("kazw", "user"))
		for _, asker := range []struct{ name, token string }{
			{"tester", s.testers.sign(s.testers.user)},
			{"ann", s.internalToken("ann", "user")},
		} {
			_, err := s.store.RegisterWebhook(s.identityOf(asker.token).ID, sink.URL+"/"+asker.name, "")
			require.NoError(t, err)
			c := s.as(asker.token)
			code, body, err := c.do(http.MethodPost, "/api/v1/channels/talk/join", "")
			require.NoError(t, err)
			require.Less(t, code, 300, body)
			code, body, err = c.do(http.MethodPost, "/api/v1/channels/talk/ask", `{"question":"Which?","options":[{"id":"A","label":"One"},{"id":"B","label":"Two"}]}`)
			require.NoError(t, err)
			require.Equal(t, http.StatusCreated, code, body)

			ch, err := s.store.GetChannelByName("talk")
			require.NoError(t, err)
			msgs, err := s.store.GetMessages(ch.ID, nil, nil, 50, nil)
			require.NoError(t, err)
			var question int64
			for _, m := range msgs {
				if strings.Contains(m.Body, "Which?") && m.From != "kazw" {
					question = max(question, m.ID)
				}
			}
			code, body, err = answerer.do(http.MethodPost, "/api/v1/messages/"+strconv.FormatInt(question, 10)+"/a2ui-respond", `{"choices":["A"]}`)
			require.NoError(t, err)
			require.Less(t, code, 300, body)
		}

		var got []string
		require.Eventually(t, func() bool {
			select {
			case p := <-hits:
				got = append(got, p)
			default:
			}
			return len(got) > 0 && got[len(got)-1] == "/ann"
		}, 5*time.Second, 10*time.Millisecond)
		// Deliveries run side by side, so give a wrong one time to land.
		select {
		case p := <-hits:
			got = append(got, p)
		case <-time.After(200 * time.Millisecond):
		}
		require.Equal(t, []string{"/ann"}, got)
	})
}
