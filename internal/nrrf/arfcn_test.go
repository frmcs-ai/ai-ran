// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package nrrf

import "testing"

func TestARFCNToFrequencyKHzTableBoundaries(t *testing.T) {
	tests := []struct {
		arfcn uint32
		want  uint64
	}{
		{0, 0},
		{599999, 2999995},
		{600000, 3000000},
		{2016666, 24249990},
		{2016667, 24250080},
		{3279165, 99999960},
	}
	for _, tt := range tests {
		got, err := ARFCNToFrequencyKHz(tt.arfcn)
		if err != nil {
			t.Fatalf("ARFCNToFrequencyKHz(%d): %v", tt.arfcn, err)
		}
		if got != tt.want {
			t.Errorf("ARFCNToFrequencyKHz(%d) = %d, want %d", tt.arfcn, got, tt.want)
		}
	}
	if _, err := ARFCNToFrequencyKHz(MaxNRARFCN + 1); err == nil {
		t.Fatal("out-of-range NR-ARFCN was accepted")
	}
}

func TestN78Raster30KHzExactBoundariesAndStep(t *testing.T) {
	for _, arfcn := range []uint32{620000, 620002, 643848, 653332} {
		if err := ValidateN78Raster30KHz(arfcn); err != nil {
			t.Errorf("ValidateN78Raster30KHz(%d): %v", arfcn, err)
		}
	}
	for _, arfcn := range []uint32{619999, 620001, 653331, 653333} {
		if err := ValidateN78Raster30KHz(arfcn); err == nil {
			t.Errorf("ValidateN78Raster30KHz(%d) accepted an off-raster value", arfcn)
		}
	}
}

func TestChannelReferenceFrequencyKHzClause5422(t *testing.T) {
	tests := []struct {
		name   string
		pointA uint64
		nRB    uint16
		want   uint64
	}{
		{"odd 273-RB grid uses k=6", 3559440, 273, 3608580},
		{"even 106-RB grid uses k=0", 3581040, 106, 3600120},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ChannelReferenceFrequencyKHz(tt.pointA, tt.nRB, 30)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("reference frequency = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestPointAFrequencyKHzInvertsClause5422(t *testing.T) {
	for _, tt := range []struct {
		reference uint64
		nRB       uint16
		want      uint64
	}{
		{3608580, 273, 3559440},
		{3600120, 106, 3581040},
	} {
		got, err := PointAFrequencyKHz(tt.reference, tt.nRB, 30)
		if err != nil {
			t.Fatal(err)
		}
		if got != tt.want {
			t.Fatalf("Point A from %d kHz/%d RB = %d, want %d", tt.reference, tt.nRB, got, tt.want)
		}
	}
}

func TestShippedFR1SSBFrequencyDerivation(t *testing.T) {
	got, err := SSBReferenceFrequencyKHzFR1KSSBZero(3559440, 86, 30)
	if err != nil {
		t.Fatal(err)
	}
	if got != 3578520 {
		t.Fatalf("SSB reference frequency = %d, want 3578520", got)
	}
	arfcnKHz, err := ARFCNToFrequencyKHz(638568)
	if err != nil {
		t.Fatal(err)
	}
	if arfcnKHz != got {
		t.Fatalf("NR-ARFCN 638568 = %d kHz, want derived SSB frequency %d kHz", arfcnKHz, got)
	}
}
