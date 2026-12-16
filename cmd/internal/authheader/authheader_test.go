// SPDX-License-Identifier: Apache-2.0
package authheader

import "testing"

func TestForAPIKey(t *testing.T) {
	for key, scheme := range map[string]string{
		"sfk_test":     "Bearer",
		"sf_sess_test": "Bearer",
		"wf-svc_test":  "ApiKey-v1",
		"x-sfk_test":   "ApiKey-v1",
	} {
		if ForAPIKey(key) != scheme+" "+key {
			t.Errorf("wrong header for a key that needs %s", scheme)
		}
	}
}
