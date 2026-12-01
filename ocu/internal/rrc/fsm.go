// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rrc

import (
	"fmt"

	"github.com/mmt/mmt-studio-gnb/libs/fsm"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

// State is the per-UE RRC state machine.
//
// Spec reference: TS 38.331 v19.3.0 §4.2.1 names exactly three
// states the UE can be in:
//
//   - RRC_IDLE       (§4.2.1 "no RRC connection is established")
//   - RRC_INACTIVE   (§4.2.1 "when an RRC connection has been
//     established" + suspended via §5.3.8.3
//     RRCRelease with suspendConfig)
//   - RRC_CONNECTED  (§4.2.1)
//
// The intermediate "*Sent" states below are this implementation's
// bookkeeping for procedures whose UE response is pending. The
// spec tracks them implicitly via timer state ("while T300 is
// running" / "while T301 is running"); we make them first-class
// so the FSM transition table is explicit. Mapping back to spec
// states:
//
//	StateSetupSent      ∈ RRC_CONNECTED-in-progress (T300 running)
//	StateSecuritySent   ∈ RRC_CONNECTED            (T300 stopped, awaiting SecurityModeComplete)
//	StateReconfigSent   ∈ RRC_CONNECTED            (T304 running iff reconfigurationWithSync)
//	StateReleasing      ∈ RRC_CONNECTED            (RRCRelease sent, awaiting F1 UE Ctx Rel)
//	StateResumeSent     ∈ RRC_INACTIVE             (T319 running)
//	StateReestSent      ∈ RRC_CONNECTED            (T301 running)
type State uint8

const (
	StateIdle         State = iota // §4.2.1 RRC_IDLE
	StateSetupSent                 // §5.3.3 RRC connection establishment; T300 running
	StateSecuritySent              // §5.3.4 Initial AS security activation
	StateReconfigSent              // §5.3.5 RRC reconfiguration; T304 if withSync
	StateReleasing                 // §5.3.8 RRC connection release; awaiting F1 UE Ctx Rel
	StateInactive                  // §4.2.1 RRC_INACTIVE
	StateResumeSent                // §5.3.13 RRC connection resume; T319 running
	StateReestSent                 // §5.3.7 RRC connection re-establishment; T301 running
	StateConnected                 // §4.2.1 RRC_CONNECTED
)

// String implements fsm.State.
func (s State) String() string {
	switch s {
	case StateIdle:
		return "IDLE"
	case StateSetupSent:
		return "SETUP_SENT"
	case StateSecuritySent:
		return "SECURITY_SENT"
	case StateReconfigSent:
		return "RECONFIG_SENT"
	case StateReleasing:
		return "RELEASING"
	case StateInactive:
		return "INACTIVE"
	case StateResumeSent:
		return "RESUME_SENT"
	case StateReestSent:
		return "REEST_SENT"
	case StateConnected:
		return "CONNECTED"
	}
	return fmt.Sprintf("?(%d)", s)
}

// effects is what the FSM calls back into when a transition needs to
// emit a PDU, hand UL NAS up, or signal the upper layer.
//
// All effects must be non-blocking and goroutine-safe. They run on
// the FSM's single goroutine (see libs/fsm doc), so they're already
// serialized with respect to other state transitions for the same
// UE. They MUST NOT call back into the same FSM synchronously — use
// Machine.Send for that, never Machine.Sync from inside an effect.
type effects interface {
	// sendDL ships an encoded RRC PDU down to F1AP DL RRC Message
	// Transfer (TS 38.473 §8.4.2).
	sendDL(ueID uint32, srbID uint8, payload []byte) error

	// emitULNAS hands a UL NAS PDU to NGAP (TS 38.413 §8.6.2.1
	// Uplink NAS Transport).
	emitULNAS(ueID uint32, nasPDU []byte)

	// encodeSetup, encodeSecurity, … return UPER-encoded DL PDUs.
	encodeSetup(ueID uint32) ([]byte, error)
	encodeSecurityCommand(ueID uint32) ([]byte, error)
	encodeReconfiguration(ueID uint32) ([]byte, error)
	encodeRelease(ueID uint32) ([]byte, error)
	encodeResume(ueID uint32) ([]byte, error)
	encodeReestablishment(ueID uint32) ([]byte, error)
}

// Logger is the minimal logging surface for the FSM transition log.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
	Debugf(format string, args ...any)
	With(kv ...any) logpkg.Logger
}

