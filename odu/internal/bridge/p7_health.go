// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package bridge

// #include "up_api.h"
import "C"

// P7Liveness reports actual OAI SLOT.indication reception, not capture status.
func P7Liveness() (uint64, int64) {
	var count C.uint64_t
	var age C.int64_t
	if C.gnb_up_p7_liveness(&count, &age) != 0 {
		return 0, -1
	}
	return uint64(count), int64(age)
}
