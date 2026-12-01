// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sib

import (
	"fmt"

	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
)

func siPeriodicityEnum(periodicityRF uint16) (int64, error) {
	switch periodicityRF {
	case 8:
		return 0, nil
	case 16:
		return 1, nil
	case 32:
		return 2, nil
	case 64:
		return 3, nil
	case 128:
		return 4, nil
	case 256:
		return 5, nil
	case 512:
		return 6, nil
	default:
		return 0, fmt.Errorf(
			"periodicity_rf=%d must be one of 8,16,32,64,128,256,512 radio frames",
			periodicityRF)
	}
}

func siWindowLengthSlots(windowLengthEnum int64) (uint16, error) {
	// Local TS 38.331 v19.3.0 clause 6.3.2 defines:
	// si-WindowLength ENUMERATED {s5, s10, s20, s40, s80, s160,
	// s320, s640, s1280, s2560-v1710, s5120-v1710}.
	physical := [...]uint16{5, 10, 20, 40, 80, 160, 320, 640, 1280}
	if windowLengthEnum < 0 || windowLengthEnum >= int64(len(physical)) {
		return 0, fmt.Errorf(
			"sib1.si_window_length=%d is not executable by the active mu=0..3 cell; s2560 and s5120 are applicable only to 480 kHz SCS",
			windowLengthEnum)
	}
	return physical[windowLengthEnum], nil
}

func validSISlotsPerFrame(slots uint16) bool {
	switch slots {
	case 10, 20, 40, 80:
		return true
	default:
		return false
	}
}

// ResolveOtherSI derives the four physical values consumed by DU-C from the
// exact lists that SIB1 will encode. It introduces no schedule when entries
// is empty.
//
// Local TS 38.331 v19.3.0 clause 5.2.2.3.2 states for
// schedulingInfoList:
//
//	"determine the integer value x = (n - 1) * w, where w is the
//	si-WindowLength";
//	"the SI-window starts at the slot # a, where a = x mod N, in the
//	radio frame for which SFN mod T = FLOOR(x/N)".
//
// For schedulingInfoList2 it states:
//
//	"determine the integer value x = (si-WindowPosition -1) * w".
//
// Consequently Rel-15 positions are their one-based order in the actual
// schedulingInfoList, while Rel-17 positions follow those windows in their
// actual schedulingInfoList2 order. The same p, w, N, and T are passed to C;
// neither side recomputes list ordering.
func ResolveOtherSI(
	entries []config.SIEntry,
	windowLengthEnum int64,
	slotsPerFrame int,
) ([]SchedInfo, error) {
	copyEntries := append([]config.SIEntry(nil), entries...)
	if err := (config.SIBGenConfig{OtherSI: &copyEntries}).Validate(); err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return []SchedInfo{}, nil
	}
	if slotsPerFrame < 0 || slotsPerFrame > 65535 ||
		!validSISlotsPerFrame(uint16(slotsPerFrame)) {
		return nil, fmt.Errorf(
			"resolved slots_per_frame=%d is unsupported; active cell numerologies require 10,20,40,80",
			slotsPerFrame)
	}
	windowSlots, err := siWindowLengthSlots(windowLengthEnum)
	if err != nil {
		return nil, err
	}

	rel15Count := 0
	rel17Count := 0
	for _, entry := range entries {
		family, _ := entry.Family() // validated above
		switch family {
		case config.SIListRel15:
			rel15Count++
		case config.SIListRel17:
			rel17Count++
		}
	}
	if rel17Count > 0 && rel15Count == 0 {
		return nil, fmt.Errorf(
			"Rel-17 schedulingInfoList2 requires the base si-SchedulingInfo carrying si-WindowLength; configure at least one Rel-15 SI message")
	}

	out := make([]SchedInfo, 0, len(entries))
	rel15Position := uint16(1)
	rel17Position := uint16(rel15Count + 1)
	for _, entry := range entries {
		family, _ := entry.Family()
		position := rel15Position
		if family == config.SIListRel15 {
			rel15Position++
		} else {
			position = rel17Position
			rel17Position++
		}
		out = append(out, SchedInfo{
			SIBs:              append([]int64(nil), entry.SIBs...),
			PeriodicityRF:     entry.PeriodicityRF,
			WindowPosition:    position,
			WindowLengthSlots: windowSlots,
			SlotsPerFrame:     uint16(slotsPerFrame),
			ValueTags:         append([]int64(nil), entry.ValueTags...),
			AreaScope:         entry.AreaScope,
		})
	}
	if err := validateResolvedOtherSI(out, windowLengthEnum); err != nil {
		return nil, err
	}
	return out, nil
}

