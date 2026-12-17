// SPDX-License-Identifier: Apache-2.0
package send

import (
	"os"
	"testing"
)

// hostSharkfinEnv lists ambient Sharkfin client settings that leak in from
// the host (for example the Step B mTLS agent VMs export client certs, CA
// bundle, and daemon URL). Tests must not inherit them: they would switch
// the CLI to mTLS against a real daemon instead of the per-test httptest
// server and credentials files.
var hostSharkfinEnv = []string{
	"SHARKFIN_CLIENT_CERT",
	"SHARKFIN_CLIENT_KEY",
	"SHARKFIN_CA_CERT",
	"SHARKFIN_DAEMON",
	"SHARKFIN_IDENTITY",
	"SHARKFIN_CREDENTIALS_FILE",
	"SHARKFIN_TOKEN_FILE",
	"SHARKFIN_TOKEN",
	"SHARKFIN_SENDER_METADATA",
	"SHARKFIN_SENDER_METADATA_FILE",
}

func TestMain(m *testing.M) {
	for _, k := range hostSharkfinEnv {
		_ = os.Unsetenv(k)
	}
	os.Exit(m.Run())
}
