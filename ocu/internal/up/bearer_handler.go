// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package up

import (
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/e1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/pdcp"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/sdap"
)

// BearerHandler is the default e1ap.CUUPHandler implementation
// ocu-up registers on the E1AP Manager. On each E1 Bearer Context
// procedure it talks to the C user-plane via the typed cgo wrappers
// in this package and ocu/internal/{pdcp,sdap}.
//
// The handler is intentionally thin — it owns the CU-UP-side UE-ID
// allocator and a per-CU-CP/CU-UP TEID bookkeeping map. Per-bearer
// PDCP/SDAP/TEID lifecycle the application drives on top of this
// handler can pass the resolved IDs back to E1AP for the
// BearerContextSetupResponse IEs.
type BearerHandler struct {
	nextCUUP atomic.Uint32

	mu      sync.Mutex
	bearers map[bearerKey]*BearerState

	// Counters is an optional runtime counter feed updated on every
	// Bearer Context lifecycle event. Nil → no-op (kept that way
	// for tests so callers don't need to construct one).
	Counters *Counters

	// Log is the shared structured sink. Nil keeps unit tests silent.
	Log logpkg.Logger

	// F1UAddr / N3Addr are the transport addresses of the local
	// F1-U and NG-U (N3) GTP-U endpoints (4B IPv4 / 16B IPv6),
	// set by main from config. When F1UAddr is non-nil the handler
	// allocates per-DRB F1-U UL TEIDs at Bearer Context Setup and
	// reports them via F1UTunnels (e1ap.TunnelReporter) so the
	// CU-CP can complete the E1→F1 DRB-setup handoff.
	F1UAddr     []byte
	F1UPeerPort uint16
	N3Addr      []byte
	N3PeerPort  uint16

	// AllocTEIDFn overrides the C-runtime TEID allocator in tests.
	// Nil → AllocTEID (cgo).
	AllocTEIDFn             func(ueID uint32, drbID uint8) uint32
	BindRemoteTEIDFn        func(localTEID, remoteTEID uint32, remoteAddr string, remotePort uint16) error
	ReleaseTEIDFn           func(localTEID uint32) error
	SetTEIDQFIFn            func(localTEID uint32, qfi uint8) error
	PDCPEstablishFn         func(ueID uint32, rbID uint8, cfg pdcp.Config) error
	PDCPReleaseFn           func(ueID uint32, rbID uint8) error
	SDAPEstablishFn         func(ueID uint32, cfg sdap.Config) error
	SDAPMapQFIFn            func(ueID, pduSessionID uint32, qfi, drbID uint8) ([]byte, error)
	SDAPReleaseFn           func(ueID uint32, pduSessionID uint32) error
	UEContextSetupFn        func(ueID uint32, timeout time.Duration) error
	UEContextReleaseFn      func(ueID uint32, timeout time.Duration) error
	SetupLifecycleTimeout   time.Duration
	ReleaseLifecycleTimeout time.Duration
}

type bearerKey struct {
	CUCP uint32 // GNB-CU-CP UE E1AP ID
	CUUP uint32 // GNB-CU-UP UE E1AP ID
}

// BearerState tracks the per-bearer TEIDs and entity bindings the
// CU-UP side maintains. Populated lazily as the application allocates.
type BearerState struct {
	CUCP          uint32
	CUUP          uint32
	F1UTEIDs      []uint32 // allocated local F1-U TEIDs
	NGDLTEIDs     []uint32
	Tunnels       []e1ap.F1UTunnel
	DRBIDs        []uint8
	PDUSessionIDs []uint32
}

// NewBearerHandler constructs an unstarted handler.
func NewBearerHandler() *BearerHandler {
	return &BearerHandler{
		bearers: make(map[bearerKey]*BearerState),
	}
}

// allocCUUP returns a fresh, monotonically increasing CU-UP UE E1AP
// ID. Wraps at 2^32-1.
func (h *BearerHandler) allocCUUP() uint32 {
	return h.nextCUUP.Add(1)
}

