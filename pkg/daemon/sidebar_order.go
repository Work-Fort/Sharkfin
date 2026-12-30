// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"cmp"
	"errors"
	"net/http"
	"slices"
	"strings"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"google.golang.org/protobuf/proto"

	"github.com/Work-Fort/sharkfin/pkg/auth"
	"github.com/Work-Fort/sharkfin/pkg/domain"
)

// None of these names an ID or says why, so that nobody learns about a channel
// they can't see.
var (
	errSidebarRevision = &channelRenameError{status: http.StatusBadRequest, message: "expected_revision is required and can't be negative"}
	errSidebarTwice    = &channelRenameError{status: http.StatusBadRequest, message: "a sub-channel is listed twice"}
	errSidebarParent   = &channelRenameError{status: http.StatusNotFound, message: "channel not found"}
	errSidebarStale    = &channelRenameError{status: http.StatusConflict, message: "the order has changed"}
	errSidebarChild    = &channelRenameError{status: http.StatusBadRequest, message: "a listed channel is not a sub-channel of this channel"}
)

// sidebarView is what a caller sees of the channels and their own orders.
type sidebarView struct {
	// parents are the visible channels by UUID, and children their visible
	// sub-channels in alphabetical order, by the parent's ID.
	parents  map[string]*domain.Channel
	children map[int64][]*domain.Channel
	saved    map[int64]domain.SidebarOrder
}

func (h *RESTHandler) newSidebarView(caller auth.Identity, identity *domain.Identity) (*sidebarView, error) {
	v := &sidebarView{parents: map[string]*domain.Channel{}, children: map[int64][]*domain.Channel{}, saved: map[int64]domain.SidebarOrder{}}
	// Without this permission GET /api/v1/channels lists none.
	if ok, err := (authorizer{h.store, h.policy}).Has(identity.Username, "channel_list"); err != nil || !ok {
		return v, err
	}
	all, err := h.store.ListAllChannelsWithMembership(identity.ID)
	if err != nil {
		return nil, err
	}
	visible := map[int64]bool{}
	for _, ch := range readableChannels(h.store, h.policy, caller, identity.ID, all) {
		if ch.Type != "dm" && !ch.IsArchived() {
			v.parents[ch.UUID] = &ch.Channel
			visible[ch.ID] = true
		}
	}
	for _, ch := range v.parents {
		if ch.ParentID != nil && visible[*ch.ParentID] {
			v.children[*ch.ParentID] = append(v.children[*ch.ParentID], ch)
		}
	}
	for _, children := range v.children {
		slices.SortFunc(children, compareSubChannels)
	}
	orders, err := h.store.ListSidebarOrders(identity.ID)
	if err != nil {
		return nil, err
	}
	for _, o := range orders {
		v.saved[o.ParentID] = o
	}
	return v, nil
}

// compareSubChannels is the alphabetical order of the contract, which every
// client can repeat: byte by byte, with only A-Z read as a-z.
func compareSubChannels(a, b *domain.Channel) int {
	label := func(ch *domain.Channel) string {
		return strings.Map(func(r rune) rune {
			if r >= 'A' && r <= 'Z' {
				return r + ('a' - 'A')
			}
			return r
		}, cmp.Or(ch.DisplayName, ch.Name))
	}
	return cmp.Or(strings.Compare(label(a), label(b)), strings.Compare(a.Name, b.Name), strings.Compare(a.UUID, b.UUID))
}

// order is the caller's order of the parent's children: the sorted ones, then
// the others.
func (v *sidebarView) order(parent *domain.Channel) *sharkfinv1.SidebarOrder {
	saved := v.saved[parent.ID]
	out := &sharkfinv1.SidebarOrder{ParentChannelUuid: parent.UUID, Revision: saved.Revision}
	uuids := map[int64]string{}
	for _, ch := range v.children[parent.ID] {
		uuids[ch.ID] = ch.UUID
	}
	for _, id := range saved.ChildIDs {
		if uuid, ok := uuids[id]; ok {
			out.ChildChannelUuids = append(out.ChildChannelUuids, uuid)
			delete(uuids, id)
		}
	}
	out.SortedCount = int32(len(out.ChildChannelUuids))
	for _, ch := range v.children[parent.ID] {
		if uuid, ok := uuids[ch.ID]; ok {
			out.ChildChannelUuids = append(out.ChildChannelUuids, uuid)
		}
	}
	return out
}

// --- GET /api/v1/me/sidebar-order ---

func (h *RESTHandler) handleGetSidebarOrder(w http.ResponseWriter, r *http.Request) {
	h.servePrivate(w, r, "sidebar order", func(caller auth.Identity, identity *domain.Identity) (proto.Message, error) {
		v, err := h.newSidebarView(caller, identity)
		if err != nil {
			return nil, err
		}
		res := &sharkfinv1.GetSidebarOrderResponse{}
		for _, parent := range v.parents {
			if len(v.children[parent.ID]) > 0 {
				res.Parents = append(res.Parents, v.order(parent))
			}
		}
		slices.SortFunc(res.Parents, func(a, b *sharkfinv1.SidebarOrder) int {
			return strings.Compare(a.ParentChannelUuid, b.ParentChannelUuid)
		})
		return res, nil
	})
}

// --- PUT /api/v1/me/sidebar-order/{parent_channel_id} ---

// handleSetSidebarOrder makes its checks in the order of the contract: the body,
// the parent, the revision, the children.
func (h *RESTHandler) handleSetSidebarOrder(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1 MiB
	h.servePrivate(w, r, "sidebar order", func(caller auth.Identity, identity *domain.Identity) (proto.Message, error) {
		var req sharkfinv1.SetSidebarOrderRequest
		if err := decodeKnownRequest(r.Body, &req); err != nil {
			return nil, &channelRenameError{status: http.StatusBadRequest, message: err.Error()}
		}
		if req.ExpectedRevision == nil || req.GetExpectedRevision() < 0 {
			return nil, errSidebarRevision
		}
		listed := map[string]bool{}
		for _, uuid := range req.GetChildChannelUuids() {
			if listed[uuid] {
				return nil, errSidebarTwice
			}
			listed[uuid] = true
		}
		v, err := h.newSidebarView(caller, identity)
		if err != nil {
			return nil, err
		}
		parent := v.parents[r.PathValue("parent_channel_id")]
		if parent == nil {
			return nil, errSidebarParent
		}
		if v.saved[parent.ID].Revision != req.GetExpectedRevision() {
			return nil, errSidebarStale
		}
		ids := map[string]int64{}
		for _, ch := range v.children[parent.ID] {
			ids[ch.UUID] = ch.ID
		}
		o := domain.SidebarOrder{IdentityID: identity.ID, ParentID: parent.ID, Revision: req.GetExpectedRevision()}
		for _, uuid := range req.GetChildChannelUuids() {
			id, ok := ids[uuid]
			if !ok {
				return nil, errSidebarChild
			}
			o.ChildIDs = append(o.ChildIDs, id)
		}
		o.Revision, err = h.store.SetSidebarOrder(o)
		if errors.Is(err, domain.ErrSidebarOrderStale) {
			return nil, errSidebarStale // another request was faster
		}
		if err != nil {
			return nil, err
		}
		v.saved[parent.ID] = o
		return v.order(parent), nil
	})
}
