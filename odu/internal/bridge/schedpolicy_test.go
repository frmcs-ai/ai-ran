// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package bridge

import (
	"strings"
	"testing"
)

// THE TEST STATES ITS OWN POLICY.
//
// These numbers were k_policy_defaults inside the C scheduler until the
// defaults were removed. A test that inherited them by saying nothing
// could not tell whether the scheduler was running on a deployment's
// choice or on a literal nobody had chosen -- which is how dl_max_layers
// sat at 1 through a whole test campaign while the RRCSetup was telling
// the UE 2. So the policy under test is written down here, and the
// library starts with none.
func referencePolicy() map[string]int64 {
	return map[string]int64{
		"srb-max-mcs":                    9,
		"ul-initial-mcs":                 0,
		"poll-frames":                    4,
		"max-ues-per-slot-dl":            4,
		"max-ues-per-slot-ul":            4,
		"max-active-ues":                 32,
		"dl-max-layers":                  1,
		"ul-max-layers":                  1,
		"peer-min-k1-slots":              3,
		"target-bler-pct":                10,
		"ul-min-grant-bytes":             8,
		"ul-first-grant-bytes":           100,
		"msg3-rb-start":                  0,
		"msg3-rb-size":                   8,
		"msg3-mcs":                       1,
		"harq-max-retx":                  3,
		"msg3-max-retx":                  3,
		"msg3-rar-tpc":                   3,
		"msg3-retx-tpc":                  1,
		"olla-step-down-q4":              8,
		"harq-feedback-slot-tolerance":   1,
		"msg3-abandon-margin-ms":         32,
		"ue-idle-reap-frames":            800,
		"dl-initial-mcs":                 0,
		"srs-rank-threshold-db":          10,
		"snr-cqi-floor-db":               -6,
		"snr-cqi-slope-num":              10,
		"snr-cqi-slope-den":              19,
		"ul-snr-mcs-backoff":             2,
		"ul-crc-promote-min-ok":          9,
		"ul-crc-promote-max-fail-pct":    10,
		"ul-crc-promote-mcs":             4,
		"pusch-target-snr-db":            10,
		"pusch-tpc-interval-slots":       20,
		"pusch-tpc-min-ph-level":         0,
		"pucch-target-snr-db":            0,
		"pucch-tpc-interval-slots":       0,
		"cqi-max-age-slots":              0,
		"cqi-mcs-offset":                 0,
		"cell-pf-ewma-alpha-q16":         66,
		"cell-pf-beta-q8":                256,
		"sched-candidates-per-slot":      16,
		"mu-chan-corr-max-q8":            179,
		"cell-pf-rate-probe-prb-divisor": 4,
		"qos-priority-weight-step":       1,
		"qos-pdb-urgency-divisor":        4,
		"qos-gbr-deficit-multiplier":     2,
		"ta-command-min-interval-frames": 20,
		"ta-keepalive-margin-frames":     10,
		"qos-urgency-base":               16,
		"dl-retx-priority-bonus":         1 << 40,
		"ul-sr-priority-bonus":           1 << 40,
		"ul-retx-priority-bonus":         1 << 48,
	}
}

// A complete push is taken, and every key is compared afterwards.
func TestSchedulerPolicyRoundTrip(t *testing.T) {
	cfg := referencePolicy()
	ApplySchedulerPolicy(cfg)
	if !SchedulerPolicyReady() {
		t.Fatal("a complete policy was not accepted by the scheduler")
	}
	if bad := CheckSchedulerPolicy(cfg); len(bad) > 0 {
		for _, b := range bad {
			t.Errorf("scheduler policy drift — %s", b)
		}
	}
}

// Every key the scheduler exposes must be one the check compares, and
// every key it compares must be one a deployment can set: a field pushed
// but not compared is a guard that cannot fail.
func TestSchedulerPolicyCoversEveryField(t *testing.T) {
	cfg := referencePolicy()
	ApplySchedulerPolicy(cfg)

	if len(cfg) != len(policyKeys) {
		t.Fatalf("the reference policy sets %d values and the scheduler "+
			"exposes %d: one of them is not compared",
			len(cfg), len(policyKeys))
	}
	for _, k := range policyKeys {
		if _, ok := cfg[k.Key]; !ok {
			t.Errorf("%s: exposed by the scheduler, absent from the "+
				"configuration", k.Key)
		}
	}

	// Drop each key in turn: a value the scheduler needs and nobody set
	// must be reported, not defaulted.
	for _, k := range policyKeys {
		partial := referencePolicy()
		delete(partial, k.Key)
		found := false
		for _, b := range CheckSchedulerPolicy(partial) {
			if strings.HasPrefix(b, k.Key+":") {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: removed from the configuration and not reported", k.Key)
		}
	}
	ApplySchedulerPolicy(referencePolicy())
}

// Zero is a real configured value now, not "keep the default", because
// there is no default to keep. cqi-mcs-offset is the case that matters:
// 0 means "ask for exactly the efficiency the UE reported", which is a
// decision, and it used to be indistinguishable from nobody deciding.
func TestSchedulerPolicyZeroIsAValue(t *testing.T) {
	cfg := referencePolicy()
	cfg["cqi-mcs-offset"] = 2
	ApplySchedulerPolicy(cfg)
	if got := SchedulerPolicyActive().CQIMCSOffset; got != 2 {
		t.Fatalf("cqi-mcs-offset: configured 2, scheduler uses %d", got)
	}
	cfg["cqi-mcs-offset"] = 0
	ApplySchedulerPolicy(cfg)
	if got := SchedulerPolicyActive().CQIMCSOffset; got != 0 {
		t.Fatalf("cqi-mcs-offset: configured 0, scheduler uses %d — zero "+
			"is being read as 'unset' again", got)
	}
	if bad := CheckSchedulerPolicy(cfg); len(bad) > 0 {
		for _, b := range bad {
			t.Errorf("scheduler policy drift — %s", b)
		}
	}
}

// A partial push installs nothing, and the check says so rather than
// leaving a half-configured scheduler that reports itself fine.
func TestSchedulerPolicyPartialPushInstallsNothing(t *testing.T) {
	ApplySchedulerPolicy(referencePolicy())
	before := SchedulerPolicyActive()

	partial := map[string]int64{"dl-max-layers": 2}
	ApplySchedulerPolicy(partial)
	if got := SchedulerPolicyActive(); got.DLMaxLayers != before.DLMaxLayers {
		t.Errorf("a one-key push reached the scheduler: dl-max-layers is "+
			"now %d, want the previously installed %d",
			got.DLMaxLayers, before.DLMaxLayers)
	}
	bad := CheckSchedulerPolicy(partial)
	if len(bad) == 0 {
		t.Fatal("an incomplete scheduler policy was not reported")
	}

	// An unknown key is reported too: a value in a file that reaches
	// nothing looks exactly like a value that was applied.
	unknown := referencePolicy()
	unknown["dl-max-beams"] = 4
	found := false
	for _, b := range CheckSchedulerPolicy(unknown) {
		if strings.HasPrefix(b, "dl-max-beams:") {
			found = true
		}
	}
	if !found {
		t.Error("a configured key the scheduler has no field for was not reported")
	}

	ApplySchedulerPolicy(referencePolicy())
}
