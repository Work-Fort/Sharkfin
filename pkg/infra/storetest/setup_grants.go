// SPDX-License-Identifier: Apache-2.0
package storetest

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// SetupGrants checks what the contract vectors can't: changes that run at the
// same time, and what a failed one leaves behind.
func SetupGrants(t *testing.T, open func(t *testing.T) domain.Store) {
	s := open(t)
	by := domain.SetupGrantActor{ID: "a", Username: "root", Kind: "user"}
	cutoff := domain.SetupGrantCutoff{DirectoryEpoch: "e", OptInAfterSeq: 1, CutoffDigest: "d"}
	change := func(key, op string, enable bool, base *int64) (string, error) {
		return s.ChangeSetupGrantRules(domain.SetupGrantChange{
			Admin: by, Key: key, RequestHash: key + op, ServicePrincipal: "flow", Operations: []string{op}, BaseRevision: base, Enable: enable, Cutoff: &cutoff, At: time.Now(),
			Response: func(_ []domain.SetupGrantRule, revision int64) (string, error) { return fmt.Sprint(revision), nil },
		})
	}
	together := func(n int, fn func(i int)) {
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() { fn(i) })
		}
		wg.Wait()
	}
	revision := func() int64 {
		_, now, err := s.ListSetupGrantRules()
		require.NoError(t, err)
		return now
	}

	t.Run("one writer wins", func(t *testing.T) {
		var mu sync.Mutex
		saved := 0
		base := int64(0)
		together(8, func(i int) {
			_, err := change(fmt.Sprintf("k%d", i), fmt.Sprintf("op%d", i), true, &base)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				saved++
			} else {
				require.ErrorIs(t, err, domain.ErrSetupRevisionStale)
			}
		})
		require.Equal(t, 1, saved)
		require.EqualValues(t, 1, revision())
	})
	t.Run("the same request saves once", func(t *testing.T) {
		base := revision()
		together(8, func(int) {
			got, err := change("same", "create", true, &base)
			require.NoError(t, err)
			require.Equal(t, fmt.Sprint(base+1), got)
		})
		require.Equal(t, base+1, revision())
		_, err := change("same", "other", true, &base)
		require.ErrorIs(t, err, domain.ErrSetupKeyConflict)
	})
	t.Run("a revoked grant is never issued again", func(t *testing.T) {
		for round := range 10 {
			k := domain.SetupGrantKey{ServicePrincipal: "flow", Operation: "create", TeamID: fmt.Sprintf("t%d", round)}
			ok, err := s.IssueSetupGrant(k, cutoff, time.Now())
			require.NoError(t, err)
			require.True(t, ok)
			together(6, func(i int) {
				var err error
				if i == 0 {
					_, err = s.RevokeSetupGrant(k, by, time.Now())
				} else {
					_, err = s.IssueSetupGrant(k, cutoff, time.Now())
				}
				require.NoError(t, err)
			})
			access, err := s.GetSetupGrantAccess(k)
			require.NoError(t, err)
			require.Equal(t, domain.SetupGrantRevoked, access.GrantState)
		}
	})
	t.Run("nothing is issued or suspended for an old cutoff", func(t *testing.T) {
		old := cutoff
		old.CutoffDigest = "older"
		k := domain.SetupGrantKey{ServicePrincipal: "flow", Operation: "create", TeamID: "fresh"}
		ok, err := s.IssueSetupGrant(k, old, time.Now())
		require.NoError(t, err)
		require.False(t, ok)
		ok, err = s.SuspendSetupGrantRule("flow", "create", old, domain.SuspendedHistoryMismatch, time.Now())
		require.NoError(t, err)
		require.False(t, ok)
		_, err = change("off", "create", false, nil)
		require.NoError(t, err)
		ok, err = s.IssueSetupGrant(k, cutoff, time.Now())
		require.NoError(t, err)
		require.False(t, ok)
		_, err = s.RevokeSetupGrant(k, by, time.Now())
		require.ErrorIs(t, err, domain.ErrSetupGrantNotFound)
	})
}
