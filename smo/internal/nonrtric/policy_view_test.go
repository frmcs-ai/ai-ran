// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package nonrtric

import (
	"context"
	"sort"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/smo/internal/a1"
)

type discardLog struct{}

func (discardLog) Infof(string, ...any)  {}
func (discardLog) Warnf(string, ...any)  {}
func (discardLog) Errorf(string, ...any) {}

const testPolicyType = "ORAN_QoSTarget_6.0.1"

func TestPutIntentRequiresTypeAndPolicyObject(t *testing.T) {
	f := New(Config{}, nil, discardLog{})
	if err := f.PutIntent(Intent{ID: "x", PolicyType: testPolicyType}); err == nil {
		t.Fatal("intent without a policy object accepted")
	}
	if err := f.PutIntent(Intent{ID: "x", Params: map[string]any{}}); err == nil {
		t.Fatal("intent without a policy type identifier accepted")
	}
	if err := f.PutIntent(Intent{ID: "x", PolicyType: testPolicyType, Params: map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	if got := f.Intents(); len(got) != 1 || got[0].PolicyID() != "intent-x" {
		t.Fatalf("intents = %+v", got)
	}
	if err := f.DeleteIntent(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	if err := f.DeleteIntent(context.Background(), "x"); err == nil {
		t.Fatal("deleting an absent intent must fail")
	}
}

// One intent, two configured RICs → two policy rows, same type and
// policy id, no status until one is observed.
func TestPolicies_FansOutPerRIC(t *testing.T) {
	a1m := a1.New(a1.Config{Enable: true, RICs: []string{
		"https://ric-a.example",
		"https://ric-b.example",
	}}, discardLog{})

	f := New(Config{}, a1m, discardLog{})
	if err := f.PutIntent(Intent{ID: "intent-1", PolicyType: testPolicyType, Params: map[string]any{"scope": map[string]any{}}}); err != nil {
		t.Fatal(err)
	}

	rows := f.Policies()
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2: %+v", len(rows), rows)
	}
	rics := []string{rows[0].RICURL, rows[1].RICURL}
	sort.Strings(rics)
	if rics[0] != "https://ric-a.example" || rics[1] != "https://ric-b.example" {
		t.Errorf("ric urls wrong: %v", rics)
	}
	for _, r := range rows {
		if r.PolicyID != "intent-intent-1" || r.TypeID != testPolicyType {
			t.Errorf("row = %+v", r)
		}
		if r.EnforceStatus != "" {
			t.Errorf("expected blank status, got %q", r.EnforceStatus)
		}
	}
}

// A status notification before Policies() is reflected on the matching
// row only, with its enforceReason.
func TestPolicies_JoinsStatusEvent(t *testing.T) {
	a1m := a1.New(a1.Config{Enable: true, RICs: []string{
		"https://ric-a.example",
		"https://ric-b.example",
	}}, discardLog{})
	f := New(Config{ClosedLoopFailureThreshold: 3}, a1m, discardLog{})
	if err := f.PutIntent(Intent{ID: "x", PolicyType: testPolicyType, Params: map[string]any{}}); err != nil {
		t.Fatal(err)
	}

	ev := a1.PolicyStatusEvent{
		TypeID:        testPolicyType,
		PolicyID:      "intent-x",
		EnforceStatus: a1.EnforceStatusNotEnforced,
		EnforceReason: "SCOPE_NOT_APPLICABLE",
		StatusAt:      time.Now(),
	}
	f.onPolicyStatusClosedLoop(context.Background(), "https://ric-a.example", ev)

	rows := f.Policies()
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	var aRow, bRow PolicyRow
	for _, r := range rows {
		if r.RICURL == "https://ric-a.example" {
			aRow = r
		}
		if r.RICURL == "https://ric-b.example" {
			bRow = r
		}
	}
	if aRow.EnforceStatus != a1.EnforceStatusNotEnforced || aRow.EnforceReason != "SCOPE_NOT_APPLICABLE" || aRow.ConsecutiveFails != 1 {
		t.Errorf("ric-a row = %+v", aRow)
	}
	if bRow.EnforceStatus != "" {
		t.Errorf("ric-b status = %q, want empty (nothing observed)", bRow.EnforceStatus)
	}

	// Deleting the intent forgets the observed status even when the
	// RICs cannot be reached for the policy deletion (reported as error).
	if err := f.DeleteIntent(context.Background(), "x"); err == nil {
		t.Fatal("expected the unreachable RICs to be reported")
	}
	if len(f.Intents()) != 0 {
		t.Fatal("intent kept after delete")
	}
	if got := f.loop.StatusSnapshot(); len(got) != 0 {
		t.Fatalf("status kept after delete: %+v", got)
	}
}

func TestSplitLoopKey(t *testing.T) {
	cases := []struct {
		in, ric, typ, pol string
	}{
		{"https://r/a|ORAN_QoSTarget_6.0.1|intent-1", "https://r/a", "ORAN_QoSTarget_6.0.1", "intent-1"},
		{"a|1|p", "a", "1", "p"},
		{"x", "x", "", ""},
	}
	for _, c := range cases {
		r, ty, p := splitLoopKey(c.in)
		if r != c.ric || ty != c.typ || p != c.pol {
			t.Errorf("splitLoopKey(%q) = (%q, %q, %q), want (%q, %q, %q)",
				c.in, r, ty, p, c.ric, c.typ, c.pol)
		}
	}
}
