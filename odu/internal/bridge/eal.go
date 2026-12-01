// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package bridge

// #include <stdlib.h>
// #include "common/gnb_eal.h"
import "C"

import (
	"fmt"
	"strconv"
	"strings"
	"unsafe"
)

// EALConfig carries the knobs gnb_eal_init consumes. Zero values map
// to DPDK defaults. Ignored entirely when the C side was built
// without -DGNB_USE_DPDK — gnb_eal_init becomes a no-op and
// gnb_eal_is_running stays 0.
type EALConfig struct {
	// Lcores DPDK should treat as usable. Empty = derive from Config.HotCores.
	Lcores []int
	// SocketMemMB per NUMA node, e.g. [1024, 1024] for a 2-socket host.
	SocketMemMB []int
	// HugeDir defaults to "" (/dev/hugepages).
	HugeDir string
	// FilePrefix so multiple gNB processes can share one host.
	FilePrefix string
}

// InitEAL forwards to gnb_eal_init. Returns nil on the non-DPDK
// build (stub returns 0) so the caller doesn't have to branch.
func InitEAL(cfg EALConfig) error {
	cLcores := C.CString(joinInts(cfg.Lcores, ","))
	cMem := C.CString(joinInts(cfg.SocketMemMB, ","))
	cHuge := C.CString(cfg.HugeDir)
	cPrefix := C.CString(cfg.FilePrefix)
	defer C.free(unsafe.Pointer(cLcores))
	defer C.free(unsafe.Pointer(cMem))
	defer C.free(unsafe.Pointer(cHuge))
	defer C.free(unsafe.Pointer(cPrefix))

	cCfg := C.struct_gnb_eal_config{
		lcores:      cLcores,
		socket_mem:  cMem,
		huge_dir:    cHuge,
		file_prefix: cPrefix,
	}
	rc := C.gnb_eal_init(&cCfg)
	if rc != 0 {
		return fmt.Errorf("gnb_eal_init: errno=%d", int(rc))
	}
	return nil
}

// ShutdownEAL calls gnb_eal_shutdown. Safe to call without a matching
// InitEAL.
func ShutdownEAL() { C.gnb_eal_shutdown() }

// EALRunning reports whether the EAL came up. False means either we
// haven't called InitEAL yet, or the C side was built without DPDK.
func EALRunning() bool { return C.gnb_eal_is_running() != 0 }

// joinInts serialises a slice of ints with the supplied separator.
// Helper used for the --lcores / --socket-mem arguments.
func joinInts(vs []int, sep string) string {
	if len(vs) == 0 {
		return ""
	}
	parts := make([]string, len(vs))
	for i, v := range vs {
		parts[i] = strconv.Itoa(v)
	}
	return strings.Join(parts, sep)
}
