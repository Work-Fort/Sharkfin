// SPDX-License-Identifier: Apache-2.0
package postgres

import (
	"context"
	"testing"
	"time"
)

func TestPing(t *testing.T) {
	s := newTestStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.Ping(ctx); err != nil {
		t.Fatalf("ping open store: %v", err)
	}
	if err := s.db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := s.Ping(ctx); err == nil {
		t.Fatal("ping on a closed store must fail")
	}
}
