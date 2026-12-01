// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	runtime "github.com/makemytechnology/asn1go/pkg/runtime"
	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
)

// GlobalGNBIdentity captures the parsed Global gNB ID — the same
// information NGAP advertises as `GlobalRANNodeID = CHOICE { gNB }`.
// Config carries it as the slash-separated string
// `<mccmnc>/<gnb-id>/<bit-length>` (for example `00101/12345/24`).
// The bit length is mandatory deployment input; this parser does not invent
// an identity component. Checked-in TS 38.413 v19.3.0 clause 9.3.1.6 defines
// the gNB-ID choice as BIT STRING (SIZE (22..32)); the validation below
// enforces that exact locally verified range.
type GlobalGNBIdentity struct {
	PLMN     [3]byte
	GNBID    uint64
	GNBIDLen uint8
}

func parseGlobalGNBID(s string) (GlobalGNBIdentity, error) {
	var id GlobalGNBIdentity
	if s == "" {
		return id, errors.New("ngap: empty GlobalGNBID")
	}
	parts := strings.Split(s, "/")
	if len(parts) != 3 {
		return id, errors.New("ngap: GlobalGNBID must be <mccmnc>/<gnb-id>/<bit-length>")
	}
	plmn, err := encodePLMN(parts[0])
	if err != nil {
		return id, err
	}
	id.PLMN = plmn
	n, err := strconv.ParseUint(parts[2], 10, 8)
	if err != nil {
		return id, fmt.Errorf("ngap: bad gNB-ID length %q: %w", parts[2], err)
	}
	if n < 22 || n > 32 {
		return id, fmt.Errorf("ngap: gNB-ID length %d out of range (22..32)", n)
	}
	id.GNBIDLen = uint8(n)
	v, err := strconv.ParseUint(parts[1], 10, 32)
	if err != nil {
		return id, fmt.Errorf("ngap: bad gNB-ID %q: %w", parts[1], err)
	}
	if v >= (uint64(1) << id.GNBIDLen) {
		return id, fmt.Errorf("ngap: gNB-ID %d does not fit in %d bits", v, id.GNBIDLen)
	}
	id.GNBID = v
	return id, nil
}

// ParseGlobalGNBIdentity exposes the single TS 23.003 PLMN encoder used by
// NGAP so the mandatory E1 Serving-PLMN cannot diverge from the NG identity.
func ParseGlobalGNBIdentity(s string) (GlobalGNBIdentity, error) {
	return parseGlobalGNBID(s)
}

