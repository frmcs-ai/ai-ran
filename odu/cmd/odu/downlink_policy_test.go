// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import "testing"

func TestPagingDRXFramesUsesOnlyCheckedInRootEnum(t *testing.T) {
	tests := []struct {
		in   int64
		want uint16
		ok   bool
	}{
		{0, 32, true},
		{1, 64, true},
		{2, 128, true},
		{3, 256, true},
		{4, 0, false},
		{-1, 0, false},
	}
	for _, tc := range tests {
		got, ok := pagingDRXFrames(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("pagingDRXFrames(%d) = (%d,%t), want (%d,%t)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
