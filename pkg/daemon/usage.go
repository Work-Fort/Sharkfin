// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"errors"
	"net/http"
	"net/url"
	"time"

	commonv1 "github.com/Work-Fort/Proto/gen/go/workfort/common/v1"
	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/charmbracelet/log"

	"github.com/Work-Fort/sharkfin/pkg/policy"
)

const maxUsageWindow = 7 * 24 * time.Hour

// smallCount returns the range of n. Exact counts never leave the daemon.
func smallCount(n int64) commonv1.SmallCountBucket {
	switch {
	case n <= 0:
		return commonv1.SmallCountBucket_SMALL_COUNT_BUCKET_ZERO
	case n <= 5:
		return commonv1.SmallCountBucket_SMALL_COUNT_BUCKET_ONE_TO_FIVE
	case n <= 20:
		return commonv1.SmallCountBucket_SMALL_COUNT_BUCKET_SIX_TO_TWENTY
	}
	return commonv1.SmallCountBucket_SMALL_COUNT_BUCKET_TWENTY_ONE_PLUS
}

// usageWindowOf reads the window of a GetSharkfinUsageActivityRequest.
func usageWindowOf(q url.Values) (start, end time.Time, err error) {
	start, errStart := time.Parse(time.RFC3339, q.Get("window_start"))
	end, errEnd := time.Parse(time.RFC3339, q.Get("window_end"))
	switch {
	case errStart != nil || errEnd != nil:
		err = errors.New("window_start and window_end must be RFC 3339 times")
	case !start.Before(end):
		err = errors.New("window_start must be before window_end")
	case end.Sub(start) > maxUsageWindow:
		err = errors.New("the window must not be longer than 7 days")
	}
	return start, end, err
}

// --- GET /api/v1/usage/activity?window_start=&window_end= ---

func (h *RESTHandler) handleUsageActivity(w http.ResponseWriter, r *http.Request) {
	caller, identity := h.callerIdentity(w, r)
	if identity == nil {
		return
	}
	if caller.External || identity.External {
		http.Error(w, "permission denied: "+policy.CapUsageView, http.StatusForbidden)
		return
	}
	// A rule counts before the policy's rules replace the database roles too:
	// no database permission gives a service this without making it an admin.
	named := h.policy.Current().Holds(policy.Subject{Person: caller.Principal()}, policy.CapUsageView, nil)
	if !named && !h.requirePermission(w, identity, policy.CapUsageView, "manage_roles") {
		return
	}
	start, end, err := usageWindowOf(r.URL.Query())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	n, err := h.store.CountSenders(r.Context(), start, end)
	if err != nil {
		log.Error("rest: usage activity", "err", err)
		http.Error(w, "usage activity failed", http.StatusInternalServerError)
		return
	}
	writeWire(w, http.StatusOK, &sharkfinv1.GetSharkfinUsageActivityResponse{
		ChatPeopleSending: smallCount(n.People), ChatAgentsSending: smallCount(n.Agents),
	})
}