// nopLogger is the test default.
type nopLogger struct{}

func (nopLogger) Infof(string, ...any)      {}
func (nopLogger) Warnf(string, ...any)      {}
func (nopLogger) Errorf(string, ...any)     {}
func (nopLogger) Debugf(string, ...any)     {}
func (nopLogger) With(...any) logpkg.Logger { return logpkg.Discard() }

// newUEMachine builds a fresh per-UE FSM. ueID is captured in the
// closure so timer events and effect calls always know which UE
// they're for.
//
// The Handler is the single source of truth for state transitions.
// Each case quotes the TS 38.331 section that justifies it — keep
// these citations up to date when the FSM grows.
func newUEMachine(ueID uint32, eff effects, tcfg TimerConfig, log Logger) *fsm.Machine {
	if log == nil {
		log = nopLogger{}
	}
	base := logpkg.Module(log, "rrc.fsm")
	if child, err := logpkg.WithContext(base, logpkg.EventContext{CUUEF1APID: &ueID}); err == nil {
		log = child
	} else {
		base.Errorf("[rrc] build FSM UE log context ue_id=%d: %v", ueID, err)
		log = base
	}
	name := fmt.Sprintf("rrc-ue-%d", ueID)
	return fsm.New(name, StateIdle, handler(ueID, eff, tcfg, log), tcfg.FSMQueueEntries)
}

