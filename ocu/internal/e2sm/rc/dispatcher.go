// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rc

// Control-action dispatch for the locally generated E2SM-RC schema.
//
// Spec reference: O-RAN.WG3.TS.E2SM-RC-R004-v09.00 §8 + §9
// (Control Service Styles + Control Actions).
//
// Styles implemented:
//   Style 2 — QoS Flow / Bearer mapping (no-op today; logs)
//   Style 3 — Connected-Mode Mobility (HandoverRequest trigger)
//
// Unsupported styles and unwired actions are rejected. A successful
// acknowledgement means the requested control was handed to its owner.

// Style numbers per O-RAN.WG3 E2SM-RC §8 RIC Control Service
// Styles registry.
const (
	StyleRadioBearer        = 1
	StyleQoSFlowMapping     = 2
	StyleConnectedMobility  = 3
	StyleRadioAccessControl = 4
	StyleDualConnectivity   = 5
	StyleCarrierAggregation = 6
	StyleIdleModeMobility   = 7
	StyleUEInfoCollection   = 8
)

// RAN parameter IDs we look for in Style-3 mobility control —
// values are not standardized but follow O-RAN reference E2SM-RC
// conformance test fixtures.
const (
	ParamTargetCellID  = 1
	ParamTargetGNBID   = 2
	ParamHandoverCause = 3
	ParamTarget5QI     = 4
	ParamTargetSliceID = 5
	// When set non-zero, the dispatcher routes to
	// MobilityController.TriggerCHOPrep instead of TriggerHandover.
	// Allows the RIC to request §5.3.5.13 Conditional Handover prep
	// in addition to plain §8.2 handover.
	ParamCHOPrepRequested = 6
	// Optional list of peer-name OctetStrings; one per CHO candidate.
	// Each candidate becomes a cho.Target — multi-candidate prep
	// for URLLC fast-failover.
	ParamCHOPeerNames = 7
)

// MobilityController is the upper-layer surface the dispatcher
// drives for Style-3 (Connected Mobility) control actions. The
// orchestrator implements this — it has the cross-protocol UE
// table needed to translate an RC UE ID into XnAP/F1AP IDs and
// invoke the TS 38.423 clause 8.2 XnAP handover FSM.
type MobilityController interface {
	// TriggerHandover commands a handover for the UE identified
	// by xnUEID (Source-NG-RAN-node UE XnAP ID, populated by the
	// CU when the UE was admitted). targetGNBID is the destination
	// gNB-ID parameter; cause indicates the RIC's intent
	// (e.g. "load-balance", "URLLC-fast-failover").
	TriggerHandover(xnUEID int64, targetGNBID int64, cause string) error

	// TriggerCHOPrep commands §5.3.5.13 Conditional Handover prep
	// across the supplied candidate peers. The orchestrator
	// translates each peer name into a cho.Target and invokes
	// cho.Manager.Prepare; subsequent §8.2.8 HandoverSuccess
	// PDUs from any candidate close the loop.
	//
	// peerNames is the OctetStr list the RIC supplies
	// in ParamCHOPeerNames (comma-separated or single-value).
	TriggerCHOPrep(xnUEID int64, peerNames []string, cause string) error
}

// QoSController is the upper-layer surface for Style-2 (QoS Flow
// mapping) actions. The error is returned as RIC Control Failure.
type QoSController interface {
	ModifyFlowQoS(ueXnID int64, qfi uint8, fiveQI uint8) error
}

// SetMobilityController binds a mobility controller. Safe to call
// before any Control Request arrives.
func (h *Handler) SetMobilityController(mc MobilityController) {
	h.mu.Lock()
	h.mobility = mc
	h.mu.Unlock()
}

// SetQoSController binds a QoS controller.
func (h *Handler) SetQoSController(qc QoSController) {
	h.mu.Lock()
	h.qos = qc
	h.mu.Unlock()
}

// SetCounters installs counter observers — used by main.go to bump
// cpcounters per-style.
func (h *Handler) SetCounters(c Counters) {
	h.mu.Lock()
	h.counters = c
	h.mu.Unlock()
}

// Counters is the upper-layer observer for RC control events.
type Counters struct {
	ControlReceived        func(style int64)
	ControlAcked           func(style int64)
	ControlRejected        func(style int64, reason string)
	HandoverTriggered      func()
	QoSModificationApplied func()
	CHOPrepRequested       func() // TS 38.331 clause 5.3.5.13 preparation
}

// dispatch decodes the header + message and invokes the matching
// action. Called from OnControl when the encoded payloads are
// non-empty.
func (h *Handler) dispatch(hdrBytes, msgBytes []byte) bool {
	hdr, err := DecodeControlHeader(hdrBytes)
	if err != nil {
		h.bumpReject(0, "header-decode-failed")
		return false
	}
	params, err := DecodeControlMessage(msgBytes)
	if err != nil {
		h.bumpReject(hdr.StyleType, "message-decode-failed")
		return false
	}
	h.bumpReceived(hdr.StyleType)
	switch hdr.StyleType {
	case StyleConnectedMobility:
		return h.dispatchMobility(hdr, params)
	case StyleQoSFlowMapping:
		return h.dispatchQoS(hdr, params)
	}
	h.bumpReject(hdr.StyleType, "unsupported-style")
	return false
}

