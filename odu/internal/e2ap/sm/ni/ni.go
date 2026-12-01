// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package ni implements the E2SM-NI (Network Interface) Service Model
// as an IndicationSource. Scope on the DU side: surface F1 / E1 / Xn
// interface counters into RIC Indications.
//
// Unlike the earlier scaffold (raw-u32 header + ad-hoc text message),
// indications now carry real E2SM-NI ASN.1 APER:
//
//   - IndicationHeader  — Format 1 with InterfaceType, the DU's
//     global identity (GlobalGNBDUID), direction, and a timestamp.
//   - IndicationMessage — Format 1; the NIMessage OCTET STRING holds
//     the counter snapshot in the shared countertext form.
package ni

import (
	"encoding/binary"
	"sync/atomic"
	"time"

	"github.com/makemytechnology/asn1go/pkg/runtime"
	nigen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2sm-ni"
	"github.com/mmt/mmt-studio-gnb/internal/e2sm/countertext"
	"github.com/mmt/mmt-studio-gnb/odu/internal/e2ap"
)

// CounterSource is the host hook NI asks for interface counters.
type CounterSource interface {
	InterfaceCounters() map[string]uint64
}

// Identity names the reporting node inside the indication header.
type Identity struct {
	PLMN     [3]byte // BCD-packed PLMN identity (TS 38.413 §9.3.3.5)
	GNBID    uint64
	GNBIDLen uint8
	GNBDUID  uint64 // TS 38.473 §9.3.1.9 (0..2^36-1)
}

// Indicator implements e2ap.IndicationSource. One instance per
// E2AP Manager; emits an E2SM-NI indication each reporting period.
type Indicator struct {
	src    CounterSource
	id     Identity
	sn     uint32
	period time.Duration
}

// New constructs an Indicator backed by `src`, reporting as `id`.
func New(src CounterSource, period time.Duration, id Identity) *Indicator {
	return &Indicator{src: src, period: period, id: id}
}

func (i *Indicator) header() *nigen.E2SMNIIndicationHeader {
	var ts nigen.NITimeStamp = make([]byte, 8)
	binary.BigEndian.PutUint64(ts, uint64(time.Now().UnixMilli()))
	return &nigen.E2SMNIIndicationHeader{
		Present: nigen.E2SMNIIndicationHeaderPresentIndicationHeaderFormat1,
		IndicationHeaderFormat1: &nigen.E2SMNIIndicationHeaderFormat1{
			InterfaceType: nigen.NIType_F1,
			InterfaceID: nigen.NIIdentifier{
				Present: nigen.NIIdentifierPresentGlobalGNBDUID,
				GlobalGNBDUID: &nigen.GlobalGNBDUID{
					GlobalNgRANID: nigen.GlobalNgRANID{
						Present: nigen.GlobalNGRANNodeIDPresentGNB,
						GNB: &nigen.GlobalgNBID{
							PlmnId: nigen.PLMNIdentity(i.id.PLMN[:]),
							GnbId: nigen.GNBIDChoice{
								Present: nigen.GNBIDChoicePresentGnbID,
								GnbID:   uintBitString(i.id.GNBID, i.id.GNBIDLen),
							},
						},
					},
					GNBDUID: nigen.GNBDUID(i.id.GNBDUID),
				},
			},
			InterfaceDirection: nigen.NIDirection_Both,
			Timestamp:          &ts,
		},
	}
}

func uintBitString(value uint64, bitLength uint8) *runtime.BitString {
	byteLength := (int(bitLength) + 7) / 8
	if byteLength == 0 {
		return &runtime.BitString{}
	}
	padding := uint(byteLength*8 - int(bitLength))
	shifted := value << padding
	out := make([]byte, byteLength)
	for idx := byteLength - 1; idx >= 0; idx-- {
		out[idx] = byte(shifted)
		shifted >>= 8
	}
	return &runtime.BitString{Bytes: out, BitLength: uint64(bitLength)}
}

// Produce implements e2ap.IndicationSource: APER-encoded E2SM-NI
// header + message.
func (i *Indicator) Produce(_ *e2ap.Subscription, _ e2ap.SubscribedAction) (header, message []byte, sn uint32, err error) {
	sn = atomic.AddUint32(&i.sn, 1)

	header, err = i.header().MarshalAPER()
	if err != nil {
		return nil, nil, sn, err
	}

	var counters map[string]uint64
	if i.src != nil {
		counters = i.src.InterfaceCounters()
	}
	msg := &nigen.E2SMNIIndicationMessage{
		Present: nigen.E2SMNIIndicationMessagePresentIndicationMessageFormat1,
		IndicationMessageFormat1: &nigen.E2SMNIIndicationMessageFormat1{
			InterfaceMessage: nigen.NIMessage(countertext.Encode(counters)),
		},
	}
	message, err = msg.MarshalAPER()
	if err != nil {
		return nil, nil, sn, err
	}
	return header, message, sn, nil
}
