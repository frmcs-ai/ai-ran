// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rc

import (
	rcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2sm-rc"
)

// E2SM-RC Control Header / Message decoders generated from the local
// codecs/api/asn1/e2sm-rc schema.
//
// Spec reference: O-RAN.WG3.TS.E2SM-RC-R004-v09.00 §7.4.
//
// Header Format 1 carries:
//   - UEID (CHOICE; we only consume gNB-UE today)
//   - RIC Style Type        (1=Radio Bearer, 2=QoS, 3=Mobility, ...)
//   - RIC Control Action ID (per-style action)
//   - RIC Control Decision  (optional)
//
// Message Format 1 carries a list of (RAN parameter ID → value)
// pairs. The dispatcher uses style+action+params to decide which
// action to invoke.

// Header is the parsed CU-side view of an E2SM-RC Control Header.
type Header struct {
	StyleType   int64
	ActionID    int64
	Decision    int64 // -1 if absent
	AMFUENGAPID uint64
	RANUENGAPID uint64
	XnUEID      int64 // 0 if absent
}

// DecodeControlHeader decodes the OCTET STRING the RIC sends as
// Control Header. Only Format 1 is supported today; unsupported
// formats return an error so the dispatcher can ack-with-failure.
func DecodeControlHeader(enc []byte) (Header, error) {
	h1 := &rcgen.E2SMRCControlHeaderFormat1{}
	if err := h1.UnmarshalAPER(enc); err != nil {
		return Header{}, err
	}
	out := Header{
		StyleType: int64(h1.RicStyleType),
		ActionID:  int64(h1.RicControlActionID),
		Decision:  -1,
	}
	if h1.RicControlDecision != nil {
		out.Decision = *h1.RicControlDecision
	}
	// Pull whatever UE identity we can — the dispatcher cares
	// about RAN UE NGAP ID (mapped via the orchestrator) or the
	// XnAP UE ID (TS 38.423 clause 8.2 handover FSM key).
	if h1.UeID.Present == rcgen.UEIDPresentGNBUEID && h1.UeID.GNBUEID != nil {
		g := h1.UeID.GNBUEID
		out.AMFUENGAPID = uint64(g.AmfUENGAPID)
		if g.MNGRANUEXnAPID != nil {
			out.XnUEID = int64(*g.MNGRANUEXnAPID)
		}
	}
	return out, nil
}

// ParamValue is the decoded primitive value for one RAN parameter.
type ParamValue struct {
	Integer    int64
	OctetStr   []byte
	BitStr     []byte
	HasInteger bool
}

// DecodeControlMessage decodes the Message OCTET STRING (Format 1)
// into a flat map keyed by RAN parameter ID.
//
// Format 1 lists each parameter as (ID, Value); we walk the list
// and return scalar Integer / OCTET STRING / BIT STRING values the
// dispatcher can consume directly. Nested structures
// (RANParameterValueType-Structure / List) are skipped — dispatch
// for those is added if a specific control action needs it.
func DecodeControlMessage(enc []byte) (map[int64]ParamValue, error) {
	msg1 := &rcgen.E2SMRCControlMessageFormat1{}
	if err := msg1.UnmarshalAPER(enc); err != nil {
		return nil, err
	}
	out := make(map[int64]ParamValue, len(msg1.RanPList))
	for _, item := range msg1.RanPList {
		id := int64(item.RanParameterID)
		pv := decodeParamValue(item.RanParameterValueType)
		out[id] = pv
	}
	return out, nil
}

func decodeParamValue(v rcgen.RANParameterValueType) ParamValue {
	switch v.Present {
	case rcgen.RANParameterValueTypePresentRanPChoiceElementTrue:
		if v.RanPChoiceElementTrue != nil && v.RanPChoiceElementTrue.RanParameterValue.Present == rcgen.RANParameterValuePresentValueInt {
			i := v.RanPChoiceElementTrue.RanParameterValue.ValueInt
			if i != nil {
				return ParamValue{Integer: int64(*i), HasInteger: true}
			}
		}
		if v.RanPChoiceElementTrue != nil && v.RanPChoiceElementTrue.RanParameterValue.Present == rcgen.RANParameterValuePresentValueOctS {
			os := v.RanPChoiceElementTrue.RanParameterValue.ValueOctS
			if os != nil {
				return ParamValue{OctetStr: []byte(*os)}
			}
		}
	case rcgen.RANParameterValueTypePresentRanPChoiceElementFalse:
		if v.RanPChoiceElementFalse != nil && v.RanPChoiceElementFalse.RanParameterValue != nil {
			rv := v.RanPChoiceElementFalse.RanParameterValue
			if rv.Present == rcgen.RANParameterValuePresentValueInt && rv.ValueInt != nil {
				return ParamValue{Integer: int64(*rv.ValueInt), HasInteger: true}
			}
		}
	}
	return ParamValue{}
}
