// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package up

// #cgo CFLAGS: -I${SRCDIR}/../../c/include
// #cgo LDFLAGS: -L${SRCDIR}/../../c/build -locuup -lpthread -lcrypto -lz
//
// #include "up_api.h"
import "C"

import (
	"fmt"
	"sync"
	"time"
)

type lifecycleKey struct {
	event uint32
	ueID  uint32
}

var lifecycleWaiters = struct {
	sync.Mutex
	m map[lifecycleKey]chan int32
}{m: make(map[lifecycleKey]chan int32)}

func waitForLifecycle(key lifecycleKey, timeout time.Duration, enqueue func() int) error {
	if timeout <= 0 {
		return fmt.Errorf("cuup-runtime: lifecycle timeout must come from configuration")
	}
	result := make(chan int32, 1)
	lifecycleWaiters.Lock()
	if _, exists := lifecycleWaiters.m[key]; exists {
		lifecycleWaiters.Unlock()
		return fmt.Errorf("cuup-runtime: lifecycle operation already pending event=%d ue=%d", key.event, key.ueID)
	}
	lifecycleWaiters.m[key] = result
	lifecycleWaiters.Unlock()

	remove := func() {
		lifecycleWaiters.Lock()
		delete(lifecycleWaiters.m, key)
		lifecycleWaiters.Unlock()
	}
	if rc := enqueue(); rc != 0 {
		remove()
		return fmt.Errorf("cuup-runtime: lifecycle enqueue failed event=%d ue=%d rc=%d", key.event, key.ueID, rc)
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case rc := <-result:
		remove()
		if rc != 0 {
			return fmt.Errorf("cuup-runtime: lifecycle failed event=%d ue=%d rc=%d", key.event, key.ueID, rc)
		}
		return nil
	case <-timer.C:
		remove()
		return fmt.Errorf("cuup-runtime: lifecycle timed out event=%d ue=%d timeout=%s", key.event, key.ueID, timeout)
	}
}

func completeLifecycle(event, ueID uint32, rc int32) {
	key := lifecycleKey{event: event, ueID: ueID}
	lifecycleWaiters.Lock()
	waiter := lifecycleWaiters.m[key]
	lifecycleWaiters.Unlock()
	if waiter != nil {
		select {
		case waiter <- rc:
		default:
		}
	}
}

// SetupUEContext serializes CU-UP UE admission through the existing CP-IPC
// command path and waits for its completion before PDCP/SDAP entities are
// established. The guard duration is local deployment policy supplied by
// the configured E1 bearer-setup timer.
func SetupUEContext(ueID uint32, timeout time.Duration) error {
	return waitForLifecycle(lifecycleKey{event: upLifecycleUESetup, ueID: ueID}, timeout, func() int {
		return int(C.gnb_up_ue_context_setup(C.uint32_t(ueID), nil, 0))
	})
}

// ReleaseUEContext runs after DRB, SDAP and tunnel teardown and waits until
// the C-owned UE slot is no longer visible to the user-plane workers.
func ReleaseUEContext(ueID uint32, timeout time.Duration) error {
	return waitForLifecycle(lifecycleKey{event: upLifecycleUERelease, ueID: ueID}, timeout, func() int {
		return int(C.gnb_up_ue_context_release(C.uint32_t(ueID)))
	})
}
