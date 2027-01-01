// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/embed"
	"github.com/Work-Fort/sharkfin/pkg/infra"
	"github.com/Work-Fort/sharkfin/pkg/media"
)

// TestPreviewAllowedEmbeddedConnectedWorker posts links as a short-lived worker, who
// signs in with a certificate, in a Fort that embeds Sharkfin and in one that
// connects to it as its own server.
func TestPreviewAllowedEmbeddedConnectedWorker(t *testing.T) {
	agentCA, agentCAKey, agentCAPEM := makeIntCA(t, "agents")
	worker := func(name string) tls.Certificate {
		certPEM, keyPEM := makeIntLeaf(t, agentCA, agentCAKey, name, []string{name + ".agents.example.com"}, nil, x509.ExtKeyUsageClientAuth)
		pair, err := tls.X509KeyPair(certPEM, keyPEM)
		require.NoError(t, err)
		return pair
	}
	allowed, refused := worker("dev-worker-7"), worker("dev-worker-9")
	issuer := startOIDCTestIssuer(t)
	const policyJSON = `{"channels": [{"channel": "*", "read": ["*"], "write": ["alice", "dev-worker-7"]}]}`

	// fort is a running Sharkfin. stop waits for its work to end.
	type fort struct {
		people, agents string
		roots          *x509.CertPool
		stop           func(ctx context.Context) error
	}
	type starter func(t *testing.T, dir, policyFile string, web http.RoundTripper, off bool) fort

	embedded := func(t *testing.T, dir, policyFile string, web http.RoundTripper, off bool) fort {
		mod, err := embed.Start(t.Context(), embed.Config{
			DatabaseDSN: filepath.Join(dir, "s.db"), DataDir: filepath.Join(dir, "data"), PolicyFile: policyFile, PublicURL: "https://fort.example.com/sharkfin",
			OIDC: &auth.OIDCConfig{Issuer: issuer.issuer, ClientID: "sharkfin-client"}, MTLS: &auth.MTLSConfig{SANSuffix: ".agents.example.com"},
			SeedChannels: []string{"general"}, LinkPreviewTransport: web, DisableLinkPreviews: off,
		})
		require.NoError(t, err)
		people := httptest.NewServer(mod.Handler())
		agents := httptest.NewUnstartedServer(mod.MTLSHandler())
		pool := x509.NewCertPool()
		pool.AddCert(agentCA)
		agents.TLS = &tls.Config{ClientAuth: tls.VerifyClientCertIfGiven, ClientCAs: pool}
		agents.StartTLS()
		stop := func(ctx context.Context) error {
			people.Close()
			agents.Close()
			return mod.Close(ctx)
		}
		t.Cleanup(func() { _ = stop(context.Background()) })
		roots := x509.NewCertPool()
		roots.AddCert(agents.Certificate())
		return fort{people.URL, agents.URL, roots, stop}
	}

	srvCA, srvCAKey, srvCAPEM := makeIntCA(t, "servers")
	srvCert, srvKey := makeIntLeaf(t, srvCA, srvCAKey, "sharkfin", nil, []net.IP{net.IPv4(127, 0, 0, 1)}, x509.ExtKeyUsageServerAuth)
	connected := func(t *testing.T, dir, policyFile string, web http.RoundTripper, off bool) fort {
		for name, data := range map[string][]byte{"srv.crt": srvCert, "srv.key": srvKey, "agents.crt": agentCAPEM} {
			require.NoError(t, os.WriteFile(filepath.Join(dir, name), data, 0o600))
		}
		store, err := infra.Open(filepath.Join(dir, "s.db"))
		require.NoError(t, err)
		files, err := media.NewFSStore(filepath.Join(dir, "media"))
		require.NoError(t, err)
		ln, mtlsLn := listenLocal(t), listenLocal(t)
		cfg := pkgdaemon.ServerConfig{
			Addr: ln.Addr().String(), Listener: ln, Store: store, PongTimeout: 20 * time.Second, Bus: domain.NewEventBus(), Version: "test", PolicyFile: policyFile,
			OIDC: &auth.OIDCConfig{Issuer: issuer.issuer, ClientID: "sharkfin-client"}, Media: &pkgdaemon.MediaConfig{Store: files}, SeedChannels: []string{"general"},
			MTLS: &auth.MTLSConfig{
				Addr: mtlsLn.Addr().String(), CertFile: filepath.Join(dir, "srv.crt"), KeyFile: filepath.Join(dir, "srv.key"),
				ClientCAFile: filepath.Join(dir, "agents.crt"), SANSuffix: ".agents.example.com",
			},
			MTLSListener: mtlsLn,
		}
		if !off {
			cfg.LinkPreviews = &pkgdaemon.LinkPreviewConfig{Transport: web}
		}
		srv, err := pkgdaemon.NewServerWithConfig(t.Context(), cfg)
		require.NoError(t, err)
		startDaemon(t, srv)
		roots := x509.NewCertPool()
		require.True(t, roots.AppendCertsFromPEM(srvCAPEM))
		waitHealthy(t, http.DefaultClient, "http://"+ln.Addr().String()+"/ui/health")
		return fort{"http://" + ln.Addr().String(), "https://" + mtlsLn.Addr().String(), roots, srv.Shutdown}
	}

	for name, start := range map[string]starter{"embedded": embedded, "connected": connected} {
		t.Run(name, func(t *testing.T) {
			dir, web := t.TempDir(), newFakeWeb()
			policyFile := filepath.Join(dir, "policy.hujson")
			require.NoError(t, os.WriteFile(policyFile, []byte(policyJSON), 0o600))

			var s *liveDesignServer
			up := func(off bool) fort {
				f := start(t, dir, policyFile, web, off)
				client := func(c tls.Certificate) credential {
					tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: f.roots, Certificates: []tls.Certificate{c}}}
					t.Cleanup(tr.CloseIdleConnections)
					return credential{client: &http.Client{Transport: tr}, tls: tr.TLSClientConfig, base: f.agents[len("https://"):]}
				}
				s = &liveDesignServer{twoIssuerServer: &twoIssuerServer{t: t}, who: map[string]credential{
					"alice":  {token: issuer.sign(t, "sub-alice", "alice", "sharkfin-client", nil), client: &http.Client{}, base: f.people[len("http://"):]},
					"worker": client(allowed), "refused": client(refused),
				}}
				return f
			}
			ready := func(id int64) {
				t.Helper()
				require.Eventually(t, func() bool { return len(s.history("alice", "general", id).Previews) == 1 }, 10*time.Second, 10*time.Millisecond)
			}

			f := up(false)
			s.call("refused", "POST", "/api/v1/channels/general/messages", `{"body":"https://jam.example/refused"}`, 403)
			id := s.post("worker", "general", "done: https://jam.example/page")
			ready(id)
			require.Zero(t, web.count("/refused"))
			for _, who := range []string{"alice", "worker"} {
				require.Contains(t, s.call(who, "GET", previewPath(id)+"/0/image", "", 200), "PNG")
			}
			s.call("alice", "DELETE", previewPath(id), "", 403)
			s.call("worker", "DELETE", previewPath(id), "", 204)
			require.True(t, s.history("alice", "general", id).Removed)

			// Closing ends a read that is under way, and the next start takes it up.
			waiting := s.post("worker", "general", "https://jam.example/gated-close")
			require.Eventually(t, func() bool { return web.count("/gated-close") == 1 }, 10*time.Second, time.Millisecond)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			began := time.Now()
			require.NoError(t, f.stop(ctx))
			require.Less(t, time.Since(began), 5*time.Second)
			require.Zero(t, web.busy(), "the workers are done")
			web.open("/gated-close")
			f = up(false)
			ready(waiting)
			require.Equal(t, 2, web.count("/gated-close"))
			require.NoError(t, f.stop(t.Context()))

			up(true)
			off := s.post("worker", "general", "https://jam.example/off")
			require.Equal(t, previewState{}, s.history("alice", "general", off))
			require.Zero(t, web.count("/off"))
			require.Len(t, s.history("alice", "general", waiting).Previews, 1, "earlier ones stay")
		})
	}
}
