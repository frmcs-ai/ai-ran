// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"

	runtime "github.com/makemytechnology/asn1go/pkg/runtime"
	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
	"github.com/mmt/mmt-studio-gnb/internal/protocolmeta"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

// E2NodeIdentity is the parsed GlobalE2NodeID for a gNB-CU.
type E2NodeIdentity struct {
	PLMN     [3]byte
	GNBID    uint64
	GNBIDLen uint8
}

// parseE2NodeIdentity accepts "<mccmnc>/<gnb-id>" with an explicit bit width.
func parseE2NodeIdentity(s string, gnbIDBits uint8) (E2NodeIdentity, error) {
	var id E2NodeIdentity
	if s == "" {
		return id, errors.New("e2ap: empty GlobalE2NodeID")
	}
	if gnbIDBits < 22 || gnbIDBits > 32 {
		return id, fmt.Errorf("e2ap: gNB-ID length %d is outside 22..32", gnbIDBits)
	}
	parts := strings.Split(s, "/")
	plmn, err := encodePLMN(parts[0])
	if len(parts) != 2 {
		return id, fmt.Errorf("e2ap: global_e2_node_id must be PLMN/gNB-ID")
	}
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
	return id, nil
}

func encodePLMN(s string) ([3]byte, error) {
	var out [3]byte
	if len(s) == 5 {
		s = s[:3] + "f" + s[3:]
	}
	if len(s) != 6 {
		return out, fmt.Errorf("e2ap: PLMN must be 5 or 6 digits, got %q", s)
	}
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

func (id E2NodeIdentity) HexPLMN() string { return hex.EncodeToString(id.PLMN[:]) }

// buildE2SetupRequest assembles the mandatory IEs per O-RAN.WG3.E2AP
// §8.1.3, advertising the CU shape: GlobalE2nodeID=GNB with no DU-ID,
// and an E2nodeComponentConfigAdditionList with one NG entry (CU is
// the NG-C endpoint toward the AMF).
func (m *Manager) buildE2SetupRequest() (*e2apgen.E2setupRequest, error) {
	if m.cfg.GlobalE2NodeID == "" {
		return nil, fmt.Errorf("e2ap: GlobalE2NodeID must be configured")
	}
	id, err := m.cfg.Identity()
	if err != nil {
		return nil, err
	}
	txID := int64(atomic.AddUint32(&m.txCounter, 1) % 256)
	return newE2SetupRequest(txID, id, m.cfg.RANFunctions), nil
}

func (m *Manager) sendE2SetupRequest() error {
	req, err := m.buildE2SetupRequest()
	if err != nil {
		return err
	}
	pdu, err := EncodePDU(PresentInitiatingMessage, ProcE2Setup, CriticalityReject, req)
	if err != nil {
		return err
	}
	if err := m.sendLogged(0, pdu); err != nil {
		return err
	}
	logpkg.Module(m.log, "e2ap.setup").Infof("E2SetupRequest TX queued from=CU-E2-node to=RIC %s stream=0 wire_bytes=%d next=await-E2Setup-outcome", protocolmeta.E2SetupRequestSummary(req), len(pdu))
	return nil
}

func newE2SetupRequest(txID int64, id E2NodeIdentity, fns []RANFunction) *e2apgen.E2setupRequest {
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

	// GlobalE2nodeID — CHOICE=GNB (CU shape: GNBDUID left unset).
	{
		gnbBS := bitStringFromUint(id.GNBID, id.GNBIDLen)
		gnbID := &e2apgen.GlobalE2nodeGNBID{
			GlobalGNBID: e2apgen.GlobalgNBID{
				PlmnId: e2apgen.PLMNIdentity(id.PLMN[:]),
				GnbId: e2apgen.GNBIDChoice{
					Present: e2apgen.GNBIDChoicePresentGnbID,
					GnbID:   &gnbBS,
				},
			},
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
			functionID, revision, ok := fn.Values()
			if !ok {
				continue
			}
			item := &e2apgen.RANfunctionItem{
				RanFunctionID:         e2apgen.RANfunctionID(int64(functionID)),
				RanFunctionDefinition: e2apgen.RANfunctionDefinition(fn.Definition),
				RanFunctionRevision:   e2apgen.RANfunctionRevision(int64(revision)),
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

	// E2nodeComponentConfigAdditionList — one NG entry advertising
	// that the CU terminates NG-C.
	{
		compID := e2apgen.E2nodeComponentID{
			Present:                        e2apgen.E2nodeComponentIDPresentE2nodeComponentInterfaceTypeNG,
			E2nodeComponentInterfaceTypeNG: &e2apgen.E2nodeComponentInterfaceNG{},
		}
		item := &e2apgen.E2nodeComponentConfigAdditionItem{
			E2nodeComponentInterfaceType: e2apgen.E2nodeComponentInterfaceType(0), // ng = 0 per §9.2.31
			E2nodeComponentID:            compID,
			E2nodeComponentConfiguration: e2apgen.E2nodeComponentConfiguration{},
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