// handler returns the (state, event) → Action function for a single
// UE. It's a closure so the ueID and effects are captured cleanly
// rather than passed via Event.Data on every call.
//
// Each transition spells out the procedure it implements per
// TS 38.331 §5.3.
func handler(ueID uint32, eff effects, tcfg TimerConfig, log Logger) fsm.Handler {
	timerLog := logpkg.Module(log, "rrc.timers")
	securityLog := logpkg.Module(log, "rrc.security")
	mobilityLog := logpkg.Module(log, "rrc.mobility")
	return func(s fsm.State, ev fsm.Event) fsm.Action {
		state, _ := s.(State)
		log.Debugf("[rrc] UE event ue_id=%d state=%s event=%s", ueID, state, EventName(ev.Type))

		switch ev.Type {

		// ─── §5.3.3 RRC connection establishment ────────────────────
		// Spec citations refer to TS 38.331 v19.3.0
		// (specs/3gpp/rrc/ts_138331v190300p__NR-RRC.pdf).
		case EvRRCSetupRequest:
			// §5.3.3.3 Actions related to transmission of
			// RRCSetupRequest message — the UE sends Request, starts
			// T300 (§7.1.1 "Upon transmission of RRCSetupRequest").
			// CU mirror: on receiving Request, encode RRCSetup, send
			// on UL CCCH SRB0, and start a CU-side guard timer with
			// T300 semantics — fall back to IDLE if Complete never
			// arrives.
			if state != StateIdle {
				return fsm.Action{} // pre-existing setup in flight, drop the retry
			}
			pdu, err := eff.encodeSetup(ueID)
			if err != nil {
				log.Errorf("[rrc] encode RRCSetup ue_id=%d: %v", ueID, err)
				return fsm.Action{}
			}
			if err := eff.sendDL(ueID, 0, pdu); err != nil {
				log.Errorf("[rrc] send RRCSetup ue_id=%d srb=0 bytes=%d: %v", ueID, len(pdu), err)
				return fsm.Action{}
			}
			log.Debugf("[rrc] RRCSetup sent ue_id=%d srb=0 bytes=%d timer=T300 duration=%s", ueID, len(pdu), tcfg.t300())
			return fsm.Action{
				Next: StateSetupSent,
				Timers: []fsm.TimerOp{{
					ID: TimerT300, After: tcfg.t300(),
					OnFire: fsm.Event{Type: EvTimerT300},
				}},
			}

		case EvRRCSetupComplete:
			// §7.1.1 T300 "stop: Upon reception of RRCSetup or
			// RRCReject". CU mirror: stop on receiving Complete (the
			// post-Setup confirmation that the UE applied the config).
			if state != StateSetupSent {
				return fsm.Action{}
			}
			// §5.3.3.4 dedicatedNASMessage: the UE's initial NAS message
			// (Registration Request) rides Msg5. Hand it to NGAP as the
			// Initial UE Message so the AMF opens the N2 UE association.
			if nas, ok := ev.Data["nas"].([]byte); ok && len(nas) > 0 {
				eff.emitULNAS(ueID, nas)
			}
			return fsm.Action{
				Next:   StateConnected,
				Timers: []fsm.TimerOp{{ID: TimerT300, Cancel: true}},
			}

		case EvTimerT300:
			// §5.3.3.7 T300 expiry — fall back to RRC_IDLE.
			if state != StateSetupSent {
				return fsm.Action{}
			}
			timerLog.Warnf("[rrc-ue-%d] T300 expired in SETUP_SENT → IDLE (§5.3.3.7)", ueID)
			return fsm.Action{Next: StateIdle}

		// ─── §5.3.4 Initial AS security activation ──────────────────
		case EvSendSecurityMode:
			// §5.3.4.2 Initiation — CU sends SecurityModeCommand
			// (after the NAS security context is established by the
			// AMF; cf. NGAP §8.6 NAS Transport).
			if state != StateConnected {
				return fsm.Action{}
			}
			pdu, err := eff.encodeSecurityCommand(ueID)
			if err != nil {
				securityLog.Errorf("[rrc] encode SecurityModeCommand ue_id=%d: %v", ueID, err)
				return fsm.Action{}
			}
			if err := eff.sendDL(ueID, 1, pdu); err != nil {
				securityLog.Errorf("[rrc] send SecurityModeCommand ue_id=%d srb=1 bytes=%d: %v", ueID, len(pdu), err)
				return fsm.Action{}
			}
			securityLog.Debugf("[rrc] SecurityModeCommand sent ue_id=%d srb=1 bytes=%d", ueID, len(pdu))
			return fsm.Action{Next: StateSecuritySent}

		case EvSecurityModeComplete:
			// §5.3.4.3 — UE sends SecurityModeComplete after passing
			// the integrity protection check on SecurityModeCommand.
			if state != StateSecuritySent {
				return fsm.Action{}
			}
			return fsm.Action{Next: StateConnected}

		case EvSecurityModeFailure:
			// §5.3.4.3 ("submit the SecurityModeFailure message to
			// lower layers for transmission, upon which the procedure
			// ends"). CU-side: release the connection.
			securityLog.Warnf("[rrc-ue-%d] SecurityModeFailure → releasing (§5.3.4.3)", ueID)
			return fsm.Action{Next: StateReleasing}

		// ─── §5.3.5 RRC reconfiguration ─────────────────────────────
		case EvSendReconfiguration:
			// §5.3.5.2 Initiation. T304 only arms when
			// reconfigurationWithSync is included (§5.3.5.3: "start
			// timer T304 for the corresponding SpCell with the timer
			// value set to t304, as included in the
			// reconfigurationWithSync"). The upper layer signals this
			// via Event.Data["withSync"] = bool.
			if state != StateConnected {
				return fsm.Action{}
			}
			pdu, err := eff.encodeReconfiguration(ueID)
			if err != nil {
				mobilityLog.Errorf("[rrc] encode RRCReconfiguration ue_id=%d: %v", ueID, err)
				return fsm.Action{}
			}
			if err := eff.sendDL(ueID, 1, pdu); err != nil {
				mobilityLog.Errorf("[rrc] send RRCReconfiguration ue_id=%d srb=1 bytes=%d: %v", ueID, len(pdu), err)
				return fsm.Action{}
			}
			withSync, _ := ev.Data["withSync"].(bool)
			mobilityLog.Debugf("[rrc] RRCReconfiguration sent ue_id=%d srb=1 bytes=%d with_sync=%t", ueID, len(pdu), withSync)
			if !withSync {
				// No mobility leg — no T304 per §5.3.5.3. UE will
				// reply with RRCReconfigurationComplete; we just
				// wait without a timer.
				return fsm.Action{Next: StateReconfigSent}
			}
			return fsm.Action{
				Next: StateReconfigSent,
				Timers: []fsm.TimerOp{{
					ID: TimerT304, After: tcfg.t304(),
					OnFire: fsm.Event{Type: EvTimerT304},
				}},
			}

		case EvReconfigurationComplete:
			// §7.1.1 T304 stop: "Upon successful completion of random
			// access on the corresponding SpCell" — i.e. the UE has
			// synced to the target cell. From the CU's perspective,
			// receiving RRCReconfigurationComplete is the signal that
			// the procedure succeeded. Cancel T304 (no-op if it
			// wasn't armed because reconfigurationWithSync was absent).
			if state != StateReconfigSent {
				return fsm.Action{}
			}
			return fsm.Action{
				Next:   StateConnected,
				Timers: []fsm.TimerOp{{ID: TimerT304, Cancel: true}},
			}

		case EvTimerT304:
			// §5.3.5.8.3 T304 expiry (Reconfiguration with sync
			// Failure), MCG case: "if T304 of the MCG expires" the UE
			// shall "initiate the connection re-establishment procedure
			// as specified in clause 5.3.7". (§5.3.5.8.2 is Inability
			// to comply with RRCReconfiguration, a different failure.)
			// Send RRCReestablishment and arm T301.
			if state != StateReconfigSent {
				return fsm.Action{}
			}
			timerLog.Warnf("[rrc-ue-%d] T304 expired → REEST_SENT (§5.3.5.8.3)", ueID)
			pdu, err := eff.encodeReestablishment(ueID)
			if err != nil {
				mobilityLog.Errorf("[rrc] encode RRCReestablishment after T304 ue_id=%d: %v", ueID, err)
			} else if err := eff.sendDL(ueID, 0, pdu); err != nil {
				mobilityLog.Errorf("[rrc] send RRCReestablishment after T304 ue_id=%d srb=0 bytes=%d: %v", ueID, len(pdu), err)
			} else {
				mobilityLog.Debugf("[rrc] RRCReestablishment sent after T304 ue_id=%d srb=0 bytes=%d timer=T301 duration=%s",
					ueID, len(pdu), tcfg.t301())
			}
			return fsm.Action{
				Next: StateReestSent,
				Timers: []fsm.TimerOp{{
					ID: TimerT301, After: tcfg.t301(),
					OnFire: fsm.Event{Type: EvTimerT301},
				}},
			}

		// ─── §5.3.7 RRC connection re-establishment ─────────────────
		case EvRRCReestablishmentReq:
			// §5.3.7.4 Actions related to transmission of
			// RRCReestablishmentRequest message. UE starts T301 here
			// (§7.1.1). CU mirror: send RRCReestablishment back,
			// arm T301 as a guard.
			pdu, err := eff.encodeReestablishment(ueID)
			if err != nil {
				log.Errorf("[rrc] encode RRCReestablishment ue_id=%d: %v", ueID, err)
				return fsm.Action{}
			}
			if err := eff.sendDL(ueID, 0, pdu); err != nil {
				log.Errorf("[rrc] send RRCReestablishment ue_id=%d srb=0 bytes=%d: %v", ueID, len(pdu), err)
				return fsm.Action{}
			}
			log.Debugf("[rrc] RRCReestablishment sent ue_id=%d srb=0 bytes=%d timer=T301 duration=%s",
				ueID, len(pdu), tcfg.t301())
			return fsm.Action{
				Next: StateReestSent,
				Timers: []fsm.TimerOp{{
					ID: TimerT301, After: tcfg.t301(),
					OnFire: fsm.Event{Type: EvTimerT301},
				}},
			}

		case EvRRCReestablishmentComp:
			// §5.3.7.5 Reception of RRCReestablishment by the UE —
			// the UE then sends Complete. CU mirror: cancel T301 and
			// settle in CONNECTED.
			if state != StateReestSent {
				return fsm.Action{}
			}
			return fsm.Action{
				Next:   StateConnected,
				Timers: []fsm.TimerOp{{ID: TimerT301, Cancel: true}},
			}

		case EvTimerT301:
			// §5.3.7.7 "T301 expiry or selected cell/L2 U2N Relay UE
			// no longer suitable" → go to RRC_IDLE.
			if state != StateReestSent {
				return fsm.Action{}
			}
			timerLog.Warnf("[rrc-ue-%d] T301 expired → IDLE (§5.3.7.7)", ueID)
			return fsm.Action{Next: StateIdle}

		// ─── §5.3.13 RRC connection resume ──────────────────────────
		case EvRRCResumeRequest:
			// §5.3.13.3 — UE transmits RRCResumeRequest from
			// RRC_INACTIVE, starting T319. CU mirror: encode
			// RRCResume, send, arm T319.
			if state != StateInactive {
				return fsm.Action{}
			}
			pdu, err := eff.encodeResume(ueID)
			if err != nil {
				log.Errorf("[rrc] encode RRCResume ue_id=%d: %v", ueID, err)
				return fsm.Action{}
			}
			if err := eff.sendDL(ueID, 0, pdu); err != nil {
				log.Errorf("[rrc] send RRCResume ue_id=%d srb=0 bytes=%d: %v", ueID, len(pdu), err)
				return fsm.Action{}
			}
			log.Debugf("[rrc] RRCResume sent ue_id=%d srb=0 bytes=%d timer=T319 duration=%s",
				ueID, len(pdu), tcfg.t319())
			return fsm.Action{
				Next: StateResumeSent,
				Timers: []fsm.TimerOp{{
					ID: TimerT319, After: tcfg.t319(),
					OnFire: fsm.Event{Type: EvTimerT319},
				}},
			}

		case EvRRCResumeComplete:
			// §5.3.13.4 — UE replies Complete after applying
			// RRCResume; T319 is then stopped by the UE
			// ("stop the timer T319 if running" per the actions in
			// §5.3.13 when consuming RRCRelease, but the procedural
			// stop on Complete is what closes the loop).
			if state != StateResumeSent {
				return fsm.Action{}
			}
			return fsm.Action{
				Next:   StateConnected,
				Timers: []fsm.TimerOp{{ID: TimerT319, Cancel: true}},
			}

		case EvTimerT319:
			// §5.3.13.5 Handling of failure to resume RRC Connection.
			if state != StateResumeSent {
				return fsm.Action{}
			}
			timerLog.Warnf("[rrc-ue-%d] T319 expired → IDLE (§5.3.13.5)", ueID)
			return fsm.Action{Next: StateIdle}

		// ─── §5.3.8 RRC connection release ──────────────────────────
		case EvSendRelease:
			// §5.3.8.2 Initiation. The release may include
			// suspendConfig (§5.3.8.3 reception path; the UE then
			// goes to RRC_INACTIVE instead of RRC_IDLE). We don't
			// inspect the encoded PDU here — F1 UE Context Release
			// Complete drives the final state via
			// EvF1UEContextReleased.
			pdu, err := eff.encodeRelease(ueID)
			if err != nil {
				log.Errorf("[rrc] encode RRCRelease ue_id=%d: %v", ueID, err)
				return fsm.Action{}
			}
			if err := eff.sendDL(ueID, 1, pdu); err != nil {
				log.Errorf("[rrc] send RRCRelease ue_id=%d srb=1 bytes=%d: %v", ueID, len(pdu), err)
				return fsm.Action{}
			}
			log.Debugf("[rrc] RRCRelease sent ue_id=%d srb=1 bytes=%d", ueID, len(pdu))
			return fsm.Action{Next: StateReleasing}

		case EvF1UEContextReleased:
			// TS 38.473 §8.3.3 UE Context Release (gNB-CU initiated):
			// the F1 UE CONTEXT RELEASE COMPLETE response from the DU
			// confirms the UE context is gone there; we can drop our
			// CU-side state. Default → IDLE; when the RRCRelease
			// carried suspendConfig the caller sets
			// Data["suspended"]=true and the UE parks in RRC_INACTIVE
			// instead (§5.3.8.3 — "if the RRCRelease includes
			// suspendConfig ... enter RRC_INACTIVE").
			if suspended, _ := ev.Data["suspended"].(bool); suspended {
				return fsm.Action{Next: StateInactive}
			}
			return fsm.Action{Next: StateIdle}

		// ─── §5.7.2 UL information transfer (NAS) ───────────────────
		// §5.7.1 is DL information transfer; the UL leg is §5.7.2.
		case EvULInformationTransfer:
			if nas, ok := ev.Data["nas"].([]byte); ok && len(nas) > 0 {
				eff.emitULNAS(ueID, nas)
			}
			return fsm.Action{}

		case EvSendDLInfoTransfer:
			// §5.7.1 DL NAS bearer. Encoding is handled by the
			// upper layer; the FSM doesn't track DL NAS state — it
			// just acknowledges the request.
			return fsm.Action{}

		// ─── §5.6 UE capability transfer ────────────────────────────
		case EvUECapabilityInformation:
			// §5.6.1 — UECapabilityInformation arrives in response
			// to a DL UECapabilityEnquiry. No state transition; the
			// CU records the capabilities at the upper layer.
			return fsm.Action{}
		}

		return fsm.Action{}
	}
}
