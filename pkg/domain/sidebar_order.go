// SPDX-License-Identifier: Apache-2.0
package domain

import "errors"

// ErrSidebarOrderStale means that the order was saved again since the revision
// a change was based on.
var ErrSidebarOrderStale = errors.New("the order has changed")

// SidebarOrder is how one user has sorted the sub-channels of a channel.
type SidebarOrder struct {
	IdentityID string
	ParentID   int64
	// ChildIDs are the sorted ones, also those the user can't see now or that
	// are no longer sub-channels of the parent.
	ChildIDs []int64
	// Revision is 0 until an order is saved, and goes up with every save.
	Revision int64
}

// SidebarOrderStore keeps the users' orders of sub-channels.
type SidebarOrderStore interface {
	// ListSidebarOrders returns the saved orders of identityID, or everyone's
	// when it is "".
	ListSidebarOrders(identityID string) ([]SidebarOrder, error)
	// SetSidebarOrder replaces one order and returns its new revision. It returns
	// ErrSidebarOrderStale, changing nothing, unless o.Revision is the saved one.
	SetSidebarOrder(o SidebarOrder) (int64, error)
}