// OnBearerContextSetup runs on receipt of E1 Bearer Context Setup
// Request. Allocates a CU-UP UE-ID, admits the bearer and — when
// the F1-U endpoint address is configured — allocates the default
// DRB's F1-U UL TEID plus the session's NG-U DL TEID from the C
// runtime so the BearerContextSetupResponse can carry real tunnels
// (§9.3.3.2; drb_id 0 is reserved for the NG-U session tunnel in
// the shared TEID demux table).
func (h *BearerHandler) OnBearerContextSetup(cucp e1ap.UEID, setup e1ap.BearerSetupRequest) (e1ap.UEID, bool) {
	if len(setup.DRBs) == 0 || h.F1UAddr == nil || h.N3Addr == nil || h.N3PeerPort == 0 {
		if h.Log != nil {
			h.Log.Errorf("[cuup] bearer setup rejected cu_cp_ue_e1ap_id=%d: explicit DRB mapping and F1-U/N3 endpoints are required", cucp)
		}
		return 0, false
	}
	cuup := h.allocCUUP()
	if cuup == 0 {
		if h.Log != nil {
			h.Log.Errorf("[cuup] bearer setup rejected cu_cp_ue_e1ap_id=%d: CU-UP UE ID space exhausted", cucp)
		}
		return 0, false
	}
	st := &BearerState{
		CUCP: uint32(cucp),
		CUUP: cuup,
	}
	ueCreated := false
	alloc := h.AllocTEIDFn
	if alloc == nil {
		alloc = AllocTEID
	}
	bindRemote := h.BindRemoteTEIDFn
	if bindRemote == nil {
		bindRemote = BindRemoteTEID
	}
	release := h.ReleaseTEIDFn
	if release == nil {
		release = ReleaseTEID
	}
	ngBySession := make(map[uint8]uint32)
	cleanup := func() {
		for _, teid := range append(append([]uint32(nil), st.F1UTEIDs...), st.NGDLTEIDs...) {
			_ = release(teid)
		}
		pdcpRelease := h.PDCPReleaseFn
		if pdcpRelease == nil {
			pdcpRelease = pdcp.Release
		}
		for _, drb := range st.DRBIDs {
			_ = pdcpRelease(cuup, drb)
		}
		sdapRelease := h.SDAPReleaseFn
		if sdapRelease == nil {
			sdapRelease = sdap.Release
		}
		for _, session := range st.PDUSessionIDs {
			_ = sdapRelease(cuup, session)
		}
		if ueCreated {
			releaseUE := h.UEContextReleaseFn
			if releaseUE == nil {
				releaseUE = ReleaseUEContext
			}
			_ = releaseUE(cuup, h.ReleaseLifecycleTimeout)
			ueCreated = false
		}
	}
	if setup.Security.CipherAlgorithm != uint8(pdcp.NEA0) && setup.Security.CipherAlgorithm != uint8(pdcp.NEA2) {
		h.bearerLog(uint32(cucp), cuup, 0, 0).Errorf("[cuup] bearer setup rejected: unsupported E1 cipher algorithm=%d", setup.Security.CipherAlgorithm)
		return 0, false
	}
	if setup.Security.IntegrityPresent && setup.Security.IntegrityAlgorithm != uint8(pdcp.NIA0) && setup.Security.IntegrityAlgorithm != uint8(pdcp.NIA2) {
		h.bearerLog(uint32(cucp), cuup, 0, 0).Errorf("[cuup] bearer setup rejected: unsupported E1 integrity algorithm=%d", setup.Security.IntegrityAlgorithm)
		return 0, false
	}
	setupUE := h.UEContextSetupFn
	if setupUE == nil {
		setupUE = SetupUEContext
	}
	if err := setupUE(cuup, h.SetupLifecycleTimeout); err != nil {
		h.bearerLog(uint32(cucp), cuup, 0, 0).Errorf("[cuup] C UE context setup failed before bearer admission: %v", err)
		return 0, false
	}
	ueCreated = true
	pdcpEstablish := h.PDCPEstablishFn
	if pdcpEstablish == nil {
		pdcpEstablish = pdcp.Establish
	}
	sdapEstablish := h.SDAPEstablishFn
	if sdapEstablish == nil {
		sdapEstablish = sdap.Establish
	}
	sdapMap := h.SDAPMapQFIFn
	if sdapMap == nil {
		sdapMap = sdap.SetULMapping
	}
	setQFI := h.SetTEIDQFIFn
	if setQFI == nil {
		setQFI = SetTEIDQFI
	}
	sessionDRBs := make(map[uint8][]sdap.DRBConfig)
	for _, requested := range setup.DRBs {
		if requested.PDCPSNSizeUL != requested.PDCPSNSizeDL || (requested.PDCPSNSizeUL != 12 && requested.PDCPSNSizeUL != 18) {
			cleanup()
			h.bearerLog(uint32(cucp), cuup, requested.DRBID, requested.PDUSessionID).Errorf("[cuup] bearer setup rejected: local PDCP runtime requires equal 12- or 18-bit UL/DL SN sizes")
			return 0, false
		}
		var rlcMode pdcp.RLCMode
		switch requested.RLCMode {
		case 0:
			rlcMode = pdcp.RLCAM
		case 1:
			rlcMode = pdcp.RLCUM
		default:
			cleanup()
			return 0, false
		}
		integrity := pdcp.NIA0
		if setup.Security.IntegrityPresent {
			integrity = pdcp.IntegAlg(setup.Security.IntegrityAlgorithm)
		}
		// The CU-UP entity transmits downlink and receives uplink, so its
		// transmit flow is DL (DirectionUL false); the C entity applies
		// TS 33.501 D.2.1.1 ("0 for uplink and 1 for downlink") per leg.
		// It used to be established with DirectionUL true, which
		// ciphered/integrity-protected the downlink with DIRECTION 0.
		pcfg := pdcp.Config{RBType: pdcp.RBDRB, RLCMode: rlcMode, SNSize: pdcp.SNSize(requested.PDCPSNSizeUL), CipherAlg: pdcp.CipherAlg(setup.Security.CipherAlgorithm), CipherKey: setup.Security.EncryptionKey, IntegAlg: integrity, IntegKey: setup.Security.IntegrityKey, Bearer: requested.DRBID - 1, DirectionUL: false, DiscardTimerMs: uint64(requested.DiscardTimerMS), TReorderingMs: uint64(requested.TReorderingMS)}
		if err := pdcpEstablish(cuup, requested.DRBID, pcfg); err != nil {
			cleanup()
			h.bearerLog(uint32(cucp), cuup, requested.DRBID, requested.PDUSessionID).Errorf("[cuup] PDCP establish from E1 failed: %v", err)
			return 0, false
		}
		st.DRBIDs = append(st.DRBIDs, requested.DRBID)
		sessionDRBs[requested.PDUSessionID] = append(sessionDRBs[requested.PDUSessionID], sdap.DRBConfig{DRBID: requested.DRBID, DLSDAPHeader: requested.SDAPHeaderDL, ULSDAPHeader: requested.SDAPHeaderUL, DefaultDRB: requested.DefaultDRB})
	}
	for session, drbs := range sessionDRBs {
		if err := sdapEstablish(cuup, sdap.Config{PDUSessionID: uint32(session), DRBs: drbs}); err != nil {
			h.bearerLog(uint32(cucp), cuup, 0, session).Errorf("[cuup] SDAP establish from E1 failed pdu_session=%d drbs=%d: %v", session, len(drbs), err)
			cleanup()
			return 0, false
		}
		st.PDUSessionIDs = append(st.PDUSessionIDs, uint32(session))
		for _, requested := range setup.DRBs {
			if requested.PDUSessionID == session {
				for _, qfi := range requested.QFIs {
					if _, err := sdapMap(cuup, uint32(session), qfi, requested.DRBID); err != nil {
						h.bearerLog(uint32(cucp), cuup, requested.DRBID, session).Errorf("[cuup] SDAP QFI map from E1 failed pdu_session=%d qfi=%d drb=%d: %v", session, qfi, requested.DRBID, err)
						cleanup()
						return 0, false
					}
				}
			}
		}
	}
	for _, requested := range setup.DRBs {
		ng := ngBySession[requested.PDUSessionID]
		if ng == 0 {
			ng = alloc(cuup, 0)
			if ng == TEIDInvalid {
				cleanup()
				h.bearerLog(uint32(cucp), cuup, 0, requested.PDUSessionID).Errorf("[cuup] N3 TEID allocation failed")
				return 0, false
			}
			remote := net.IP(requested.NGULAddr).String()
			if err := bindRemote(ng, requested.NGULTEID, remote, h.N3PeerPort); err != nil {
				_ = release(ng)
				cleanup()
				h.bearerLog(uint32(cucp), cuup, 0, requested.PDUSessionID).Errorf("[cuup] N3 remote tunnel bind failed local_teid=%#x remote_teid=%#x remote_endpoint=%s:%d: %v", ng, requested.NGULTEID, remote, h.N3PeerPort, err)
				return 0, false
			}
			ngBySession[requested.PDUSessionID] = ng
			st.NGDLTEIDs = append(st.NGDLTEIDs, ng)
			h.bearerLog(uint32(cucp), cuup, 0, requested.PDUSessionID).Infof("[cuup] N3 tunnel bound from E1 local_teid=%#x remote_teid=%#x remote_endpoint=%s:%d", ng, requested.NGULTEID, remote, h.N3PeerPort)
		}
		f1 := alloc(cuup, requested.DRBID)
		if f1 == TEIDInvalid {
			cleanup()
			h.bearerLog(uint32(cucp), cuup, requested.DRBID, requested.PDUSessionID).Errorf("[cuup] F1-U TEID allocation failed")
			return 0, false
		}
		st.F1UTEIDs = append(st.F1UTEIDs, f1)
		qfi := uint8(0xff)
		if requested.SDAPHeaderUL || requested.SDAPHeaderDL {
			if len(requested.QFIs) != 1 {
				cleanup()
				h.bearerLog(uint32(cucp), cuup, requested.DRBID, requested.PDUSessionID).Errorf("[cuup] configured SDAP-header data path requires exactly one QFI per DRB, got=%d", len(requested.QFIs))
				return 0, false
			}
			qfi = requested.QFIs[0]
		}
		if err := setQFI(f1, qfi); err != nil {
			cleanup()
			return 0, false
		}
		st.Tunnels = append(st.Tunnels, e1ap.F1UTunnel{
			PDUSessionID:   requested.PDUSessionID,
			DRBID:          requested.DRBID,
			TEID:           f1,
			Addr:           append([]byte(nil), h.F1UAddr...),
			QFIs:           append([]uint8(nil), requested.QFIs...),
			NGDLTEID:       ng,
			NGDLAddr:       append([]byte(nil), h.N3Addr...),
			PDCPSNSizeUL:   requested.PDCPSNSizeUL,
			PDCPSNSizeDL:   requested.PDCPSNSizeDL,
			DiscardTimerMS: requested.DiscardTimerMS,
			TReorderingMS:  requested.TReorderingMS,
			SDAPHeaderUL:   requested.SDAPHeaderUL,
			SDAPHeaderDL:   requested.SDAPHeaderDL,
		})
		h.bearerLog(uint32(cucp), cuup, requested.DRBID, requested.PDUSessionID).Debugf("[cuup] F1-U local tunnel allocated teid=%#x qfis=%d", f1, len(requested.QFIs))
	}
	h.mu.Lock()
	h.bearers[bearerKey{CUCP: uint32(cucp), CUUP: cuup}] = st
	h.mu.Unlock()
	if h.Counters != nil {
		h.Counters.BearersAddedTotal.Add(1)
		h.Counters.BearersActive.Add(1)
	}
	h.bearerLog(uint32(cucp), cuup, 0, 0).Infof("[cuup] bearer context admitted f1u_tunnels=%d n3_tunnels=%d",
		len(st.F1UTEIDs), len(st.NGDLTEIDs))
	return e1ap.UEID(cuup), true
}

