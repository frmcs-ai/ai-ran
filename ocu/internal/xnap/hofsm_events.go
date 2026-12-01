// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xnap

// Event types for the per-UE XnAP handover FSM.
//
// Spec reference: TS 38.423 v19.3.0 §8.2 NG-RAN Mobility Procedures.
//
// Event direction conventions follow the source-gNB perspective —
// the source initiates Handover Preparation toward the target. The
// FSM runs symmetrically: on the source side, Send/Receive Ack/
// Failure; on the target side, Receive/Send Ack/Failure. The
// pkg-level entry point picks which arm to drive based on whether
// the UE is initiated locally or arrived from a peer.
const (
	// §8.2.1 Handover Preparation (source gNB initiates).
	EvHandoverRequestSend     = 1 // we sent HandoverRequest toward target
	EvHandoverRequestRecv     = 2 // we (as target) received HandoverRequest
	EvHandoverRequestAckSend  = 3 // we (as target) sent HandoverRequestAcknowledge
	EvHandoverRequestAckRecv  = 4 // we (as source) received Acknowledge
	EvHandoverRequestFailRecv = 5 // we (as source) received HandoverPreparationFailure
	EvHandoverRequestFailSend = 6 // we (as target) sent HandoverPreparationFailure

	// §8.2.2 SN Status Transfer (source→target).
	EvSNStatusTransferSend = 10
	EvSNStatusTransferRecv = 11

	// §8.2.3 Handover Cancel (source→target).
	EvHandoverCancelSend = 20
	EvHandoverCancelRecv = 21

	// §8.2.8 Handover Success — UE Reconfiguration Complete confirms
	// the UE actually attached at the target side.
	EvHandoverSuccess = 30

	// Timers.
	EvTimerHandoverPrep = 40 // §8.2.1.4 Abnormal Conditions
	EvTimerHandoverExec = 41 // post-Ack but pre-Success guard

	// Transport.
	EvXnAssocLost = 50 // Xn SCTP association dropped mid-handover
)

// HOEventName returns a short label for logs + tests.
func HOEventName(t int) string {
	switch t {
	case EvHandoverRequestSend:
		return "send(HANDOVER REQUEST)"
	case EvHandoverRequestRecv:
		return "HANDOVER REQUEST"
	case EvHandoverRequestAckSend:
		return "send(HANDOVER REQUEST ACK)"
	case EvHandoverRequestAckRecv:
		return "HANDOVER REQUEST ACK"
	case EvHandoverRequestFailRecv:
		return "HANDOVER PREPARATION FAILURE"
	case EvHandoverRequestFailSend:
		return "send(HANDOVER PREPARATION FAILURE)"
	case EvSNStatusTransferSend:
		return "send(SN STATUS TRANSFER)"
	case EvSNStatusTransferRecv:
		return "SN STATUS TRANSFER"
	case EvHandoverCancelSend:
		return "send(HANDOVER CANCEL)"
	case EvHandoverCancelRecv:
		return "HANDOVER CANCEL"
	case EvHandoverSuccess:
		return "HANDOVER SUCCESS"
	case EvTimerHandoverPrep:
		return "T-HandoverPrep-expired"
	case EvTimerHandoverExec:
		return "T-HandoverExec-expired"
	case EvXnAssocLost:
		return "Xn-association-lost"
	}
	return "?"
}