func (h *Handler) dispatchMobility(hdr Header, params map[int64]ParamValue) bool {
	h.mu.RLock()
	mc := h.mobility
	cnt := h.counters
	h.mu.RUnlock()
	if mc == nil {
		h.bumpReject(hdr.StyleType, "mobility-controller-unavailable")
		return false
	}
	// Route to TS 38.331 clause 5.3.5.13 CHO preparation when requested.
	if v, ok := params[ParamCHOPrepRequested]; ok && v.HasInteger && v.Integer != 0 {
		peers := parsePeerNames(params[ParamCHOPeerNames].OctetStr)
		if len(peers) == 0 {
			h.bumpReject(hdr.StyleType, "cho-peers-required")
			return false
		}
		cause := "rc-style3-cho"
		if cv, ok := params[ParamHandoverCause]; ok && len(cv.OctetStr) > 0 {
			cause = string(cv.OctetStr)
		}
		if err := mc.TriggerCHOPrep(hdr.XnUEID, peers, cause); err != nil {
			h.bumpReject(hdr.StyleType, "cho-preparation-failed")
			return false
		}
		if cnt.CHOPrepRequested != nil {
			cnt.CHOPrepRequested()
		}
		h.bumpAcked(hdr.StyleType)
		return true
	}
	v, ok := params[ParamTargetGNBID]
	if !ok || !v.HasInteger || v.Integer <= 0 {
		h.bumpReject(hdr.StyleType, "target-gnb-id-required")
		return false
	}
	targetGNBID := v.Integer
	cause := "rc-style3"
	if v, ok := params[ParamHandoverCause]; ok && len(v.OctetStr) > 0 {
		cause = string(v.OctetStr)
	}
	if err := mc.TriggerHandover(hdr.XnUEID, targetGNBID, cause); err != nil {
		h.bumpReject(hdr.StyleType, "handover-trigger-failed")
		return false
	}
	if cnt.HandoverTriggered != nil {
		cnt.HandoverTriggered()
	}
	h.bumpAcked(hdr.StyleType)
	return true
}

func (h *Handler) dispatchQoS(hdr Header, params map[int64]ParamValue) bool {
	h.mu.RLock()
	qc := h.qos
	cnt := h.counters
	h.mu.RUnlock()
	if qc == nil {
		h.bumpReject(hdr.StyleType, "qos-controller-unavailable")
		return false
	}
	qfiParam, ok := params[ParamTargetCellID]
	if !ok || !qfiParam.HasInteger || qfiParam.Integer < 1 || qfiParam.Integer > 63 {
		h.bumpReject(hdr.StyleType, "qfi-required")
		return false
	}
	fiveQIParam, ok := params[ParamTarget5QI]
	if !ok || !fiveQIParam.HasInteger || fiveQIParam.Integer < 1 || fiveQIParam.Integer > 255 {
		h.bumpReject(hdr.StyleType, "5qi-required")
		return false
	}
	qfi := uint8(qfiParam.Integer)
	fiveQI := uint8(fiveQIParam.Integer)
	if err := qc.ModifyFlowQoS(hdr.XnUEID, qfi, fiveQI); err != nil {
		h.bumpReject(hdr.StyleType, "qos-modification-failed")
		return false
	}
	if cnt.QoSModificationApplied != nil {
		cnt.QoSModificationApplied()
	}
	h.bumpAcked(hdr.StyleType)
	return true
}

// parsePeerNames splits an OctetStr ParamCHOPeerNames blob into
// per-peer names. The RIC encoding follows a simple convention:
// names separated by commas (no embedded commas in peer names).
// Empty input is returned as nil and rejected by dispatchMobility.
func parsePeerNames(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	out := make([]string, 0, 4)
	start := 0
	for i, c := range b {
		if c == ',' {
			if i > start {
				out = append(out, string(b[start:i]))
			}
			start = i + 1
		}
	}
	if start < len(b) {
		out = append(out, string(b[start:]))
	}
	return out
}

func (h *Handler) bumpReceived(style int64) {
	h.mu.RLock()
	cb := h.counters.ControlReceived
	h.mu.RUnlock()
	if cb != nil {
		cb(style)
	}
}

func (h *Handler) bumpAcked(style int64) {
	h.mu.RLock()
	cb := h.counters.ControlAcked
	h.mu.RUnlock()
	if cb != nil {
		cb(style)
	}
}

func (h *Handler) bumpReject(style int64, reason string) {
	h.mu.RLock()
	cb := h.counters.ControlRejected
	h.mu.RUnlock()
	if cb != nil {
		cb(style, reason)
	}
}
