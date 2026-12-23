// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/policy"
)

const webhookForbiddenError = "forbidden: outside users and accounts without a policy grant of their own can't register or change webhooks"

// mayUseWebhooks reports whether caller may register or change webhooks.
// Sharkfin sends them from inside the network to any address, so outsiders
// may not: callers from additional OIDC issuers, and those the policy only lets
// in through a team or "*".
func mayUseWebhooks(polRel *policy.Reloader, caller auth.Identity) bool {
	return !caller.External && polRel.Current().HasOwnGrant(callerPerson(caller))
}