// F1UTunnels implements e1ap.TunnelReporter. Every identity is the value
// decoded from the standard E1 request; this path has no fabricated default.
func (h *BearerHandler) F1UTunnels(cucp, cuup e1ap.UEID) []e1ap.F1UTunnel {
	if h.F1UAddr == nil {
		return nil
	}
	h.mu.Lock()
	st := h.bearers[bearerKey{CUCP: uint32(cucp), CUUP: uint32(cuup)}]
	h.mu.Unlock()
	if st == nil || len(st.F1UTEIDs) == 0 {
		return nil
	}
	tunnels := make([]e1ap.F1UTunnel, len(st.Tunnels))
	for i, tunnel := range st.Tunnels {
		tunnels[i] = tunnel
		tunnels[i].Addr = append([]byte(nil), tunnel.Addr...)
		tunnels[i].QFIs = append([]uint8(nil), tunnel.QFIs...)
		tunnels[i].NGDLAddr = append([]byte(nil), tunnel.NGDLAddr...)
	}
	return tunnels
}

// OnBearerContextModification accepts modification when the (cucp,
// cuup) tuple is known.
func (h *BearerHandler) OnBearerContextModification(cucp, cuup e1ap.UEID) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, ok := h.bearers[bearerKey{CUCP: uint32(cucp), CUUP: uint32(cuup)}]
	if ok {
		h.bearerLog(uint32(cucp), uint32(cuup), 0, 0).Debugf("[cuup] bearer context modification accepted")
	} else if h.Log != nil {
		h.bearerLog(uint32(cucp), uint32(cuup), 0, 0).Warnf("[cuup] bearer context modification rejected: unknown E1 UE identity pair")
	}
	return ok
}

