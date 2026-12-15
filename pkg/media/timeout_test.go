// SPDX-License-Identifier: Apache-2.0

package media

import (
	"math"
	"testing"
	"time"
)

func TestTransferTimeout(t *testing.T) {
	const capBytes = 105 * 60 * 125_000 // 105 minutes at 1 Mbit/s
	tests := []struct {
		name string
		size int64
		want time.Duration
	}{
		{"negative", -1, 15 * time.Minute},
		{"empty", 0, 15 * time.Minute},
		{"one second of data", 125_000, 15*time.Minute + time.Second},
		{"50 MiB", 50 << 20, 15*time.Minute + 419430400*time.Microsecond},
		{"500 MiB", 500 << 20, 15*time.Minute + 4194304*time.Millisecond},
		{"just under the cap", capBytes - 1, 2*time.Hour - 8*time.Microsecond},
		{"at the cap", capBytes, 2 * time.Hour},
		{"1 GiB", 1 << 30, 2 * time.Hour},
		{"no overflow", math.MaxInt64, 2 * time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := TransferTimeout(tt.size); got != tt.want {
				t.Fatalf("TransferTimeout(%d) = %v, want %v", tt.size, got, tt.want)
			}
		})
	}
}
