// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"

	runtime "github.com/makemytechnology/asn1go/pkg/runtime"
	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
)

// E2NodeIdentity captures the parsed GlobalE2NodeID. The PLMN, gNB-ID value,
// bit width, and optional O-DU identifier all come from configuration.
type E2NodeIdentity struct {
	PLMN     [3]byte // wire PLMN octets; no local PLMN-encoding spec is present
	GNBID    uint64  // value constrained by the generated E2AP ASN.1 binding
	GNBIDLen uint8   // generated binding retains the 22..32-bit wire width
	DUID     uint64  // local TS 38.473 §9.3.1.9
	HasDUID  bool    // distinguishes an explicit zero from an omitted DU-ID
}

// ParseE2NodeIdentity parses "<mccmnc>/<gnb-id>[/<du-id>]". The gNB-ID bit
// length is an explicit configuration input because the checked-in generated
// E2AP binding retains a 22..32-bit BIT STRING width and an integer alone does
// not. This is codec validation, not local E2AP certification; see doc.go.
func ParseE2NodeIdentity(s string, gnbIDBits uint8) (E2NodeIdentity, error) {
	var id E2NodeIdentity
	if strings.TrimSpace(s) == "" {
		return id, errors.New("e2ap: empty GlobalE2NodeID")
	}
	if gnbIDBits < 22 || gnbIDBits > 32 {
		return id, fmt.Errorf("e2ap: gNB-ID length %d is outside 22..32", gnbIDBits)
	}
	parts := strings.Split(s, "/")
	if len(parts) != 2 && len(parts) != 3 {
		return id, fmt.Errorf("e2ap: global_e2_node_id must be PLMN/gNB-ID[/DU-ID]")
	}
	plmn, err := encodePLMN(parts[0])
	if err != nil {
		return id, err
	}
	id.PLMN = plmn
	id.GNBIDLen = gnbIDBits
	v, err := strconv.ParseUint(parts[1], 10, 64)
	if err != nil {
		return id, fmt.Errorf("e2ap: bad gNB-ID %q: %w", parts[1], err)
	}
	if v >= uint64(1)<<gnbIDBits {
		return id, fmt.Errorf("e2ap: gNB-ID %d does not fit in %d bits", v, gnbIDBits)
	}
	id.GNBID = v
	if len(parts) == 3 {
		v, err := strconv.ParseUint(parts[2], 10, 64)
		if err != nil {
			return id, fmt.Errorf("e2ap: bad gNB-DU-ID %q: %w", parts[2], err)
		}
		if v >= uint64(1)<<36 {
			return id, fmt.Errorf("e2ap: gNB-DU-ID %d is outside TS 38.473 range", v)
		}
		id.DUID = v
		id.HasDUID = true
	}
	return id, nil
}

// encodePLMN BCD-encodes an MCC/MNC string into the 3-byte form
// 3GPP TS 23.003 §2.2 mandates. For 2-digit MNC the high nibble of
// byte 1 is 0xF; for 3-digit MNC every nibble is filled.
func encodePLMN(s string) ([3]byte, error) {
	var out [3]byte
	if len(s) == 5 {
		s = s[:3] + "f" + s[3:]
	}
	if len(s) != 6 {
		return out, fmt.Errorf("e2ap: PLMN must be 5 or 6 digits, got %q", s)
	}
	// Spec layout: bits 8..5 of byte0 = MCC digit 2, bits 4..1 = MCC digit 1
	// byte1 nibble high = MNC digit 3 (or F), low = MCC digit 3
	// byte2 high = MNC digit 2, low = MNC digit 1
	digits := []byte{
		hexDigit(s[0]), hexDigit(s[1]), hexDigit(s[2]),
		hexDigit(s[3]), hexDigit(s[4]), hexDigit(s[5]),
	}
	for i, d := range digits {
		if d > 0xf {
			return out, fmt.Errorf("e2ap: PLMN non-hex char at pos %d: %q", i, s[i])
		}
	}
	out[0] = digits[1]<<4 | digits[0]
	out[1] = digits[3]<<4 | digits[2]
	out[2] = digits[5]<<4 | digits[4]
	return out, nil
}

func hexDigit(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c == 'f' || c == 'F':
		return 0xf
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10
	}
	return 0xff
}

// HexPLMN is exposed mostly so tests/log lines can render the
// PLMN field consistently across packages.
func (id E2NodeIdentity) HexPLMN() string { return hex.EncodeToString(id.PLMN[:]) }

// ───── E2 Setup Request IE builders ──────────────────────────────