func (h *BearerHandler) OnF1DLTunnelUpdate(cucp, cuup e1ap.UEID, tunnels []e1ap.F1DLTunnel) bool {
	if h.F1UPeerPort == 0 || len(tunnels) == 0 {
		return false
	}
	h.mu.Lock()
	st := h.bearers[bearerKey{CUCP: uint32(cucp), CUUP: uint32(cuup)}]
	h.mu.Unlock()
	if st == nil {
		return false
	}
	bind := h.BindRemoteTEIDFn
	if bind == nil {
		bind = BindRemoteTEID
	}
	for _, remote := range tunnels {
		var local uint32
		for i, configured := range st.Tunnels {
			if configured.PDUSessionID == remote.PDUSessionID && configured.DRBID == remote.DRBID && i < len(st.F1UTEIDs) {
				local = st.F1UTEIDs[i]
				break
			}
		}
		if local == 0 {
			return false
		}
		peer := net.IP(remote.Addr).String()
		if err := bind(local, remote.TEID, peer, h.F1UPeerPort); err != nil {
			h.bearerLog(uint32(cucp), uint32(cuup), remote.DRBID, remote.PDUSessionID).Errorf("[cuup] DU downlink F1-U tunnel bind failed local_teid=%#x remote=%s:%d/%#x: %v", local, peer, h.F1UPeerPort, remote.TEID, err)
			return false
		}
		h.bearerLog(uint32(cucp), uint32(cuup), remote.DRBID, remote.PDUSessionID).Infof("[cuup] DU downlink F1-U tunnel bound local_teid=%#x remote=%s:%d remote_teid=%#x", local, peer, h.F1UPeerPort, remote.TEID)
	}
	return true
}

