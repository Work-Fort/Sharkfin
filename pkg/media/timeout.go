// SPDX-License-Identifier: Apache-2.0

package media

import "time"

const (
	// transferBytesPerSecond is the slowest connection transfers are sized
	// for: 1 Mbit/s.
	transferBytesPerSecond = 1_000_000 / 8
	// transferBase is added to the transfer time. For uploads it covers the
	// copy to the storage backend once the file has been received.
	transferBase = 15 * time.Minute
	// MaxTransferTimeout caps TransferTimeout.
	MaxTransferTimeout = 2 * time.Hour
	// ResponseGrace is the extra time left to send a response once
	// TransferTimeout has passed.
	ResponseGrace = time.Minute
)

// TransferTimeout returns how long moving size bytes may take: the time at
// 1 Mbit/s plus 15 minutes, capped at MaxTransferTimeout. The cap means files
// over about 780 MiB need a faster connection.
func TransferTimeout(size int64) time.Duration {
	const maxBytes = int64((MaxTransferTimeout - transferBase) / time.Second * transferBytesPerSecond)
	if size >= maxBytes { // also keeps the multiplication below from overflowing
		return MaxTransferTimeout
	}
	if size < 0 {
		size = 0
	}
	return transferBase + time.Duration(size)*(time.Second/transferBytesPerSecond)
}
