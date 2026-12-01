// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e3

import (
	"fmt"
	"time"

	sm "github.com/mmt/mmt-studio-gnb/codecs/gen/e3sm-frmcs"
)

// FRMCS-SM registry: RAN function 1, its telemetry and control menu.
const (
	RanFunctionFRMCSMAC = 1

	TelemetryMACSnapshot = 1

	ControlQoSPriority = 1
	ControlPRBCeiling  = 2
)

// Scheduler is where the FRMCS-SM controls end: the scheduler's own leases
// (plan.h, "RIC / E3 / dApp control"), which expire there.
type Scheduler interface {
	// DRBPrioritySet gives a UE's DRB a LogicalChannelConfig priority,
	// 1 (highest) .. 16 (TS 38.331), for validity (0: until changed); 0
	// gives the configured priority back.
	DRBPrioritySet(ueID uint32, drbID uint8, priority uint8, validity time.Duration) error
	// PRBCeilingSet caps UE-data PRBs per slot for validity (0: until
	// changed); a new ceiling replaces the one in force.
	PRBCeilingSet(maxPRB uint16, validity time.Duration) error
	// PRBCeiling is the ceiling in force (0: none).
	PRBCeiling() uint16
}

// FRMCSFunction serves the FRMCS-SM service model: MAC/scheduler
// telemetry from the Lake out, rail QoS controls into the scheduler.
type FRMCSFunction struct {
	Lake  *Lake
	Sched Scheduler
	Log   Logger
}

// NewFRMCSFunction assembles the registerable RanFunction.
func NewFRMCSFunction(lake *Lake, sched Scheduler, log Logger) RanFunction {
	f := &FRMCSFunction{Lake: lake, Sched: sched, Log: log}
	def, _ := (&sm.FRMCSRanFunctionData{
		Name:        []byte("frmcs-mac"),
		Version:     1,
		Description: []byte("FRMCS MAC/scheduler telemetry + rail QoS control"),
	}).MarshalAPER()
	return RanFunction{
		ID:           RanFunctionFRMCSMAC,
		TelemetryIDs: []int64{TelemetryMACSnapshot},
		ControlIDs:   []int64{ControlQoSPriority, ControlPRBCeiling},
		Definition:   def,
		Producer:     f,
		Control:      f,
	}
}

// ProduceIndication builds one FRMCS-MacTelemetryIndication from the
// current lake + cell state.
func (f *FRMCSFunction) ProduceIndication(telemetryIDs []int64) ([]byte, bool) {
	snap := f.Lake.TakeSnapshot(int(sm.MaxUEsPerReport))
	ind := sm.FRMCSMacTelemetryIndication{
		Timestamp: snap.TimestampNs,
		Sfn:       int64(snap.SFN),
		Slot:      int64(snap.Slot),
		UlTBs:     int64(snap.ULTBs),
		UlTBBytes: int64(snap.ULTBBytes),
	}
	if f.Sched != nil {
		ind.PrbCeiling = int64(f.Sched.PRBCeiling())
	}
	for _, ue := range snap.UEs {
		row := sm.FRMCSUETelemetry{
			UeId:    int64(ue.UEID),
			Crnti:   int64(ue.CRNTI),
			UlBytes: int64(ue.ULBytes),
			UlSdus:  int64(ue.ULSdus),
			DlBytes: int64(ue.DLBytes),
			DlSdus:  int64(ue.DLSdus),
		}
		if ue.BSRBytes > 0 {
			v := int64(ue.BSRBytes)
			row.BsrBytes = &v
		}
		if ue.ULGrantBytes > 0 {
			v := int64(ue.ULGrantBytes)
			row.UlGrantBytes = &v
		}
		ind.UeList = append(ind.UeList, row)
	}
	out, err := ind.MarshalAPER()
	if err != nil {
		f.Log.Errorf("[e3] frmcs indication encode: %v", err)
		return nil, false
	}
	return out, true
}

// HandleControl applies one FRMCS-DAppControlData (controlID > 0) or
// FRMCS-XAppControlData (controlID 0, xApp coordination) to the cell.
func (f *FRMCSFunction) HandleControl(controlID int64, actionData []byte) error {
	if f.Sched == nil {
		return fmt.Errorf("no scheduler wired")
	}
	if controlID == 0 {
		var x sm.FRMCSXAppControlData
		if err := x.UnmarshalAPER(actionData); err != nil {
			return fmt.Errorf("xApp control decode: %w", err)
		}
		// configControl is advisory today; log it for the audit trail.
		if c := x.ControlPayload.ConfigControl; c != nil {
			f.Log.Infof("[e3] frmcs xApp config: enable=%v periodMs=%v",
				deref(c.Enable), deref(c.ReportPeriodicityMs))
		}
		return nil
	}

	var ctl sm.FRMCSDAppControlData
	if err := ctl.UnmarshalAPER(actionData); err != nil {
		return fmt.Errorf("control decode: %w", err)
	}
	switch ctl.ControlPayload.Present {
	case sm.FRMCSDAppControlPayloadPresentQosPriorityControl:
		c := ctl.ControlPayload.QosPriorityControl
		// The priority is a LogicalChannelConfig priority (TS 38.331:
		// 1 highest .. 16), 0 the configured one back; the scheduler has
		// no other scale, so nothing is mapped onto it.
		if c.Priority > 16 || c.DrbId < 1 || c.DrbId > 32 {
			return fmt.Errorf("QoS priority control: priority %d (LogicalChannelConfig 0..16) or DRB %d (1..32) out of range",
				c.Priority, c.DrbId)
		}
		if err := f.Sched.DRBPrioritySet(uint32(c.UeId), uint8(c.DrbId), uint8(c.Priority), validity(c.ValidityPeriod)); err != nil {
			return err
		}
		f.Log.Infof("[e3] DRB priority ue=%d drb=%d priority=%d for %v (0: until changed)",
			c.UeId, c.DrbId, c.Priority, validity(c.ValidityPeriod))
		return nil
	case sm.FRMCSDAppControlPayloadPresentPrbCeilingControl:
		c := ctl.ControlPayload.PrbCeilingControl
		if c.PrbCeiling < 1 || c.PrbCeiling > int64(^uint16(0)) {
			return fmt.Errorf("PRB ceiling control: %d PRBs out of range", c.PrbCeiling)
		}
		// A lease the scheduler ends at its validity; a new one replaces it.
		if err := f.Sched.PRBCeilingSet(uint16(c.PrbCeiling), validity(c.ValidityPeriod)); err != nil {
			return err
		}
		f.Log.Infof("[e3] PRB ceiling %d for %v (0: until changed)", c.PrbCeiling, validity(c.ValidityPeriod))
		return nil
	default:
		return fmt.Errorf("unknown control payload (present=%d)", ctl.ControlPayload.Present)
	}
}

// validity is a control's validityPeriod (seconds), 0 when absent.
func validity(seconds *int64) time.Duration {
	if seconds == nil {
		return 0
	}
	return time.Duration(*seconds) * time.Second
}

func deref[T any](p *T) any {
	if p == nil {
		return "<unset>"
	}
	return *p
}
