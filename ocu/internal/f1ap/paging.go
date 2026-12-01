// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// RAN paging helpers (TS 38.473 §8.7 Paging). A UE parked in
// RRC_INACTIVE is addressed by the I-RNTI the CU allocated at
// suspension (TS 38.331 §5.3.8.3 suspendConfig); the F1AP
// PagingIdentity carries it as RANUEPagingIdentity (§9.3.1.62).
package f1ap

import (
	"fmt"

	runtime "github.com/makemytechnology/asn1go/pkg/runtime"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
)

// BuildRANUEPagingIdentity wraps a 40-bit full I-RNTI (TS 38.331
// §6.3.2 I-RNTI-Value) into the F1AP PagingIdentity choice
// (TS 38.473 §9.3.1.62, RANUEPagingIdentity arm).
func BuildRANUEPagingIdentity(fullIRNTI uint64) *f1apgen.PagingIdentity {
	b := make([]byte, 5) // 40 bits MSB-first
	for i := 0; i < 5; i++ {
		b[i] = byte(fullIRNTI >> uint(32-8*i))
	}
	return &f1apgen.PagingIdentity{
		Present: f1apgen.PagingIdentityPresentRANUEPagingIdentity,
		RANUEPagingIdentity: &f1apgen.RANUEPagingIdentity{
			IRNTI: runtime.BitString{Bytes: b, BitLength: 40},
		},
	}
}

// BuildCNUEPagingIdentity wraps a 48-bit 5G-S-TMSI (TS 23.003 §2.10)
// into the F1AP PagingIdentity choice (TS 38.473 §9.3.1.62,
// CNUEPagingIdentity arm) — used for CN paging relayed from an N2
// Paging. tmsi48 is the 6-octet 5G-S-TMSI (AMFSetID|AMFPointer|5G-TMSI).
func BuildCNUEPagingIdentity(tmsi48 []byte) *f1apgen.PagingIdentity {
	b := make([]byte, 6)
	copy(b, tmsi48)
	return &f1apgen.PagingIdentity{
		Present: f1apgen.PagingIdentityPresentCNUEPagingIdentity,
		CNUEPagingIdentity: &f1apgen.CNUEPagingIdentity{
			Present:    f1apgen.CNUEPagingIdentityPresentFiveGSTMSI,
			FiveGSTMSI: &runtime.BitString{Bytes: b, BitLength: 48},
		},
	}
}

// PageAllDUs sends an F1AP Paging (TS 38.473 §8.7) to every DU this
// CU is associated with. RAN paging for an INACTIVE UE goes to all
// cells of the RAN notification area; with no per-cell RNA tracking
// the CU pages its whole DU set (the RNA upper bound). Returns the
// number of DUs paged; an error only if every send failed.
func (m *Manager) PageAllDUs(pi *f1apgen.PagingIdentity, cells *f1apgen.PagingCellList) (int, error) {
	dus := m.dus.Snapshot()
	if len(dus) == 0 {
		return 0, fmt.Errorf("f1ap: no DU associations to page")
	}
	sent := 0
	var lastErr error
	for i := range dus {
		if err := m.SendPaging(dus[i].Assoc, pi, cells); err != nil {
			lastErr = err
			m.log.Warnf("[f1ap] paging DU assoc=%d: %v", dus[i].Assoc, err)
			continue
		}
		sent++
	}
	if sent == 0 {
		return 0, lastErr
	}
	return sent, nil
}
