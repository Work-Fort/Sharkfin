// SPDX-License-Identifier: Apache-2.0
package watch

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBuildAuthHeaderAPIKeyScheme(t *testing.T) {
	for key, want := range map[string]string{
		"sfk_test":     "Bearer sfk_test",
		"sf_sess_test": "Bearer sf_sess_test",
		"wf-svc_test":  "ApiKey-v1 wf-svc_test",
	} {
		hdr, err := buildAuthHeader(&watchOptions{apiKey: key})
		require.NoError(t, err)
		require.True(t, hdr.Get("Authorization") == want, "wrong Authorization header")
	}
}
