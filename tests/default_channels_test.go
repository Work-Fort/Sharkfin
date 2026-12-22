// SPDX-License-Identifier: Apache-2.0
package tests

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	pkgdaemon "github.com/Work-Fort/sharkfin/pkg/daemon"
	"github.com/Work-Fort/sharkfin/pkg/infra/sqlite"
)

// The --seed-channels list is read once: it creates and flags the listed
// channels, and a later start with a stale list neither recreates nor flags any.
func TestSeedChannelsFlagDefaultsOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	store, err := sqlite.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	opsID, err := store.CreateChannel("ops", true, nil, "channel")
	require.NoError(t, err)
	_, err = store.CreateChannel("extra", true, nil, "channel")
	require.NoError(t, err)

	start := func(seed ...string) {
		srv, err := pkgdaemon.NewServerWithConfig(t.Context(), pkgdaemon.ServerConfig{
			Addr: "127.0.0.1:0", Store: store, SeedChannels: seed, Version: "test",
			AlertmanagerWebhookSecret: "hook-secret", AlertmanagerChannel: "alerts",
			OIDC: &auth.OIDCConfig{Issuer: "http://127.0.0.1:1", JWKSURL: "http://127.0.0.1:1/jwks"},
		})
		require.NoError(t, err)
		require.NoError(t, srv.Shutdown(t.Context())) // closes the store
		store, err = sqlite.Open(path)
		require.NoError(t, err)
	}
	names := func() []string {
		all, err := store.ListAllChannelsWithMembership("")
		require.NoError(t, err)
		var out []string
		for _, ch := range all {
			out = append(out, ch.Name)
		}
		return out
	}

	require.NoError(t, store.SetSetting("auto_join_channels", "general,alerts:none"))
	start("ops", "news")
	require.ElementsMatch(t, []string{"general", "ops", "extra", "alerts", "news"}, names(), "a listed channel that does not exist is created")

	require.NoError(t, store.RenameChannel(opsID, "operations"))
	start("ops", "news", "extra", "late")
	require.ElementsMatch(t, []string{"general", "operations", "extra", "alerts", "news"}, names())

	settings, err := pkgdaemon.ServerSettings(store)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"general:all", "operations:mentions", "alerts:none", "news:mentions"}, strings.Split(settings["auto_join_channels"], ","),
		"the flag follows the rename and the second start flags nothing")
}
