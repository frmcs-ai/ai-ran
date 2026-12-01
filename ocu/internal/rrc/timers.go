// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rrc

import (
	"fmt"
	"time"
)

// Timer IDs as registered with libs/fsm. Per-UE state — each FSM
// instance has its own timer namespace.
//
// Spec reference: TS 38.331 v19.3.0 §7.1.1 "Timers (Informative)"
// (specs/3gpp/rrc/ts_138331v190300p__NR-RRC.pdf). The CU mirrors these UE-side
// timers as guard timers bounding the network's wait for each
// matching UE response — see fsm.go for the §-by-§ start/stop
// citations on each Ev* handler.
//
// Spec start/stop (UE-side; CU mirrors them):
//
//	T300 start §7.1.1: "Upon transmission of RRCSetupRequest"
//	     stop  §7.1.1: "Upon reception of RRCSetup or RRCReject"
//	     expiry §5.3.3.7: actions including go to RRC_IDLE
//	T301 start §7.1.1: "Upon transmission of RRCReestablishmentRequest"
//	     stop  §7.1.1: "Upon reception of RRCReestablishment or RRCSetup"
//	     expiry §5.3.7.7: go to RRC_IDLE
//	T304 start §5.3.5.3: "start timer T304 for the corresponding
//	                      SpCell with the timer value set to t304,
//	                      as included in the reconfigurationWithSync"
//	     stop  §7.1.1: "Upon successful completion of random access on
//	                    the corresponding SpCell"
//	     expiry §7.1.1 + §5.3.5.8.3: §7.1.1's At-expiry column
//	                    for T304 of MCG, "initiate the RRC re-
//	                    establishment procedure"; the procedural
//	                    clause is §5.3.5.8.3 T304 expiry, not
//	                    §5.3.5.8.2 Inability to comply
//	T319 start §5.3.13.3: "Upon transmission of RRCResumeRequest"
//	     stop  §5.3.13.4: "Upon reception of the RRCResume"
//	     expiry §5.3.13.5: handling of failure to resume RRC Connection
const (
	TimerT300 = "t300"
	TimerT301 = "t301"
	TimerT304 = "t304"
	TimerT319 = "t319"
)

// T300 policy note: this is the CU's NETWORK-SIDE mirror of the UE's T300 —
// it supervises how long a SETUP_SENT context waits for the UE's
// RRCSetupComplete before being discarded. The wait spans the full
// radio loop (Msg4 delivery over F1 + the UE's RA completion + the
// Msg5 UL grant + F1 UL forwarding), so the network guard must be
// generous: a 1 s mirror discarded contexts on the OAI rfsim rig just
// before valid RRCSetupComplete arrived. The UE's own T300 (signalled
// in SIB1) remains the UE's timer; this guard only bounds CU state.

// TimerConfig is mandatory local deployment policy for CU-side guard
// durations and per-UE FSM queue capacity. Non-positive values are invalid.
type TimerConfig struct {
	// The guard durations are O1 configuration (vendor-mmt-ocu-extension
	// mmtRrcProcedureTimers, milliseconds); config.ApplyO1Datastore fills
	// them. Only the local FSM queue capacity is a startup value.
	T300            time.Duration `yaml:"-"`
	T301            time.Duration `yaml:"-"`
	T304            time.Duration `yaml:"-"`
	T319            time.Duration `yaml:"-"`
	FSMQueueEntries int           `yaml:"fsm_queue_entries"`
}

// Validate enforces local O-CU guard policy. TS 38.331 fixes the UE-side
// start/stop conditions quoted above, but these CU mirror durations and the
// implementation queue capacity are deployment choices.
func (c TimerConfig) Validate() error {
	if c.T300 <= 0 || c.T301 <= 0 || c.T304 <= 0 || c.T319 <= 0 {
		return fmt.Errorf("all RRC guard timers must be positive")
	}
	if c.FSMQueueEntries <= 0 {
		return fmt.Errorf("fsm_queue_entries must be positive")
	}
	return nil
}

func (c TimerConfig) t300() time.Duration { return c.T300 }
func (c TimerConfig) t301() time.Duration { return c.T301 }
func (c TimerConfig) t304() time.Duration { return c.T304 }
func (c TimerConfig) t319() time.Duration { return c.T319 }
