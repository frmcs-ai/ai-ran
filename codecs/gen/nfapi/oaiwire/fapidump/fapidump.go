// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// fapidump — offline analyzer for OAI P7 hex dumps (one frame per
// line, as produced by tshark -T fields -e data.data). Decodes the
// OAI 18-byte header + DL_TTI/TX_Data bodies far enough to extract
// the golden knowledge the oai-pnf profile's emitters need:
//
//   - DL_TTI shape census: (nPDUs, pdu types) frequency
//   - SSB PDUs: every distinct (sfn, slot, bchPayload) triple, so the
//     per-occasion MIB bit positions fall out empirically
//   - SIB1 slots: DL_TTI carrying PDCCH+PDSCH with the paired TX_Data
//     payload (the SIB1 bytes)
//
// Usage: go run ./codecs/gen/nfapi/oaiwire/fapidump <hexfile> [mode]
// mode: census (default) | ssb | sib1
package main

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/mmt/mmt-studio-gnb/codecs/gen/nfapi/oaiwire"
)

type dlTTIPDU struct {
	typ  uint16
	size uint16
	body []byte // content after type+size, size-4 bytes
}

func parseDLTTI(body []byte) (sfn, slot uint16, pdus []dlTTIPDU, ok bool) {
	if len(body) < 6 {
		return
	}
	sfn = binary.BigEndian.Uint16(body[0:])
	slot = binary.BigEndian.Uint16(body[2:])
	n := int(body[4])
	// body[5] = nGroup
	off := 6
	for i := 0; i < n; i++ {
		if off+4 > len(body) {
			return sfn, slot, pdus, false
		}
		t := binary.BigEndian.Uint16(body[off:])
		sz := binary.BigEndian.Uint16(body[off+2:])
		if sz < 4 || off+int(sz) > len(body) {
			return sfn, slot, pdus, false
		}
		pdus = append(pdus, dlTTIPDU{t, sz, body[off+4 : off+int(sz)]})
		off += int(sz)
	}
	return sfn, slot, pdus, true
}

