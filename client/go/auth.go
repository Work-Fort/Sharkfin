// SPDX-License-Identifier: Apache-2.0
package client

import (
	"net/http"
	"strings"
)

// setAuth sets the Authorization header for apiKey, if there is one.
//
// The server keeps the two schemes strictly apart: keys and sessions issued
// by Sharkfin itself ("sfk_", "sf_sess_") are only accepted as Bearer, and
// keys from an external identity service only as ApiKey-v1.
func setAuth(h http.Header, apiKey string) {
	if apiKey == "" {
		return
	}
	scheme := "ApiKey-v1"
	if strings.HasPrefix(apiKey, "sfk_") || strings.HasPrefix(apiKey, "sf_sess_") {
		scheme = "Bearer"
	}
	h.Set("Authorization", scheme+" "+apiKey)
}
