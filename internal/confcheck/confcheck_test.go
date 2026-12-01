// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package confcheck

import "testing"

func TestValidateAddr(t *testing.T) {
	cases := []struct {
		addr     string
		required bool
		wantErr  bool
	}{
		{"10.0.0.1:38472", true, false},
		{":38472", true, false},
		{"", true, true},
		{"", false, false},
		{"nohost", true, true},
		{"host:0", true, true},
		{"host:70000", true, true},
		{"host:abc", true, true},
	}
	for _, c := range cases {
		r := ValidateAddr("t", c.addr, c.required)
		if got := r.HasErrors(); got != c.wantErr {
			t.Errorf("ValidateAddr(%q, req=%v) err=%v want %v: %v",
				c.addr, c.required, got, c.wantErr, r)
		}
	}
}

func TestReconcileDialMatch(t *testing.T) {
	// Concrete host + port match → clean.
	r := ReconcileDial("du.f1.cu", []string{"10.0.0.5:38472"},
		"cu.f1ap.bind", "10.0.0.5:38472")
	if len(r) != 0 {
		t.Errorf("exact match should be clean: %v", r)
	}
	// Wildcard listener, any host on the right port → clean.
	r = ReconcileDial("du.e2.ric", []string{"10.9.9.9:36421"},
		"ric.e2ap.bind", ":36421")
	if len(r) != 0 {
		t.Errorf("wildcard listener should accept any host: %v", r)
	}
	// Loopback dev deployment → clean.
	r = ReconcileDial("du.f1.cu", []string{"127.0.0.1:38472"},
		"cu.f1ap.bind", "127.0.0.1:38472")
	if len(r) != 0 {
		t.Errorf("loopback should be clean: %v", r)
	}
}

func TestReconcileDialPortMismatch(t *testing.T) {
	// No target on the listener's port → error.
	r := ReconcileDial("du.f1.cu", []string{"10.0.0.5:38999"},
		"cu.f1ap.bind", "10.0.0.5:38472")
	if !r.HasErrors() {
		t.Errorf("port mismatch should error: %v", r)
	}
}

func TestReconcileDialHostMismatchWarns(t *testing.T) {
	// Right port, concrete-but-different host → warning, not error.
	r := ReconcileDial("du.f1.cu", []string{"10.0.0.9:38472"},
		"cu.f1ap.bind", "10.0.0.5:38472")
	if r.HasErrors() {
		t.Errorf("host mismatch should warn, not error: %v", r)
	}
	if len(r) != 1 || r[0].Severity != SevWarning {
		t.Errorf("expected one warning: %v", r)
	}
}

func TestReconcileDialMissingListener(t *testing.T) {
	r := ReconcileDial("du.f1.cu", []string{"10.0.0.5:38472"},
		"cu.f1ap.bind", "")
	if !r.HasErrors() {
		t.Errorf("empty listener should error: %v", r)
	}
}

func TestReconcileDialNoTargets(t *testing.T) {
	r := ReconcileDial("du.f1.cu", nil, "cu.f1ap.bind", "10.0.0.5:38472")
	if !r.HasErrors() {
		t.Errorf("no dial targets should error: %v", r)
	}
}

func TestReconcileDialMalformedTarget(t *testing.T) {
	r := ReconcileDial("du.f1.cu", []string{"garbage", "10.0.0.5:38472"},
		"cu.f1ap.bind", "10.0.0.5:38472")
	// One malformed target is an error even though another matches.
	if !r.HasErrors() {
		t.Errorf("malformed target should error: %v", r)
	}
}

func TestValidateAddrs(t *testing.T) {
	if r := ValidateAddrs("s", []string{"10.0.0.1:1", "10.0.0.2:2"}, true); r.HasErrors() {
		t.Errorf("valid list should pass: %v", r)
	}
	if r := ValidateAddrs("s", nil, true); !r.HasErrors() {
		t.Error("empty required list should error")
	}
	if r := ValidateAddrs("s", nil, false); r.HasErrors() {
		t.Error("empty optional list should pass")
	}
	if r := ValidateAddrs("s", []string{"bad"}, true); !r.HasErrors() {
		t.Error("malformed entry should error")
	}
}
