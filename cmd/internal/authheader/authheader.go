// SPDX-License-Identifier: Apache-2.0

// Package authheader builds Authorization header values for CLI subcommands.
package authheader

import "github.com/Work-Fort/sharkfin/pkg/auth"

// ForAPIKey returns the Authorization header value for a key given with
// --api-key or SHARKFIN_API_KEY. The daemon accepts Sharkfin's own keys and
// sessions ("sfk_", "sf_sess_") only as Bearer, and every other key only as
// ApiKey-v1.
func ForAPIKey(key string) string {
	if auth.IsSessionOrKeyToken(key) {
		return auth.SchemeBearer + " " + key
	}
	return auth.SchemeApiKeyV1 + " " + key
}