// walkPDCCH decodes a PDCCH PDU content (after type+size) per OAI's
// pack_dl_tti_pdcch_pdu_rel15_value and returns notable offsets
// RELATIVE TO THE PDU CONTENT START: first-DCI RNTI, DCI payload
// start, payload bits. ok=false if the walk doesn't fit.
func walkPDCCH(c []byte) (rntiOff, payloadOff, payloadBits int, ok bool) {
	// fixed head: BWPSize2 BWPStart2 SCS1 CP1 StartSym1 Dur1 Freq6
	// CceReg1 RegBundle1 Interleaver1 CoreSetType1 Shift2 PrecGran1
	off := 2 + 2 + 1 + 1 + 1 + 1 + 6 + 1 + 1 + 1 + 1 + 2 + 1 // 21
	if off+2 > len(c) {
		return 0, 0, 0, false
	}
	nDci := int(binary.BigEndian.Uint16(c[off:]))
	off += 2
	if nDci < 1 {
		return 0, 0, 0, false
	}
	rntiOff = off // first DCI: RNTI u16
	off += 2 + 2 + 2 + 1 + 1
	// beamforming: numPRGs u16, prgSize u16, digBF u8, then per-prg
	// pmIdx u16 + digBF beam idx u16 each
	if off+5 > len(c) {
		return 0, 0, 0, false
	}
	nprg := int(binary.BigEndian.Uint16(c[off:]))
	dig := int(c[off+4])
	off += 5 + nprg*(2+dig*2)
	off += 1 + 1 // beta, powerControlOffsetSS
	if off+2 > len(c) {
		return 0, 0, 0, false
	}
	payloadBits = int(binary.BigEndian.Uint16(c[off:]))
	off += 2
	payloadOff = off
	if payloadOff+(payloadBits+7)/8 > len(c) {
		return 0, 0, 0, false
	}
	return rntiOff, payloadOff, payloadBits, true
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: fapidump <hexfile> [census|ssb|sib1]")
		os.Exit(2)
	}
	mode := "census"
	if len(os.Args) > 2 {
		mode = os.Args[2]
	}
	f, err := os.Open(os.Args[1])
	if err != nil {
		panic(err)
	}
	defer f.Close()

	shapeCount := map[string]int{}
	ssbSeen := map[string]bool{}
	var ssbLines []string
	sib1Budget := 3
	var pendingTX map[uint32]string // key sfn<<16|slot -> hex of DL_TTI line marker

	pendingTX = map[uint32]string{}

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		frame, err := hex.DecodeString(line)
		if err != nil || len(frame) < oaiwire.P7HdrLen {
			continue
		}
		h, internal, err := oaiwire.DecodeP7(frame, false)
		if err != nil {
			continue
		}
		body := internal[8:]
		switch h.MsgID {
		case 0x0080: // DL_TTI.request
			sfn, slot, pdus, ok := parseDLTTI(body)
			if !ok {
				shapeCount["DL_TTI:parse-error"]++
				continue
			}
			var types []string
			for _, p := range pdus {
				types = append(types, fmt.Sprintf("t%d/%dB", p.typ, p.size))
			}
			shapeCount["DL_TTI:"+strings.Join(types, "+")]++
			for _, p := range pdus {
				if p.typ == 3 && len(p.body) >= 12 { // SSB
					key := fmt.Sprintf("sfn=%d slot=%d payload=%x", sfn, slot, p.body[7:10])
					if !ssbSeen[key] {
						ssbSeen[key] = true
						ssbLines = append(ssbLines, fmt.Sprintf(
							"sfn=%4d slot=%2d pci=%d beta=%d blkIdx=%d scOff=%d ptA=%d flag=%d bch=%x full=%x",
							sfn, slot,
							binary.BigEndian.Uint16(p.body[0:]),
							p.body[2], p.body[3], p.body[4],
							binary.BigEndian.Uint16(p.body[5:]),
							p.body[7], p.body[8:11], p.body))
					}
				}
			}
			// SIB1 candidate: PDCCH (0) + PDSCH (1) present
			hasPDCCH, hasPDSCH := false, false
			for _, p := range pdus {
				if p.typ == 0 {
					hasPDCCH = true
				}
				if p.typ == 1 {
					hasPDSCH = true
				}
			}
			if mode == "sib1" && hasPDCCH && hasPDSCH && sib1Budget > 0 {
				fmt.Printf("SIB1-DLTTI sfn=%d slot=%d hex=%s\n", sfn, slot, line)
				pendingTX[uint32(sfn)<<16|uint32(slot)] = "want"
				sib1Budget--
			}
		case 0x0084: // TX_Data.request
			if len(body) >= 4 && mode == "sib1" {
				sfn := binary.BigEndian.Uint16(body[0:])
				slot := binary.BigEndian.Uint16(body[2:])
				if pendingTX[uint32(sfn)<<16|uint32(slot)] == "want" {
					fmt.Printf("SIB1-TXDATA sfn=%d slot=%d hex=%s\n", sfn, slot, line)
					delete(pendingTX, uint32(sfn)<<16|uint32(slot))
				}
			}
			shapeCount["TX_Data"]++
		case 0x0081:
			shapeCount["UL_TTI"]++
			if mode == "ultti" && len(body) >= 9 {
				sfn := binary.BigEndian.Uint16(body[0:])
				slot := binary.BigEndian.Uint16(body[2:])
				nPDUs := int(body[4])
				rachPresent := body[5]
				// walk PDU list: pdu_type u16 | pdu_size u16 | ...
				off := 9
				var types []string
				for i := 0; i < nPDUs && off+4 <= len(body); i++ {
					t := binary.BigEndian.Uint16(body[off:])
					sz := int(binary.BigEndian.Uint16(body[off+2:]))
					types = append(types, fmt.Sprintf("t%d/%dB", t, sz))
					if sz < 4 {
						break
					}
					off += sz
				}
				shape := fmt.Sprintf("slot=%02d rach=%d %s",
					slot, rachPresent, strings.Join(types, "+"))
				if shapeCount["UL:"+shape] == 0 && rachPresent != 0 {
					fmt.Printf("FIRST %s sfn=%d hex=%s\n", shape, sfn, line)
				}
				shapeCount["UL:"+shape]++
			}
		case 0x0083:
			shapeCount["UL_DCI"]++
		default:
			shapeCount[fmt.Sprintf("msg-%#04x", h.MsgID)]++
		}
	}

	switch mode {
	case "msg4":
		// handled inline via msg4Scan below (needs a second pass)
	case "ssb":
		// Bounded: show first 24 distinct SSB records (sorted by sfn).
		sort.Strings(ssbLines)
		for i, l := range ssbLines {
			if i >= 24 {
				fmt.Printf("... (%d distinct total)\n", len(ssbLines))
				break
			}
			fmt.Println(l)
		}
	case "sib1":
		// output emitted inline above
	default:
		keys := make([]string, 0, len(shapeCount))
		for k := range shapeCount {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Printf("%7d  %s\n", shapeCount[k], k)
		}
	}
}
