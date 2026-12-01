// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package bridge

// Flush drains every pending CP→UP event ring entry without
// dispatching it. Used by:
//
//   - the F1AP UE Context Reset handler before re-initialising state,
//   - the orderly shutdown path before Bridge.Shutdown(),
//
// so that callers don't see stale events from the previous epoch.
// Returns the count of events discarded.
func Flush() int {
	const maxIters = 65536
	buf := make([]byte, 16384)
	n := 0
	for i := 0; i < maxIters; i++ {
		if _, ok := drainOne(buf); !ok {
			return n
		}
		n++
	}
	return n
}
