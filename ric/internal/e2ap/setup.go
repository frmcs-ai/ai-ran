// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"encoding/hex"
	"fmt"

	runtime "github.com/makemytechnology/asn1go/pkg/runtime"
	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
)

// RICIdentity contains exactly the shape in checked-in
// codecs/api/asn1/e2ap/E2AP-IEs.asn: GlobalRIC-ID carries PLMN-Identity
// OCTET STRING (SIZE(3)) and ric-ID BIT STRING (SIZE(20)). That ASN.1 fixes
// shape only; it does not authorize deriving E2AP octets from display MCC/MNC.
type RICIdentity struct {
	PLMN  [3]byte
	RICID uint32 // 20 bits
}

func parseRICID(plmnHex string, ricID uint32) (RICIdentity, error) {
	var id RICIdentity
	raw, err := hex.DecodeString(plmnHex)
	if err != nil || len(raw) != 3 {
		return id, fmt.Errorf("e2ap: plmn_identity_hex must encode exactly 3 octets")
	}
	if ricID > (1<<20)-1 {
		return id, fmt.Errorf("e2ap: ric_id %d exceeds the generated codec's 20-bit field", ricID)
	}
	copy(id.PLMN[:], raw)
	id.RICID = ricID
	return id, nil
}

func (id RICIdentity) HexPLMN() string { return hex.EncodeToString(id.PLMN[:]) }

type ranFunctionRef struct {
	ID       uint16
	Revision uint16
}

// buildE2SetupResponse assembles the fields represented by the checked-in
// generated E2setupResponse codec:
//
//   - TransactionID                    (mandatory, echoed from req)
//   - GlobalRICID                       (mandatory; the RIC's identity)
//   - RANfunctionsIDList                (optional; accepted functions)
//
// Local authority: O-RAN.WG3.TS.E2AP-R004-v08.00. The checked-in
// E2AP-IEs.asn constrains RANfunctionRevision to 0..4095; acceptedFns preserves
// each admitted node-supplied revision and synthesizes no revision.
func buildE2SetupResponse(txID int64, ric RICIdentity, acceptedFns []ranFunctionRef) *e2apgen.E2setupResponse {
	resp := &e2apgen.E2setupResponse{}

	// TransactionID
	{
		v := e2apgen.TransactionID(txID)
		resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.E2setupResponseIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdTransactionID),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.E2setupResponseIEsValue{
				Present:       e2apgen.E2setupResponseIEsValuePresentTransactionID,
				TransactionID: &v,
			},
		})
	}

	// GlobalRICID
	{
		bs := bitStringFromUint(uint64(ric.RICID), 20)
		gid := &e2apgen.GlobalRICID{
			PLMNIdentity: e2apgen.PLMNIdentity(ric.PLMN[:]),
			RicID:        bs,
		}
		resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.E2setupResponseIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdGlobalRICID),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.E2setupResponseIEsValue{
				Present:     e2apgen.E2setupResponseIEsValuePresentGlobalRICID,
				GlobalRICID: gid,
			},
		})
	}

	// RANfunctionsIDList (accepted)
	if len(acceptedFns) > 0 {
		list := make(e2apgen.RANfunctionsIDList, 0, len(acceptedFns))
		for _, fn := range acceptedFns {
			id := e2apgen.RANfunctionID(int64(fn.ID))
			rev := e2apgen.RANfunctionRevision(int64(fn.Revision))
			list = append(list, e2apgen.RANfunctionIDItemIEsEntry{
				Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionIDItem),
				Criticality: e2apgen.Criticality(CriticalityIgnore),
				Value: e2apgen.RANfunctionIDItemIEsValue{
					Present: e2apgen.RANfunctionIDItemIEsValuePresentRANfunctionIDItem,
					RANfunctionIDItem: &e2apgen.RANfunctionIDItem{
						RanFunctionID:       id,
						RanFunctionRevision: rev,
					},
				},
			})
		}
		resp.ProtocolIEs = append(resp.ProtocolIEs, e2apgen.E2setupResponseIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionsAccepted),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.E2setupResponseIEsValue{
				Present:            e2apgen.E2setupResponseIEsValuePresentRANfunctionsIDList,
				RANfunctionsIDList: &list,
			},
		})
	}

	return resp
}

func bitStringFromUint(v uint64, bits uint8) runtime.BitString {
	if bits == 0 {
		return runtime.BitString{}
	}
	nbytes := (int(bits) + 7) / 8
	out := make([]byte, nbytes)
	shift := uint(nbytes*8) - uint(bits)
	v <<= shift
	for i := 0; i < nbytes; i++ {
		out[nbytes-1-i] = byte(v >> (8 * uint(i)))
	}
	return runtime.BitString{Bytes: out, BitLength: uint64(bits)}
}