// OnBearerContextRelease tears the bearer down: releases every TEID
// the application allocated through AddF1UTEID then drops the
// bookkeeping entry.
func (h *BearerHandler) OnBearerContextRelease(cucp, cuup e1ap.UEID) {
	h.mu.Lock()
	st := h.bearers[bearerKey{CUCP: uint32(cucp), CUUP: uint32(cuup)}]
	delete(h.bearers, bearerKey{CUCP: uint32(cucp), CUUP: uint32(cuup)})
	h.mu.Unlock()
	if st == nil {
		if h.Log != nil {
			h.bearerLog(uint32(cucp), uint32(cuup), 0, 0).Warnf("[cuup] bearer release ignored: unknown E1 UE identity pair")
		}
		return
	}
	if h.Counters != nil {
		h.Counters.BearersReleasedTotal.Add(1)
		// Active is decremented only when we actually had it.
		if cur := h.Counters.BearersActive.Load(); cur > 0 {
			h.Counters.BearersActive.Add(^uint64(0)) // -1
		}
	}
	pdcpRelease := h.PDCPReleaseFn
	if pdcpRelease == nil {
		pdcpRelease = pdcp.Release
	}
	for _, drb := range st.DRBIDs {
		if err := pdcpRelease(st.CUUP, drb); err != nil {
			h.bearerLog(st.CUCP, st.CUUP, drb, 0).Errorf("[cuup] PDCP release failed: %v", err)
		}
	}
	sdapRelease := h.SDAPReleaseFn
	if sdapRelease == nil {
		sdapRelease = sdap.Release
	}
	for _, session := range st.PDUSessionIDs {
		if err := sdapRelease(st.CUUP, session); err != nil {
			h.bearerLog(st.CUCP, st.CUUP, 0, uint8(session)).Errorf("[cuup] SDAP release failed: %v", err)
		}
	}
	for _, t := range st.F1UTEIDs {
		release := h.ReleaseTEIDFn
		if release == nil {
			release = ReleaseTEID
		}
		if err := release(t); err != nil {
			h.bearerLog(st.CUCP, st.CUUP, 0, 0).Errorf("[cuup] F1-U TEID release failed teid=%#x: %v", t, err)
		} else {
			h.bearerLog(st.CUCP, st.CUUP, 0, 0).Debugf("[cuup] F1-U TEID released teid=%#x", t)
		}
	}
	for _, t := range st.NGDLTEIDs {
		release := h.ReleaseTEIDFn
		if release == nil {
			release = ReleaseTEID
		}
		if err := release(t); err != nil {
			h.bearerLog(st.CUCP, st.CUUP, 0, 0).Errorf("[cuup] N3 TEID release failed teid=%#x: %v", t, err)
		}
	}
	releaseUE := h.UEContextReleaseFn
	if releaseUE == nil {
		releaseUE = ReleaseUEContext
	}
	if err := releaseUE(st.CUUP, h.ReleaseLifecycleTimeout); err != nil {
		h.bearerLog(st.CUCP, st.CUUP, 0, 0).Errorf("[cuup] C UE context release failed: %v", err)
	}
	h.bearerLog(st.CUCP, st.CUUP, 0, 0).Infof("[cuup] bearer context released f1u_tunnels=%d n3_tunnels=%d",
		len(st.F1UTEIDs), len(st.NGDLTEIDs))
}

