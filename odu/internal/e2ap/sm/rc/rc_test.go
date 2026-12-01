// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rc

import (
	"testing"

	rcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2sm-rc"
)

func intVal(v int64) rcgen.RANParameterValue {
	return rcgen.RANParameterValue{
		Present:  rcgen.RANParameterValuePresentValueInt,
		ValueInt: &v,
	}
}

// scalarItem builds an ElementTrue (scalar) STRUCTURE item.
func scalarItem(id uint32, v int64) rcgen.RANParameterSTRUCTUREItem {
	val := intVal(v)
	return rcgen.RANParameterSTRUCTUREItem{
		RanParameterID: rcgen.RANParameterID(id),
		RanParameterValueType: rcgen.RANParameterValueType{
			Present: rcgen.RANParameterValueTypePresentRanPChoiceElementTrue,
			RanPChoiceElementTrue: &rcgen.RANParameterValueTypeChoiceElementTrue{
				RanParameterValue: val,
			},
		},
	}
}

func topScalar(id uint32, v int64) rcgen.E2SMRCControlMessageFormat1Item {
	val := intVal(v)
	return rcgen.E2SMRCControlMessageFormat1Item{
		RanParameterID: rcgen.RANParameterID(id),
		RanParameterValueType: rcgen.RANParameterValueType{
			Present: rcgen.RANParameterValueTypePresentRanPChoiceElementTrue,
			RanPChoiceElementTrue: &rcgen.RANParameterValueTypeChoiceElementTrue{
				RanParameterValue: val,
			},
		},
	}
}

// TestFlattenParamsRecursesStructure — scalars nested in a STRUCTURE
// are reachable by their own RAN Parameter ID (previously dropped).
func TestFlattenParamsRecursesStructure(t *testing.T) {
	items := []rcgen.E2SMRCControlMessageFormat1Item{
		topScalar(RanPIDMaxPRBPolicyRatio, 60),
		{
			RanParameterID: rcgen.RANParameterID(100),
			RanParameterValueType: rcgen.RANParameterValueType{
				Present: rcgen.RANParameterValueTypePresentRanPChoiceStructure,
				RanPChoiceStructure: &rcgen.RANParameterValueTypeChoiceStructure{
					RanParameterStructure: rcgen.RANParameterSTRUCTURE{
						SequenceOfRanParameters: []rcgen.RANParameterSTRUCTUREItem{
							scalarItem(RanPIDSliceSST, 1),
							scalarItem(RanPIDSliceSD, 66),
						},
					},
				},
			},
		},
	}

	params := flattenParams(items)
	if got := paramInt(params, RanPIDMaxPRBPolicyRatio); got != 60 {
		t.Errorf("top-level PRBRatio = %d, want 60", got)
	}
	if got := paramInt(params, RanPIDSliceSST); got != 1 {
		t.Errorf("nested SliceSST = %d, want 1 (was dropped before)", got)
	}
	if got := paramInt(params, RanPIDSliceSD); got != 66 {
		t.Errorf("nested SliceSD = %d, want 66 (was dropped before)", got)
	}
}

// TestFlattenParamsRecursesList — scalars nested inside a LIST of
// STRUCTUREs are reachable; last entry wins for a repeated ID.
func TestFlattenParamsRecursesList(t *testing.T) {
	items := []rcgen.E2SMRCControlMessageFormat1Item{
		{
			RanParameterID: rcgen.RANParameterID(200),
			RanParameterValueType: rcgen.RANParameterValueType{
				Present: rcgen.RANParameterValueTypePresentRanPChoiceList,
				RanPChoiceList: &rcgen.RANParameterValueTypeChoiceList{
					RanParameterList: rcgen.RANParameterLIST{
						ListOfRanParameter: []rcgen.RANParameterSTRUCTURE{
							{SequenceOfRanParameters: []rcgen.RANParameterSTRUCTUREItem{
								scalarItem(RanPIDDRBID, 5),
							}},
							{SequenceOfRanParameters: []rcgen.RANParameterSTRUCTUREItem{
								scalarItem(RanPIDDRBID, 7),
							}},
						},
					},
				},
			},
		},
	}

	params := flattenParams(items)
	if got := paramInt(params, RanPIDDRBID); got != 7 {
		t.Errorf("nested DRBID = %d, want 7 (last list entry wins)", got)
	}
}

// TestFlattenParamsDeepNesting — a STRUCTURE inside a STRUCTURE still
// surfaces its leaf.
func TestFlattenParamsDeepNesting(t *testing.T) {
	inner := rcgen.RANParameterSTRUCTUREItem{
		RanParameterID: rcgen.RANParameterID(300),
		RanParameterValueType: rcgen.RANParameterValueType{
			Present: rcgen.RANParameterValueTypePresentRanPChoiceStructure,
			RanPChoiceStructure: &rcgen.RANParameterValueTypeChoiceStructure{
				RanParameterStructure: rcgen.RANParameterSTRUCTURE{
					SequenceOfRanParameters: []rcgen.RANParameterSTRUCTUREItem{
						scalarItem(RanPIDMaxUEs, 128),
					},
				},
			},
		},
	}
	items := []rcgen.E2SMRCControlMessageFormat1Item{
		{
			RanParameterID: rcgen.RANParameterID(400),
			RanParameterValueType: rcgen.RANParameterValueType{
				Present: rcgen.RANParameterValueTypePresentRanPChoiceStructure,
				RanPChoiceStructure: &rcgen.RANParameterValueTypeChoiceStructure{
					RanParameterStructure: rcgen.RANParameterSTRUCTURE{
						SequenceOfRanParameters: []rcgen.RANParameterSTRUCTUREItem{inner},
					},
				},
			},
		},
	}
	params := flattenParams(items)
	if got := paramInt(params, RanPIDMaxUEs); got != 128 {
		t.Errorf("deeply-nested MaxUEs = %d, want 128", got)
	}
}
