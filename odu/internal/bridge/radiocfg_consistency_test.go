// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package bridge

import (
	"strings"
	"testing"

	"github.com/mmt/mmt-studio-gnb/odu/internal/cell"
	"github.com/mmt/mmt-studio-gnb/odu/internal/sib"
)

// radioResourcesToUE is what the RRCSetup advertises, in the form the
// scheduler needs.
//
// This used to add the six CSI-RS resource values by hand, because
// sib.RadioResourcesToUE did not carry them -- so the scheduler
// transmitted a one-port, row-1 reference signal while the UE was told
// to measure a two-port "other"-row one, and CheckRadioConfig could not
// say so, because it cannot compare a field that is not in the map.
// They are in that map now, so this is a plain call: two sources for
// one map was the shape of the bug it existed to catch.
func radioResourcesToUE() map[string]int64 {
	cfg, err := loadTestDeployment()
	if err != nil {
		panic(err)
	}
	activeSIB1, err := sib.ConfigFrom(cfg.SIB1)
	if err != nil {
		panic(err)
	}
	activeRRC, err := sib.RRCSetupConfigFrom(cfg.RRCDedicated)
	if err != nil {
		panic(err)
	}
	if activeRRC, err = activeRRC.WithDLDataToULACKList([]int64{6, 7, 8, 9, 10, 11, 12, 13}); err != nil { // the dl-DataToUL-ACK of the captured Msg4 the pinned bytes come from
		panic(err)
	}
	resolved, err := cell.Resolve(cfg)
	if err != nil {
		panic(err)
	}
	local, err := cfg.SchedulerRadio.ToPolicy()
	if err != nil {
		panic(err)
	}
	resources, err := sib.RadioResourcesToUEConfig(
		activeRRC,
		activeSIB1,
		sib.RadioResourcePolicy{
			Local: local, Cell: resolved,
			DRBLCIDOffset: *cfg.Access.DRBLogicalChannel.LCIDOffset,
		})
	if err != nil {
		panic(err)
	}
	return resources
}

// The RRCSetup must advertise every value the scheduler holds. A gap
// is not a missing feature: it is a field the two sides can disagree
// about with nothing able to report it, which is exactly how the CSI-RS
// resource came to be configured two ways at once.
func TestRadioResourcesToUECoversEverySchedulerKey(t *testing.T) {
	direct := radioResourcesToUE()
	for _, k := range radioKeys {
		if _, advertised := direct[k.Key]; !advertised {
			t.Errorf("%s: the scheduler holds this and the RRCSetup does "+
				"not advertise it, so nothing compares them", k.Key)
		}
	}
}

// The values themselves, end to end: the scheduler must be holding the
// two-port resource the RRCSetup describes, not the one-port row-1 one
// the C header used to define. This is the specific divergence the six
// keys were added for, so it is asserted rather than left to the
// generic comparison.
func TestCSIRSResourceReachesTheScheduler(t *testing.T) {
	toUE := radioResourcesToUE()
	ApplyRadioConfig(toUE)
	if !SchedulerRadioReady() {
		t.Fatal("the CSI-RS resource was rejected by the scheduler")
	}
	got := SchedulerRadio()
	for _, tc := range []struct {
		key  string
		have int64
	}{
		{"csi-rs-nrof-ports", got.CSIRSNrofPortsIndex},
		{"csi-rs-cdm-type", got.CSIRSCdmType},
		{"csi-rs-density", got.CSIRSDensity},
		{"csi-rs-freq-domain-row", got.CSIRSFreqDomainRow},
		{"csi-rs-freq-domain-bitmap", got.CSIRSFreqDomainBitmap},
		{"csi-rs-nrof-rbs", got.CSIRSNrofRBs},
	} {
		if tc.have != toUE[tc.key] {
			t.Errorf("%s: RRCSetup tells the UE %d, scheduler transmits %d",
				tc.key, toUE[tc.key], tc.have)
		}
	}
	t.Logf("CSI-RS resource in the scheduler: nrofPorts index %d, "+
		"cdm-Type %d, density %d, frequencyDomainAllocation alternative "+
		"%d bitmap %#x, nrofRBs %d",
		got.CSIRSNrofPortsIndex, got.CSIRSCdmType, got.CSIRSDensity,
		got.CSIRSFreqDomainRow, got.CSIRSFreqDomainBitmap, got.CSIRSNrofRBs)
}