func validateResolvedOtherSI(entries []SchedInfo, windowLengthEnum int64) error {
	if len(entries) == 0 {
		return nil
	}
	windowSlots, err := siWindowLengthSlots(windowLengthEnum)
	if err != nil {
		return err
	}

	raw := make([]config.SIEntry, 0, len(entries))
	rel15Count := 0
	rel17Count := 0
	for _, entry := range entries {
		raw = append(raw, config.SIEntry{
			SIBs: append([]int64(nil), entry.SIBs...), PeriodicityRF: entry.PeriodicityRF,
			ValueTags: append([]int64(nil), entry.ValueTags...), AreaScope: entry.AreaScope,
		})
		family, familyErr := (config.SIEntry{
			SIBs: entry.SIBs, PeriodicityRF: entry.PeriodicityRF,
		}).Family()
		if familyErr != nil {
			return familyErr
		}
		if family == config.SIListRel15 {
			rel15Count++
		} else {
			rel17Count++
		}
	}
	if err := (config.SIBGenConfig{OtherSI: &raw}).Validate(); err != nil {
		return err
	}
	if rel17Count > 0 && rel15Count == 0 {
		return fmt.Errorf(
			"Rel-17 schedulingInfoList2 requires the base si-SchedulingInfo carrying si-WindowLength")
	}

	nextRel15 := uint16(1)
	nextRel17 := uint16(rel15Count + 1)
	maxPeriodRF := uint16(0)
	for i, entry := range entries {
		family, _ := raw[i].Family()
		wantPosition := nextRel15
		if family == config.SIListRel15 {
			nextRel15++
		} else {
			wantPosition = nextRel17
			nextRel17++
		}
		if entry.WindowPosition != wantPosition {
			return fmt.Errorf(
				"Other-SI entry %d window_position=%d, want %d from actual encoded list order",
				i, entry.WindowPosition, wantPosition)
		}
		if entry.WindowLengthSlots != windowSlots {
			return fmt.Errorf(
				"Other-SI entry %d window_length_slots=%d disagrees with sib1.si_window_length physical value %d",
				i, entry.WindowLengthSlots, windowSlots)
		}
		if !validSISlotsPerFrame(entry.SlotsPerFrame) {
			return fmt.Errorf(
				"Other-SI entry %d slots_per_frame=%d must be one of 10,20,40,80",
				i, entry.SlotsPerFrame)
		}
		if i > 0 && entry.SlotsPerFrame != entries[0].SlotsPerFrame {
			return fmt.Errorf(
				"Other-SI entry %d slots_per_frame=%d disagrees with entry 0 value %d",
				i, entry.SlotsPerFrame, entries[0].SlotsPerFrame)
		}
		if _, err := siPeriodicityEnum(entry.PeriodicityRF); err != nil {
			return fmt.Errorf("Other-SI entry %d: %w", i, err)
		}
		x := uint64(entry.WindowPosition-1) * uint64(entry.WindowLengthSlots)
		periodSlots := uint64(entry.PeriodicityRF) * uint64(entry.SlotsPerFrame)
		if uint64(entry.WindowLengthSlots) > periodSlots {
			return fmt.Errorf(
				"Other-SI entry %d window length %d slots exceeds period %d slots",
				i, entry.WindowLengthSlots, periodSlots)
		}
		if x/uint64(entry.SlotsPerFrame) >= uint64(entry.PeriodicityRF) {
			return fmt.Errorf(
				"Other-SI entry %d window position %d has FLOOR(x/N) outside periodicity rf%d",
				i, entry.WindowPosition, entry.PeriodicityRF)
		}
		if x+uint64(entry.WindowLengthSlots) > periodSlots {
			return fmt.Errorf(
				"Other-SI entry %d window [%d,%d) crosses its rf%d recurrence boundary at slot %d",
				i, x, x+uint64(entry.WindowLengthSlots),
				entry.PeriodicityRF, periodSlots)
		}
		if entry.PeriodicityRF > maxPeriodRF {
			maxPeriodRF = entry.PeriodicityRF
		}
	}

	// All permitted periodicities are powers of two, so the largest is the
	// common recurrence horizon. Mark every physical slot in that horizon;
	// any second owner is an overlapping SI window and is rejected.
	horizon := int(maxPeriodRF) * int(entries[0].SlotsPerFrame)
	occupied := make([]int, horizon)
	for i, entry := range entries {
		x := int(entry.WindowPosition-1) * int(entry.WindowLengthSlots)
		periodSlots := int(entry.PeriodicityRF) * int(entry.SlotsPerFrame)
		for start := x; start < horizon; start += periodSlots {
			for slot := start; slot < start+int(entry.WindowLengthSlots); slot++ {
				if occupied[slot] != 0 {
					return fmt.Errorf(
						"Other-SI entries %d and %d overlap at absolute slot %d in the rf%d recurrence horizon",
						occupied[slot]-1, i, slot, maxPeriodRF)
				}
				occupied[slot] = i + 1
			}
		}
	}
	return nil
}
