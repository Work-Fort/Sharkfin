// SPDX-License-Identifier: Apache-2.0
package attachment

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestResolveAuthAPIKeyScheme(t *testing.T) {
	for key, want := range map[string]string{
		"sfk_test":     "Bearer sfk_test",
		"sf_sess_test": "Bearer sf_sess_test",
		"wf-svc_test":  "ApiKey-v1 wf-svc_test",
	} {
		got, err := resolveAuth(&options{apiKey: key})
		require.NoError(t, err)
		require.True(t, got == want, "wrong Authorization header from --api-key")

		t.Setenv("SHARKFIN_API_KEY", key)
		got, err = resolveAuth(&options{})
		require.NoError(t, err)
		require.True(t, got == want, "wrong Authorization header from SHARKFIN_API_KEY")
	}
}
