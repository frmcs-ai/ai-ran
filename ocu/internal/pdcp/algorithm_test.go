// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package pdcp

import "testing"

func TestValidateSecurityAlgorithms(t *testing.T) {
	for _, supported := range []struct {
		cipher    CipherAlg
		integrity IntegAlg
	}{
		{NEA0, NIA0},
		{NEA2, NIA2},
	} {
		if err := validateSecurityAlgorithms(supported.cipher, supported.integrity); err != nil {
			t.Fatalf("implemented algorithms %d/%d rejected: %v", supported.cipher, supported.integrity, err)
		}
	}

	for _, unsupported := range []struct {
		name      string
		cipher    CipherAlg
		integrity IntegAlg
	}{
		{"nea1", NEA1, NIA2},
		{"nea3", NEA3, NIA2},
		{"nia1", NEA2, NIA1},
		{"nia3", NEA2, NIA3},
	} {
		t.Run(unsupported.name, func(t *testing.T) {
			if err := validateSecurityAlgorithms(unsupported.cipher, unsupported.integrity); err == nil {
				t.Fatal("unimplemented algorithm was accepted")
			}
		})
	}
}
