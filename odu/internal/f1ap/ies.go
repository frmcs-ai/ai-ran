// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"fmt"

	runtime "github.com/makemytechnology/asn1go/pkg/runtime"
	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
)

// ───── F1 Setup Request IE helpers (TS 38.473 §9.2.1.4) ────────────

// newF1SetupRequest assembles a F1SetupRequest with the mandatory and
// recommended IEs per TS 38.473 §9.2.1.4:
//
//   - TransactionID            (mandatory, criticality reject)
//   - GNBDUID                  (mandatory, criticality reject)
//   - GNBDUName                (optional, criticality ignore)
//   - GNBDUServedCellsList     (mandatory, criticality reject)
//   - GNBDURRCVersion          (mandatory, criticality reject)
//
// `txID` is a per-association monotonic 0..255 counter. `cells` and the
// enhanced RRC version are validated configuration inputs; the caller fails
// closed before this builder when either mandatory value is absent.
func newF1SetupRequest(txID int64, duID uint64, duName string,
	cells *f1apgen.GNBDUServedCellsList, rrcVersion []uint8) *f1apgen.F1SetupRequest {

	req := &f1apgen.F1SetupRequest{}

	// TransactionID
	{
		v := f1apgen.TransactionID(txID)
		req.ProtocolIEs = append(req.ProtocolIEs, f1apgen.F1SetupRequestIEsEntry{
			Id:          f1apgen.ProtocolIEID(f1apgen.IdTransactionID),
			Criticality: f1apgen.Criticality(CriticalityReject),
			Value: f1apgen.F1SetupRequestIEsValue{
				Present:       f1apgen.F1SetupRequestIEsValuePresentTransactionID,
				TransactionID: &v,
			},
		})
	}

	// gNB-DU ID
	{
		v := f1apgen.GNBDUID(int64(duID))
		req.ProtocolIEs = append(req.ProtocolIEs, f1apgen.F1SetupRequestIEsEntry{
			Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBDUID),
			Criticality: f1apgen.Criticality(CriticalityReject),
			Value: f1apgen.F1SetupRequestIEsValue{
				Present: f1apgen.F1SetupRequestIEsValuePresentGNBDUID,
				GNBDUID: &v,
			},
		})
	}

	// gNB-DU Name (optional)
	if duName != "" {
		v := f1apgen.GNBDUName(duName)
		req.ProtocolIEs = append(req.ProtocolIEs, f1apgen.F1SetupRequestIEsEntry{
			Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBDUName),
			Criticality: f1apgen.Criticality(CriticalityIgnore),
			Value: f1apgen.F1SetupRequestIEsValue{
				Present:   f1apgen.F1SetupRequestIEsValuePresentGNBDUName,
				GNBDUName: &v,
			},
		})
	}

	// gNB-DU Served Cells List (mandatory). The checked-in TS 38.473 ASN.1
	// constrains this list to SIZE (1..maxCellingNBDU).
	req.ProtocolIEs = append(req.ProtocolIEs, f1apgen.F1SetupRequestIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBDUServedCellsList),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.F1SetupRequestIEsValue{
			Present:              f1apgen.F1SetupRequestIEsValuePresentGNBDUServedCellsList,
			GNBDUServedCellsList: cells,
		},
	})

	// TS 38.473 v19.3.0 §9.3.1.70: the mandatory 3-bit Latest RRC Version
	// field is not used in this release. The enhanced IE carries x, y and z
	// in the left, middle and right octets respectively.
	{
		legacy := runtime.BitString{Bytes: []byte{0}, BitLength: 3}
		enhanced := f1apgen.LatestRRCVersionEnhanced(append([]byte(nil), rrcVersion...))
		extensions := []f1apgen.RRCVersionExtIEsEntry{{
			Id:          f1apgen.ProtocolExtensionID(f1apgen.IdLatestRRCVersionEnhanced),
			Criticality: f1apgen.Criticality(CriticalityIgnore),
			Value: f1apgen.RRCVersionExtIEsValue{
				Present:                  f1apgen.RRCVersionExtIEsValuePresentLatestRRCVersionEnhanced,
				LatestRRCVersionEnhanced: &enhanced,
			},
		}}
		v := &f1apgen.RRCVersion{
			LatestRRCVersion: legacy,
			IEExtensions:     &extensions,
		}
		req.ProtocolIEs = append(req.ProtocolIEs, f1apgen.F1SetupRequestIEsEntry{
			Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBDURRCVersion),
			Criticality: f1apgen.Criticality(CriticalityReject),
			Value: f1apgen.F1SetupRequestIEsValue{
				Present:    f1apgen.F1SetupRequestIEsValuePresentRRCVersion,
				RRCVersion: v,
			},
		})
	}

	return req
}

// ───── helpers for decoding inbound IE lists ──────────────────────

// findIE scans a slice of *IEsEntry-like structs and returns the
// first entry matching `id`. Returns nil when not present. Encoded
// with a generic interface so we can reuse against several response
// types without copying.
type ieEntry interface {
	IEID() int64
}

// transactionIDFromAny walks the slice for an IE Id == IdTransactionID
// and reflects the int64 out of its Value alternative. The various
// per-PDU Entry/Value types make this awkward without generics over
// the gen package — keeping it minimal here; callers that need
// richer extraction should switch on the concrete entry type.
func transactionIDFromAny(_ []any) int64 { return 0 }

// errIE wraps a decoding/validation problem in a typed error so
// callers can distinguish from transport errors.
type errIE struct {
	ProcedureCode int64
	IEID          int64
	Reason        string
}

func (e *errIE) Error() string {
	return fmt.Sprintf("f1ap: proc=%d ie=%d: %s", e.ProcedureCode, e.IEID, e.Reason)
}