// newE2SetupRequest assembles the IE shape used by the checked-in generated
// E2AP binding. O-RAN.WG3.TS.E2AP-R004-v08.00 is the local authority; the list
// below documents the implemented E2 Setup Request coverage:
//
//   - TransactionID                       (mandatory)
//   - GlobalE2nodeID (CHOICE = GNB)       (mandatory)
//   - RANfunctionsList (one per cfg fn)   (mandatory)
//   - E2nodeComponentConfigAdditionList   (mandatory; ≥1)
//
// `txID` is a per-association monotonic 0..255 counter; `id` is the
// parsed E2 Node identity; `fns` is the cfg-declared RAN function set;
// `f1Req`/`f1Resp` are the F1 component-config bytes (may be empty —
// the spec lets it be a placeholder while F1 itself is still booting).
func newE2SetupRequest(txID int64, id E2NodeIdentity, fns []RANFunction, f1Req, f1Resp []byte) *e2apgen.E2setupRequest {
	req := &e2apgen.E2setupRequest{}

	// TransactionID
	{
		v := e2apgen.TransactionID(txID)
		req.ProtocolIEs = append(req.ProtocolIEs, e2apgen.E2setupRequestIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdTransactionID),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.E2setupRequestIEsValue{
				Present:       e2apgen.E2setupRequestIEsValuePresentTransactionID,
				TransactionID: &v,
			},
		})
	}

	// GlobalE2nodeID — CHOICE=GNB.
	{
		gnbBitString := bitStringFromUint(id.GNBID, id.GNBIDLen)
		gnbID := &e2apgen.GlobalE2nodeGNBID{
			GlobalGNBID: e2apgen.GlobalgNBID{
				PlmnId: e2apgen.PLMNIdentity(id.PLMN[:]),
				GnbId: e2apgen.GNBIDChoice{
					Present: e2apgen.GNBIDChoicePresentGnbID,
					GnbID:   &gnbBitString,
				},
			},
		}
		if id.HasDUID {
			duID := e2apgen.GNBDUID(int64(id.DUID))
			gnbID.GNBDUID = &duID
		}
		gid := &e2apgen.GlobalE2nodeID{
			Present: e2apgen.GlobalE2nodeIDPresentGNB,
			GNB:     gnbID,
		}
		req.ProtocolIEs = append(req.ProtocolIEs, e2apgen.E2setupRequestIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdGlobalE2nodeID),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.E2setupRequestIEsValue{
				Present:        e2apgen.E2setupRequestIEsValuePresentGlobalE2nodeID,
				GlobalE2nodeID: gid,
			},
		})
	}

	// RANfunctionsList — one entry per advertised SM.
	if len(fns) > 0 {
		list := make(e2apgen.RANfunctionsList, 0, len(fns))
		for _, fn := range fns {
			functionID, ok := fn.FunctionID()
			if !ok || fn.Revision == nil {
				continue
			}
			item := &e2apgen.RANfunctionItem{
				RanFunctionID:         e2apgen.RANfunctionID(int64(functionID)),
				RanFunctionDefinition: e2apgen.RANfunctionDefinition(fn.Definition),
				RanFunctionRevision:   e2apgen.RANfunctionRevision(int64(*fn.Revision)),
				RanFunctionOID:        e2apgen.RANfunctionOID(fn.OID),
			}
			list = append(list, e2apgen.RANfunctionItemIEsEntry{
				Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionItem),
				Criticality: e2apgen.Criticality(CriticalityReject),
				Value: e2apgen.RANfunctionItemIEsValue{
					Present:         e2apgen.RANfunctionItemIEsValuePresentRANfunctionItem,
					RANfunctionItem: item,
				},
			})
		}
		req.ProtocolIEs = append(req.ProtocolIEs, e2apgen.E2setupRequestIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdRANfunctionsAdded),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.E2setupRequestIEsValue{
				Present:          e2apgen.E2setupRequestIEsValuePresentRANfunctionsList,
				RANfunctionsList: &list,
			},
		})
	}

	// E2nodeComponentConfigAdditionList — F1 (always present on an O-DU).
	{
		duID := e2apgen.GNBDUID(int64(id.DUID))
		compID := e2apgen.E2nodeComponentID{
			Present:                        e2apgen.E2nodeComponentIDPresentE2nodeComponentInterfaceTypeF1,
			E2nodeComponentInterfaceTypeF1: &e2apgen.E2nodeComponentInterfaceF1{GNBDUID: duID},
		}
		item := &e2apgen.E2nodeComponentConfigAdditionItem{
			E2nodeComponentInterfaceType: e2apgen.E2nodeComponentInterfaceType(3), // f1 = 3 per §9.2.31
			E2nodeComponentID:            compID,
			E2nodeComponentConfiguration: e2apgen.E2nodeComponentConfiguration{
				E2nodeComponentRequestPart:  f1Req,
				E2nodeComponentResponsePart: f1Resp,
			},
		}
		list := e2apgen.E2nodeComponentConfigAdditionList{
			{
				Id:          e2apgen.ProtocolIEID(e2apgen.IdE2nodeComponentConfigAdditionItem),
				Criticality: e2apgen.Criticality(CriticalityReject),
				Value: e2apgen.E2nodeComponentConfigAdditionItemIEsValue{
					Present:                           e2apgen.E2nodeComponentConfigAdditionItemIEsValuePresentE2nodeComponentConfigAdditionItem,
					E2nodeComponentConfigAdditionItem: item,
				},
			},
		}
		req.ProtocolIEs = append(req.ProtocolIEs, e2apgen.E2setupRequestIEsEntry{
			Id:          e2apgen.ProtocolIEID(e2apgen.IdE2nodeComponentConfigAddition),
			Criticality: e2apgen.Criticality(CriticalityReject),
			Value: e2apgen.E2setupRequestIEsValue{
				Present:                           e2apgen.E2setupRequestIEsValuePresentE2nodeComponentConfigAdditionList,
				E2nodeComponentConfigAdditionList: &list,
			},
		})
	}

	return req
}

// bitStringFromUint produces a runtime.BitString carrying the low
// `bits` bits of `v`, MSB-first into the byte slice.
func bitStringFromUint(v uint64, bits uint8) runtime.BitString {
	if bits == 0 {
		return runtime.BitString{}
	}
	nbytes := (int(bits) + 7) / 8
	out := make([]byte, nbytes)
	// Shift so the high bit lands at bit 7 of byte 0.
	shift := uint(nbytes*8) - uint(bits)
	v <<= shift
	for i := 0; i < nbytes; i++ {
		out[nbytes-1-i] = byte(v >> (8 * uint(i)))
	}
	return runtime.BitString{Bytes: out, BitLength: uint64(bits)}
}
