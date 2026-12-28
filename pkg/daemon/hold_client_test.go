// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"errors"
	"net/http"
	"testing"

	flowv1 "github.com/Work-Fort/Proto/gen/go/workfort/flow/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

// stubHolds is a holdClient without any transport.
type stubHolds struct {
	hold     *flowv1.Hold
	created  bool
	conflict *flowv1.HoldConflict
	err      error
	released *flowv1.ReleaseDelegatedHoldRequest
}

func (s *stubHolds) ActiveHold(context.Context, *flowv1.HoldTarget) (*flowv1.ActiveHoldResponse, error) {
	return &flowv1.ActiveHoldResponse{Active: proto.Bool(s.hold != nil), Hold: s.hold}, s.err
}

func (s *stubHolds) Hold(context.Context, string) (*flowv1.Hold, error) { return s.hold, s.err }

func (s *stubHolds) CreateHold(context.Context, *flowv1.CreateDelegatedHoldRequest) (*flowv1.Hold, bool, error) {
	return s.hold, s.created, s.err
}

func (s *stubHolds) ReleaseHold(_ context.Context, req *flowv1.ReleaseDelegatedHoldRequest) (*flowv1.Hold, *flowv1.HoldConflict, error) {
	s.released = req
	if s.conflict != nil {
		return nil, s.conflict, nil
	}
	return s.hold, nil, s.err
}

// The handlers work with any holdClient, and check its answers themselves.
func TestAgentHoldHandlersUseThePort(t *testing.T) {
	stub := &stubHolds{}
	fx := newHoldsFixture(t, func(c *ServerConfig) { c.holds = stub })
	require.Contains(t, fx.permissions(t, "kaz"), permAgentHold)

	elsewhere := testHold("holding", 1)
	elsewhere.Target.Id = "wkr_other"
	noID := testHold("holding", 1)
	noID.HoldId = ""

	get := func() int { return fx.do("kaz", http.MethodGet, holdQuery(fx.work), "").Code }
	create := func() int { return fx.do("kaz", http.MethodPost, "/api/v1/agent-holds", holdBody(fx.work)).Code }
	release := func() int {
		return fx.do("kaz", http.MethodPost, "/api/v1/agent-holds/hld_1/release", releaseBody(fx.work, 1)).Code
	}
	for _, tc := range []struct {
		name                 string
		stub                 stubHolds
		get, create, release int
	}{
		{"new or active", stubHolds{hold: testHold("holding", 1), created: true}, 200, 201, 200},
		{"already open", stubHolds{hold: testHold("holding", 1)}, 200, 200, 200},
		{"other target", stubHolds{hold: elsewhere}, 502, 502, 403},
		{"no hold ID", stubHolds{hold: noID}, 502, 502, 502},
		{"other generation", stubHolds{hold: testHold("holding", 2)}, 200, 200, 502},
		{"conflict", stubHolds{hold: testHold("holding", 1), conflict: &flowv1.HoldConflict{Hold: testHold("holding", 2)}}, 200, 200, 409},
		{"conflict on other target", stubHolds{hold: testHold("holding", 1), conflict: &flowv1.HoldConflict{Hold: elsewhere}}, 200, 200, 502},
		{"refused", stubHolds{err: &flowError{http.StatusTeapot, "no"}}, 418, 418, 418},
		{"internal", stubHolds{err: errors.New("secret detail")}, 500, 500, 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			*stub = tc.stub
			require.Equal(t, tc.get, get())
			require.Equal(t, tc.create, create())
			require.Equal(t, tc.release, release())
			if tc.release == http.StatusForbidden {
				require.Nil(t, stub.released, "a hold on someone else is never released")
			}
		})
	}
}
