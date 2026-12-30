// SPDX-License-Identifier: Apache-2.0
package storetest

import (
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// InitSetting checks that the first value of a setting stays, also when several
// callers set it at once. open returns an empty store.
func InitSetting(t *testing.T, open func(t *testing.T) domain.Store) {
	s := open(t)
	_, err := s.GetSetting("k")
	require.ErrorIs(t, err, domain.ErrSettingNotFound)
	got := make([]string, 8)
	errs := make([]error, len(got))
	var wg sync.WaitGroup
	for i := range got {
		wg.Go(func() { got[i], errs[i] = s.InitSetting("k", fmt.Sprint("v", i)) })
	}
	wg.Wait()
	stored, err := s.GetSetting("k")
	require.NoError(t, err)
	for i := range got {
		require.NoError(t, errs[i])
		require.Equal(t, stored, got[i])
	}
	require.NoError(t, s.SetSetting("k", ""))
	again, err := s.InitSetting("k", "x")
	require.NoError(t, err)
	require.Empty(t, again, "an empty value is set too")
}