// Bearer returns the BearerState for (cucp, cuup), or nil.
func (h *BearerHandler) Bearer(cucpID, cuupID uint32) *BearerState {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.bearers[bearerKey{CUCP: cucpID, CUUP: cuupID}]
}

// BearerRef identifies one live bearer for the counter-check
// reporter: the E1 UE ID pair plus the session/DRB identities in use.
type BearerRef struct {
	CUCP uint32
	CUUP uint32
	DRBs []DRBRef
}

type DRBRef struct {
	PDUSessionID uint8
	DRBID        uint8
}

// SnapshotBearers lists live, explicitly admitted session/DRB mappings.
func (h *BearerHandler) SnapshotBearers() []BearerRef {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]BearerRef, 0, len(h.bearers))
	for _, st := range h.bearers {
		ref := BearerRef{CUCP: st.CUCP, CUUP: st.CUUP}
		for _, tunnel := range st.Tunnels {
			ref.DRBs = append(ref.DRBs, DRBRef{PDUSessionID: tunnel.PDUSessionID, DRBID: tunnel.DRBID})
		}
		out = append(out, ref)
	}
	return out
}

// AddF1UTEID records a local F1-U TEID allocated for this bearer so
// OnBearerContextRelease can later return it to the C TEID table.
func (h *BearerHandler) AddF1UTEID(cucpID, cuupID, localTEID uint32) {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.bearers[bearerKey{CUCP: cucpID, CUUP: cuupID}]
	if st == nil {
		if h.Log != nil {
			h.bearerLog(cucpID, cuupID, 0, 0).Warnf("[cuup] F1-U TEID not recorded: unknown bearer local_teid=%#x", localTEID)
		}
		return
	}
	st.F1UTEIDs = append(st.F1UTEIDs, localTEID)
	h.bearerLog(cucpID, cuupID, uint8(len(st.F1UTEIDs)), 0).Debugf("[cuup] F1-U TEID recorded local_teid=%#x", localTEID)
}

func (h *BearerHandler) bearerLog(cucp, cuup uint32, drb, session uint8) logpkg.Logger {
	if h.Log == nil {
		return logpkg.Discard()
	}
	kv := []any{
		"cu_cp_ue_e1ap_id", fmt.Sprint(cucp),
		"cu_up_ue_e1ap_id", fmt.Sprint(cuup),
	}
	base := logpkg.Module(h.Log, "cuup.bearer").With(kv...)
	ctx := logpkg.EventContext{UEID: fmt.Sprintf("cuup-%d", cuup)}
	if drb != 0 {
		ctx.DRBID = &drb
	}
	if session != 0 {
		ctx.PDUSessionID = &session
	}
	child, err := logpkg.WithContext(base, ctx)
	if err != nil {
		h.Log.Errorf("[cuup] build bearer log context: %v", err)
		return base
	}
	return child
}