// encodePLMN — TS 23.003 §2.2 BCD encoding (mirrors odu/internal/e2ap).
func encodePLMN(s string) ([3]byte, error) {
	var out [3]byte
	if len(s) == 5 {
		s = s[:3] + "f" + s[3:]
	}
	if len(s) != 6 {
		return out, fmt.Errorf("ngap: PLMN must be 5 or 6 digits, got %q", s)
	}
	digits := []byte{
		hexDigit(s[0]), hexDigit(s[1]), hexDigit(s[2]),
		hexDigit(s[3]), hexDigit(s[4]), hexDigit(s[5]),
	}
	for i, d := range digits {
		if d > 0xf {
			return out, fmt.Errorf("ngap: PLMN non-hex char at pos %d: %q", i, s[i])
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

// TAEntry binds a 3-octet TAC + supported slice list per PLMN. The
// SupportedTAList in NGSetupRequest is one TAEntry per TAC.
type TAEntry struct {
	TAC   [3]byte
	PLMN  [3]byte
	Slice []SNSSAI
}

// NewTAEntry builds a supported TA from the O1 mmtNgSetupPolicy text
// forms: the PLMN as 5 or 6 decimal digits (TS 23.003 clause 2.2 BCD on
// the wire) and the 3-octet TAC as six hexadecimal digits.
func NewTAEntry(plmn, tac string, slices []SNSSAI) (TAEntry, error) {
	p, err := encodePLMN(plmn)
	if err != nil {
		return TAEntry{}, err
	}
	t, err := parseTAC(tac)
	if err != nil {
		return TAEntry{}, err
	}
	return TAEntry{PLMN: p, TAC: t, Slice: slices}, nil
}

// NewSNSSAI builds an S-NSSAI from the O1 text form of the SD, xx:xx:xx
// (the TS 28.541 pLMNInfoList sd form); nil is an SD-less slice.
func NewSNSSAI(sst uint8, sd *string) (SNSSAI, error) {
	out := SNSSAI{SST: sst}
	if sd == nil {
		return out, nil
	}
	parts := strings.Split(strings.TrimSpace(*sd), ":")
	if len(parts) != 3 {
		return out, fmt.Errorf("ngap: sd %q must be xx:xx:xx", *sd)
	}
	var b [3]byte
	for i, part := range parts {
		v, err := strconv.ParseUint(part, 16, 8)
		if err != nil || len(part) != 2 {
			return out, fmt.Errorf("ngap: sd %q must be xx:xx:xx hexadecimal octets", *sd)
		}
		b[i] = byte(v)
	}
	out.SD = &b
	return out, nil
}

// parseTAC decodes the canonical six-hex-digit representation of the
// 3-octet Tracking Area Code (for example "000001"). A decimal retry
// would make the same text resolve to different TAC values.
func parseTAC(s string) ([3]byte, error) {
	var out [3]byte
	s = strings.TrimSpace(s)
	if len(s) != 6 {
		return out, errors.New("ngap: TAC must contain exactly six hexadecimal digits")
	}
	v, err := strconv.ParseUint(s, 16, 24)
	if err != nil {
		return out, fmt.Errorf("ngap: invalid hexadecimal TAC %q", s)
	}
	out[0], out[1], out[2] = byte(v>>16), byte(v>>8), byte(v)
	return out, nil
}

// SNSSAI is the 5G slice identifier (SST + optional 3-octet SD).
type SNSSAI struct {
	SST byte
	SD  *[3]byte // nil = SD absent
}

// newNGSetupRequest builds the mandatory IE list per TS 38.413 §9.2.6.1:
//   - GlobalRANNodeID (CHOICE = gNB)
//   - RANNodeName (optional but recommended)
//   - SupportedTAList (≥1)
//   - DefaultPagingDRX
//
// The caller validates that `tas` and each advertised slice list are non-empty
// before encoding; incomplete bootstrap data is never placed on the wire.
func newNGSetupRequest(id GlobalGNBIdentity, nodeName string, tas []TAEntry, pagingDRX int64) *ngapgen.NGSetupRequest {
	req := &ngapgen.NGSetupRequest{}

	// GlobalRANNodeID → gNB
	{
		bs := bitStringFromUint(id.GNBID, id.GNBIDLen)
		gnb := &ngapgen.GlobalGNBID{
			PLMNIdentity: ngapgen.PLMNIdentity(id.PLMN[:]),
			GNBID: ngapgen.GNBID{
				Present: ngapgen.GNBIDPresentGNBID,
				GNBID:   &bs,
			},
		}
		ranNodeID := &ngapgen.GlobalRANNodeID{
			Present:     ngapgen.GlobalRANNodeIDPresentGlobalGNBID,
			GlobalGNBID: gnb,
		}
		req.ProtocolIEs = append(req.ProtocolIEs, ngapgen.NGSetupRequestIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdGlobalRANNodeID),
			Criticality: ngapgen.Criticality(CriticalityReject),
			Value: ngapgen.NGSetupRequestIEsValue{
				Present:         ngapgen.NGSetupRequestIEsValuePresentGlobalRANNodeID,
				GlobalRANNodeID: ranNodeID,
			},
		})
	}

	// RANNodeName (optional)
	if nodeName != "" {
		n := ngapgen.RANNodeName(nodeName)
		req.ProtocolIEs = append(req.ProtocolIEs, ngapgen.NGSetupRequestIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdRANNodeName),
			Criticality: ngapgen.Criticality(CriticalityIgnore),
			Value: ngapgen.NGSetupRequestIEsValue{
				Present:     ngapgen.NGSetupRequestIEsValuePresentRANNodeName,
				RANNodeName: &n,
			},
		})
	}

	// SupportedTAList
	{
		list := make(ngapgen.SupportedTAList, 0, len(tas))
		for _, ta := range tas {
			b := make(ngapgen.BroadcastPLMNList, 0, 1)
			plmnItem := ngapgen.BroadcastPLMNItem{
				PLMNIdentity: ngapgen.PLMNIdentity(ta.PLMN[:]),
			}
			for _, s := range ta.Slice {
				sst := ngapgen.SST{s.SST}
				ss := ngapgen.SliceSupportItem{
					SNSSAI: ngapgen.SNSSAI{SST: sst},
				}
				if s.SD != nil {
					sd := ngapgen.SD(s.SD[:])
					ss.SNSSAI.SD = &sd
				}
				plmnItem.TAISliceSupportList = append(plmnItem.TAISliceSupportList, ss)
			}
			b = append(b, plmnItem)
			list = append(list, ngapgen.SupportedTAItem{
				TAC:               ngapgen.TAC(ta.TAC[:]),
				BroadcastPLMNList: b,
			})
		}
		req.ProtocolIEs = append(req.ProtocolIEs, ngapgen.NGSetupRequestIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdSupportedTAList),
			Criticality: ngapgen.Criticality(CriticalityReject),
			Value: ngapgen.NGSetupRequestIEsValue{
				Present:         ngapgen.NGSetupRequestIEsValuePresentSupportedTAList,
				SupportedTAList: &list,
			},
		})
	}

	// DefaultPagingDRX
	{
		drx := ngapgen.PagingDRX(pagingDRX)
		req.ProtocolIEs = append(req.ProtocolIEs, ngapgen.NGSetupRequestIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdDefaultPagingDRX),
			Criticality: ngapgen.Criticality(CriticalityIgnore),
			Value: ngapgen.NGSetupRequestIEsValue{
				Present:   ngapgen.NGSetupRequestIEsValuePresentPagingDRX,
				PagingDRX: &drx,
			},
		})
	}

	return req
}

// bitStringFromUint mirrors the helper in odu/internal/e2ap.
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
