// SPDX-License-Identifier: Apache-2.0
package storetest

import (
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Work-Fort/sharkfin/pkg/backup"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// SidebarOrders checks the users' orders of sub-channels, also in a backup. open
// returns an empty store.
func SidebarOrders(t *testing.T, open func(t *testing.T) domain.Store) {
	s := open(t)
	identity := func(name string) string {
		i, err := s.UpsertIdentity("sub-"+name, name, name, "user", "user")
		require.NoError(t, err)
		return i.ID
	}
	ana, bo := identity("ana"), identity("bo")
	parent, err := s.CreateChannel("product", true, []string{ana, bo}, "channel")
	require.NoError(t, err)
	other, err := s.CreateChannel("ops", true, []string{ana}, "channel")
	require.NoError(t, err)
	child := func(name string) int64 {
		id, err := s.CreateSubChannel(parent, "product-"+name, name, true, "", nil)
		require.NoError(t, err)
		return id
	}
	api, web, docs := child("api"), child("web"), child("docs")
	save := func(who string, parent, revision int64, children ...int64) int64 {
		t.Helper()
		next, err := s.SetSidebarOrder(domain.SidebarOrder{IdentityID: who, ParentID: parent, ChildIDs: children, Revision: revision})
		require.NoError(t, err)
		return next
	}
	list := func(who string) []domain.SidebarOrder {
		t.Helper()
		orders, err := s.ListSidebarOrders(who)
		require.NoError(t, err)
		return orders
	}

	require.Empty(t, list(ana))
	require.EqualValues(t, 1, save(ana, parent, 0, web, docs, api))
	require.EqualValues(t, 1, save(bo, parent, 0, docs))
	require.EqualValues(t, 1, save(ana, other, 0))
	require.EqualValues(t, 2, save(ana, parent, 1, docs, web))
	want := domain.SidebarOrder{IdentityID: ana, ParentID: parent, ChildIDs: []int64{docs, web}, Revision: 2}
	require.ElementsMatch(t, []domain.SidebarOrder{want, {IdentityID: ana, ParentID: other, Revision: 1}}, list(ana))
	require.Equal(t, []domain.SidebarOrder{{IdentityID: bo, ParentID: parent, ChildIDs: []int64{docs}, Revision: 1}}, list(bo))
	require.Len(t, list(""), 3)

	for _, stale := range []int64{0, 1, 3} {
		_, err := s.SetSidebarOrder(domain.SidebarOrder{IdentityID: ana, ParentID: parent, ChildIDs: []int64{api}, Revision: stale})
		require.ErrorIs(t, err, domain.ErrSidebarOrderStale)
	}
	require.Contains(t, list(ana), want, "a refused change changes nothing")

	// Of changes to the same revision at once, one succeeds.
	for _, revision := range []int64{2, 0} {
		target := parent
		if revision == 0 {
			target, err = s.CreateChannel("fresh", true, []string{ana}, "channel")
			require.NoError(t, err)
		}
		errs := make([]error, 8)
		var wg sync.WaitGroup
		for i := range errs {
			wg.Go(func() {
				_, errs[i] = s.SetSidebarOrder(domain.SidebarOrder{IdentityID: ana, ParentID: target, ChildIDs: []int64{web, api}, Revision: revision})
			})
		}
		wg.Wait()
		saved := 0
		for _, err := range errs {
			if err == nil {
				saved++
			} else {
				require.True(t, errors.Is(err, domain.ErrSidebarOrderStale), "%v", err)
			}
		}
		require.Equal(t, 1, saved)
	}

	// A cleared order keeps its revision, also in a backup, which has every
	// user's orders under new IDs.
	require.EqualValues(t, 4, save(ana, parent, 3, web, docs))
	require.EqualValues(t, 2, save(ana, other, 1))
	data, err := backup.ExportData(s)
	require.NoError(t, err)
	require.Len(t, data.SidebarOrders, 4)
	require.Contains(t, data.SidebarOrders, backup.BackupSidebarOrder{
		Username: "ana", Parent: "product", Children: []string{"product-web", "product-docs"}, Revision: 4,
	})
	require.NoError(t, backup.ImportData(s.(domain.BackupStore), data, true))
	again, err := backup.ExportData(s)
	require.NoError(t, err)
	require.ElementsMatch(t, data.SidebarOrders, again.SidebarOrders)
}
