// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package bridge

import (
	"errors"
	"sync"
	"time"
)

// SDUMode selects the L1 data-path target. The DU build defaults to
// nFAPI when no SDU SDK is wired in. The EdgeQ SDU bundle reaches L1
// directly through its own ASIC SDK and bypasses nFAPI entirely; the
// bridge picks one path on Init and the rest of the code stays
// agnostic.
type SDUMode uint8

const (
	SDUModeNFAPI SDUMode = 0
	SDUModeEdgeQ SDUMode = 1
)

// SDUSDK is the narrow surface the EdgeQ ASIC bundle satisfies. Pass
// a non-nil implementation into RegisterSDU to switch the data path
// off nFAPI and on to the SDK. Methods mirror the nFAPI primitives
// the bridge already calls.
type SDUSDK interface {
	// SendDL queues a downlink TB at the L1 boundary. Implementations
	// must be safe for concurrent use.
	SendDL(ueID uint32, drbID uint8, tb []byte) error

	// HARQFeedback signals an ACK/NACK arrived from L1.
	HARQFeedback(ueID uint32, pid uint8, nack bool) error

	// Heartbeat returns the wall-clock time of the most recent L1
	// liveness signal. Used by Health to drive heartbeat alarms.
	Heartbeat() time.Time

	// Close releases any L1 resources held by the SDK shim.
	Close() error
}

var (
	sduMu  sync.RWMutex
	sduSDK SDUSDK
	sduMd  SDUMode = SDUModeNFAPI
)

// RegisterSDU swaps the bridge into SDU mode using the supplied SDK
// shim. Pass nil to revert to the nFAPI path.
func RegisterSDU(sdk SDUSDK) {
	sduMu.Lock()
	defer sduMu.Unlock()
	sduSDK = sdk
	if sdk == nil {
		sduMd = SDUModeNFAPI
	} else {
		sduMd = SDUModeEdgeQ
	}
}

// CurrentMode returns the active data-path mode.
func CurrentMode() SDUMode {
	sduMu.RLock()
	defer sduMu.RUnlock()
	return sduMd
}

// SDUSendDL routes a DL TB through the active data-path.
// In SDU mode it bypasses nFAPI and calls the SDK directly; otherwise
// it falls back to DLSDU (which goes through PDCP→RLC→MAC→nFAPI).
func SDUSendDL(ueID uint32, drbID, lcid uint8, sdu []byte) error {
	sduMu.RLock()
	sdk := sduSDK
	mode := sduMd
	sduMu.RUnlock()
	if mode == SDUModeEdgeQ && sdk != nil {
		return sdk.SendDL(ueID, drbID, sdu)
	}
	return DLSDU(ueID, drbID, lcid, sdu)
}

// SDUHARQFeedback routes a HARQ ACK/NACK through the active path.
func SDUHARQFeedback(ueID uint32, pid uint8, nack bool) error {
	sduMu.RLock()
	sdk := sduSDK
	mode := sduMd
	sduMu.RUnlock()
	if mode == SDUModeEdgeQ && sdk != nil {
		return sdk.HARQFeedback(ueID, pid, nack)
	}
	return HARQFeedback(ueID, pid, nack)
}

// SDUHeartbeatNow records that the L1 (SDU or nFAPI) just produced a
// liveness signal. Wired to the existing Health tracker so the
// no-heartbeat alarm fires identically on either path.
func SDUHeartbeatNow(h *Health) {
	if h != nil {
		h.HeartbeatNow()
	}
}

// SDUClose releases the SDU SDK if registered.
func SDUClose() error {
	sduMu.Lock()
	defer sduMu.Unlock()
	if sduSDK == nil {
		return nil
	}
	err := sduSDK.Close()
	sduSDK = nil
	sduMd = SDUModeNFAPI
	return err
}

// ErrSDUNotRegistered is returned when SDU-specific operations are
// invoked but no SDK has been registered.
var ErrSDUNotRegistered = errors.New("bridge: SDU SDK not registered")
