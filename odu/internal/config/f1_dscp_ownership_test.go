// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import "testing"

func TestF1DSCPIsLocalPolicy(t *testing.T) {
	if got, ok := OwnerOf("f1ap_dscp"); !ok || got != OwnerLocal {
		t.Fatalf("OwnerOf(f1ap_dscp) = %v, %v; want %v, true", got, ok, OwnerLocal)
	}
}
