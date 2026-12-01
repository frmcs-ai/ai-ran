// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package transport

import "time"

// timeNow is a tiny helper so udp.go can set a deadline "right now"
// to unblock a Read without depending on a monotonic clock variable.
func timeNow() time.Time { return time.Now() }