// The UE's radio resources exist twice: in the C scheduler, which
// decides where the gNB listens, and in odu/internal/sib, which builds
// the RRCSetup telling the UE where to transmit. Until the two share one
// configuration object this is the link between them.
//
// The test PUSHES first. It used to compare against the C library's
// built-in g_radio_defaults and pass because two people had typed the
// same thirteen numbers -- which is not the property worth having: it
// proved the transcription was current, not that the push works. The C
// side now starts holding nothing, so this exercises the real path:
// build the resources, install them, then check.
func TestRadioResourceConfigMatchesC(t *testing.T) {
	toUE := radioResourcesToUE()
	ApplyRadioConfig(toUE)
	if !SchedulerRadioReady() {
		t.Fatal("the scheduler rejected the RRCSetup's radio resources; " +
			"the C log lines above name the offending fields")
	}
	if bad := CheckRadioConfig(toUE); len(bad) > 0 {
		for _, b := range bad {
			t.Errorf("radio config drift — %s", b)
		}
	}
}

// The guard must be able to fail, or it is decoration.
func TestRadioConfigCheckDetectsDrift(t *testing.T) {
	toUE := radioResourcesToUE()
	ApplyRadioConfig(toUE)
	toUE["pucch-dedicated-prb"] = toUE["pucch-dedicated-prb"] + 1
	if bad := CheckRadioConfig(toUE); len(bad) == 0 {
		t.Fatal("a deliberately drifted value was not reported")
	}
}

// Every field the scheduler holds has to be compared, in BOTH
// directions. The failure this closes was one-directional: the
// comparison walked the RRCSetup's keys and skipped anything it had no
// entry for, so msg3-k2 and the two RACH timers were pushed into the
// scheduler and never checked against anything at all. One list now
// drives the push and both directions of the comparison; this asserts a
// field pushed but not compared cannot exist.
func TestRadioConfigCoversEveryField(t *testing.T) {
	full := radioResourcesToUE()
	ApplyRadioConfig(full)

	for _, k := range radioKeys {
		if _, ok := full[k.Key]; !ok {
			t.Errorf("%s: the scheduler holds this resource but the "+
				"RRCSetup advertises no value for it", k.Key)
		}
	}
	if len(full) != len(radioKeys) {
		t.Errorf("the RRCSetup advertises %d resources and the scheduler "+
			"holds %d: at least one of them is not compared",
			len(full), len(radioKeys))
	}

	// Drop each field in turn: an unadvertised field must be REPORTED,
	// never passed over.
	for _, k := range radioKeys {
		partial := radioResourcesToUE()
		delete(partial, k.Key)
		found := false
		for _, b := range CheckRadioConfig(partial) {
			if strings.HasPrefix(b, k.Key+":") {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: dropped from the RRCSetup and not reported", k.Key)
		}
	}
	// Leave the scheduler configured for whatever runs next.
	ApplyRadioConfig(radioResourcesToUE())
}

// A partial or invalid push installs NOTHING. With no built-in defaults
// left, the alternative is a scheduler holding a zero where a value
// belongs while reporting itself configured -- which is exactly the
// state that made a default indistinguishable from a choice.
func TestRadioConfigPartialPushInstallsNothing(t *testing.T) {
	full := radioResourcesToUE()
	ApplyRadioConfig(full)
	if !SchedulerRadioReady() {
		t.Fatal("a complete push was not accepted")
	}

	partial := radioResourcesToUE()
	delete(partial, "pusch-k2-0")
	ApplyRadioConfig(partial)
	if got := SchedulerRadio().PUSCHTDAK2[0]; got != full["pusch-k2-0"] {
		t.Fatalf("a push missing pusch-k2-0 reached the scheduler: row 0 K2 is "+
			"now %d, want the previously installed %d", got, full["pusch-k2-0"])
	}

	// A value the cell could not broadcast is refused whole:
	// ra-ContentionResolutionTimer is an enumerant, not a free number of
	// milliseconds.
	bad := radioResourcesToUE()
	bad["ra-cont-resol-timer-ms"] = 200
	ApplyRadioConfig(bad)
	if SchedulerRadioReady() {
		t.Error("a rejected 200 ms contention-resolution timer left the scheduler reporting configured")
	}
	if got := SchedulerRadio().RAContResolTimerMs; got == 200 {
		t.Errorf("a 200 ms contention-resolution timer reached the scheduler; local TS 38.331 enumerates sf8 to sf64 in steps of 8 subframes")
	}

	ApplyRadioConfig(radioResourcesToUE())
}
