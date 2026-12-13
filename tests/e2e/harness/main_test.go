// SPDX-License-Identifier: Apache-2.0
package harness

import (
	"os"
	"testing"
)

// TestMain drops ambient Sharkfin client settings (Step B mTLS agent VMs
// export them) so harness subprocesses talk to the per-test daemon.
func TestMain(m *testing.M) {
	for _, k := range []string{
		"SHARKFIN_CLIENT_CERT", "SHARKFIN_CLIENT_KEY", "SHARKFIN_CA_CERT", "SHARKFIN_DAEMON",
		"SHARKFIN_IDENTITY", "SHARKFIN_CREDENTIALS_FILE", "SHARKFIN_TOKEN_FILE", "SHARKFIN_TOKEN",
	} {
		_ = os.Unsetenv(k)
	}
	os.Exit(m.Run())
}
