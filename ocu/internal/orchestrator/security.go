// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// AS security activation on the gNB-CU-CP: selecting the RRC/UP
// algorithms from the UE's 5G security capabilities, deriving the AS
// keys from K_gNB, and handing both to the RRC layer so the
// SecurityModeCommand of TS 38.331 §5.3.4 can be sent.
//
// TS 33.501 §6.7.4 "AS security mode command procedure":
//
//	"The AS security mode command message sent from gNB/ng-eNB to UE
//	 shall contain the selected RRC and UP encryption and integrity
//	 algorithms."
//
// Nothing on this path is a literal in a builder: the algorithm
// *choice* is operator policy (AlgorithmPolicy, classified
// OwnerLocal as ciphering_algorithm_priority /
// integrity_algorithm_priority in ocu/internal/config/ownership.go),
// while every constant below is a value 3GPP fixes.
package orchestrator

import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"strings"

	runtime "github.com/makemytechnology/asn1go/pkg/runtime"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/f1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/pdcp"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/rrc"
)

// ───── spec-fixed constants ───────────────────────────────────────

// fcAlgorithmKeyDerivation is the FC octet TS 33.501 Annex A.8
// "Algorithm key derivation functions" fixes for deriving AS keys from
// K_gNB: "FC = 0x69". Spec-fixed, so a constant and not configurable.
const fcAlgorithmKeyDerivation byte = 0x69

// Algorithm type distinguishers, fixed by TS 33.501 Annex A.8
// Table A.8-1 "Algorithm type distinguishers": "N-RRC-enc-alg 0x03",
// "N-RRC-int-alg 0x04", "N-UP-enc-alg 0x05", "N-UP-int-alg 0x06".
// The clause adds: "The values 0x00 and 0x07 to 0xf0 are reserved for
// future use" — there is nothing here for a deployment to choose.
const (
	algDistRRCEnc byte = 0x03
	algDistRRCInt byte = 0x04
	algDistUPEnc  byte = 0x05
	algDistUPInt  byte = 0x06
)

// asKeyLenBytes is the AS algorithm key length. TS 33.501 §5.11.1.1
// names every non-null algorithm "128-NEA1"/"128-NEA2"/"128-NEA3" —
// 128 bits — and Annex A.8 says "For an algorithm key of length n
// bits, where n is less or equal to 256, the n least significant bits
// of the 256 bits of the KDF output shall be used as the algorithm
// key."
const asKeyLenBytes = 16

// initialNCC is the NextHopChainingCount a UE gets when its AS
// security context is established for the first time. TS 33.501
// §6.9.2.1.1 "Access stratum": "The AMF shall not send the NH value to
// gNB/ng-eNB at the initial connection setup. The gNB/ng-eNB shall
// initialize the NCC value to zero after receiving NGAP Initial
// Context Setup Request message." Spec-fixed, so a constant.
const initialNCC int64 = 0

// ───── operator policy ────────────────────────────────────────────

// AlgorithmPolicy is the gNB's prioritised list of permitted AS
// algorithms. TS 33.501 §6.7.3.0 "Initial AS security context
// establishment":
//
//	"Each gNB/ng-eNB shall be configured via network management with
//	 lists of algorithms which are allowed for usage. There shall be
//	 one list for integrity algorithms, and one for ciphering
//	 algorithms. These lists shall be ordered according to a priority
//	 decided by the operator."
//
// So this is deployment configuration, not a builder literal — it is
// registered as ciphering_algorithm_priority /
// integrity_algorithm_priority (OwnerLocal) in config.Registry.
// Position 0 is the highest priority.
type AlgorithmPolicy struct {
	Ciphering []rrcgen.CipheringAlgorithm
	Integrity []rrcgen.IntegrityProtAlgorithm
}

// Validate rejects an absent, duplicated, or unsupported operator policy.
// This CU does not model unauthenticated emergency sessions, so it rejects
// NIA0. The checked-in TS 38.331 v19.3.0 §6.3.2 text says: "The network does
// not configure nia0 except for unauthenticated emergency sessions for
// unauthenticated UEs in LSM (limited service mode)".
func (p AlgorithmPolicy) Validate() error {
	if len(p.Ciphering) == 0 || len(p.Integrity) == 0 {
		return fmt.Errorf("ciphering and integrity priority lists must not be empty")
	}
	seenC := map[rrcgen.CipheringAlgorithm]bool{}
	for _, a := range p.Ciphering {
		if !cipheringAlgorithmImplemented(a) || seenC[a] {
			return fmt.Errorf("unsupported or duplicate ciphering algorithm %v", a)
		}
		seenC[a] = true
	}
	seenI := map[rrcgen.IntegrityProtAlgorithm]bool{}
	for _, a := range p.Integrity {
		if !integrityAlgorithmImplemented(a) || seenI[a] {
			return fmt.Errorf("unsupported or duplicate integrity algorithm %v", a)
		}
		seenI[a] = true
	}
	return nil
}

// ParseAlgorithmPolicy converts the human-readable local YAML lists.
func ParseAlgorithmPolicy(ciphering, integrity []string) (AlgorithmPolicy, error) {
	p := AlgorithmPolicy{}
	for _, name := range ciphering {
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "nea0":
			p.Ciphering = append(p.Ciphering, rrcgen.CipheringAlgorithm_Nea0)
		case "nea2":
			p.Ciphering = append(p.Ciphering, rrcgen.CipheringAlgorithm_Nea2)
		default:
			return AlgorithmPolicy{}, fmt.Errorf("unsupported ciphering algorithm %q", name)
		}
	}
	for _, name := range integrity {
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "nia2":
			p.Integrity = append(p.Integrity, rrcgen.IntegrityProtAlgorithm_Nia2)
		default:
			return AlgorithmPolicy{}, fmt.Errorf("unsupported integrity algorithm %q", name)
		}
	}
	if err := p.Validate(); err != nil {
		return AlgorithmPolicy{}, err
	}
	return p, nil
}

// The ASN.1 identities for all four algorithms remain representable on the
// wire. These predicates are the implementation-capability gate: this build
// provides null ciphering and the checked-in TS 33.401 Annex B AES algorithms
// only (128-EEA2/128-EIA2, mapped by the NR security specification to
// NEA2/NIA2).
func cipheringAlgorithmImplemented(a rrcgen.CipheringAlgorithm) bool {
	return a == rrcgen.CipheringAlgorithm_Nea0 || a == rrcgen.CipheringAlgorithm_Nea2
}

func integrityAlgorithmImplemented(a rrcgen.IntegrityProtAlgorithm) bool {
	return a == rrcgen.IntegrityProtAlgorithm_Nia2
}

// SetAlgorithmPolicy installs the operator's prioritised algorithm
// lists. Invalid or empty lists are rejected. Safe to call after New,
// before UE traffic.
func (o *Orchestrator) SetAlgorithmPolicy(p AlgorithmPolicy) error {
	if err := p.Validate(); err != nil {
		return err
	}
	o.secMu.Lock()
	o.algPolicy = p
	o.secMu.Unlock()
	return nil
}

func (o *Orchestrator) algorithmPolicy() AlgorithmPolicy {
	o.secMu.RLock()
	p := o.algPolicy
	o.secMu.RUnlock()
	return p
}

// ───── UE capability inspection ───────────────────────────────────

// algorithmSupported reports whether the UE advertises the algorithm
// with the TS 33.501 §5.11.1.1 4-bit identity `alg` in one of the NGAP
// 16-bit algorithm bitmaps.
//
// Identity 0 is the null algorithm — TS 33.501 §5.11.1.1 gives it as
// `"0000_2" NEA0 Null ciphering algorithm` and §5.11.1.2 the same for
// NIA0 — and it has no bit in the bitmap, so it is always reported
// supported and the policy list decides whether it may be selected.
//
// The bit ordering is fixed by TS 38.413 §9.3.1.86 UE Security
// Capabilities, whose NR Encryption Algorithms row reads: "Each
// position in the bitmap represents an encryption algorithm: "all bits
// equal to 0" - UE supports no other algorithm than NEA0, "first bit" -
// 128-NEA1, "second bit" - 128-NEA2, "third bit" - 128-NEA3, ... Value
// '1' indicates support and value '0' indicates no support of the
// algorithm." The NR Integrity Protection Algorithms row is the same
// shape for NIA1/NIA2/NIA3. So algorithm n sits at bit index n-1
// counted from the most significant bit, and NEA0/NIA0 have no bit at
// all -- which is why identity 0 short-circuits above.
//
// Verified against checked-in local TS 38.413 v19.3.0 clause 9.3.1.86 at
// specs/3gpp/ran/ts_138413v190300p__NGAP.pdf.
func algorithmSupported(bs runtime.BitString, alg byte) bool {
	if alg == 0 {
		return true
	}
	idx := int(alg) - 1
	if idx < 0 || uint64(idx) >= bs.BitLength || idx/8 >= len(bs.Bytes) {
		return false
	}
	return bs.Bytes[idx/8]&(0x80>>(idx%8)) != 0
}

// selectCiphering applies TS 33.501 §6.7.3.0: "The gNB/ng-eNB shall
// choose the ciphering algorithm which has the highest priority from
// its configured list and is also present in the UE 5G security
// capabilities."
func selectCiphering(caps *ngapgen.UESecurityCapabilities, pref []rrcgen.CipheringAlgorithm) (rrcgen.CipheringAlgorithm, bool) {
	if caps == nil {
		return 0, false
	}
	bs := runtime.BitString(caps.NRencryptionAlgorithms)
	for _, a := range pref {
		if !cipheringAlgorithmImplemented(a) {
			continue
		}
		// The RRC ENUMERATED index and the TS 33.501 §5.11.1.1
		// 4-bit identity are the same number by construction
		// (nea0..nea3 are declaration positions 0..3 of
		// CipheringAlgorithm and "0000_2".."0011_2" of the identity
		// table), so the identity is derived, not written again.
		if algorithmSupported(bs, byte(a)) {
			return a, true
		}
	}
	return 0, false
}

// selectIntegrity applies the integrity half of TS 33.501 §6.7.3.0:
// "The gNB/ng-eNB shall choose the integrity algorithm which has the
// highest priority from its configured list and is also present in the
// UE 5G security capabilities."
func selectIntegrity(caps *ngapgen.UESecurityCapabilities, pref []rrcgen.IntegrityProtAlgorithm) (rrcgen.IntegrityProtAlgorithm, bool) {
	if caps == nil {
		return 0, false
	}
	bs := runtime.BitString(caps.NRintegrityProtectionAlgorithms)
	for _, a := range pref {
		if !integrityAlgorithmImplemented(a) {
			continue
		}
		if algorithmSupported(bs, byte(a)) {
			return a, true
		}
	}
	return 0, false
}

// ───── key derivation ─────────────────────────────────────────────

// deriveAlgorithmKey implements the TS 33.501 Annex A.8 input construction.
// TS 33.501 fixes the input string:
//
//	"- FC = 0x69
//	 - P0 = algorithm type distinguisher
//	 - L0 = length of algorithm type distinguisher (i.e. 0x00 0x01)
//	 - P1 = algorithm identity
//	 - L1 = length of algorithm identity (i.e. 0x00 0x01)"
//
// and the input key: "For the derivation of integrity and ciphering
// keys used between the UE and gNB, the input key shall be the 256-bit
// KgNB". §A.1.1 fixes the function itself: "All key derivations
// (including input parameter encoding) for 5GC shall be performed
// using the key derivation function (KDF) specified in Annex B.2.0 of
// TS 33.220". Checked-in TS 33.220 v19.1.0 Annex B.2.0 (page 42)
// defines the derived key as HMAC-SHA-256(Key, S), which is the operation
// below.
func deriveAlgorithmKey(kgnb [32]byte, distinguisher, algIdentity byte) [asKeyLenBytes]byte {
	s := []byte{
		fcAlgorithmKeyDerivation,
		distinguisher,
		0x00, 0x01,
		// "The algorithm identity ... shall be put in the four least
		// significant bits of the octet. ... The entire four most
		// significant bits shall be set to all zeros."
		algIdentity & 0x0f,
		0x00, 0x01,
	}
	mac := hmac.New(sha256.New, kgnb[:])
	mac.Write(s)
	sum := mac.Sum(nil)
	var out [asKeyLenBytes]byte
	// "the n least significant bits of the 256 bits of the KDF output
	// shall be used as the algorithm key" — the trailing 16 octets.
	copy(out[:], sum[len(sum)-asKeyLenBytes:])
	return out
}

// buildSecurityContext turns the AMF's K_gNB plus the selected
// algorithms into the full AS key set (TS 33.501 Annex A.8).
func buildSecurityContext(kgnb [32]byte, ciph rrcgen.CipheringAlgorithm, integ rrcgen.IntegrityProtAlgorithm) SecurityContext {
	return SecurityContext{
		KgNB:    kgnb,
		KRRCEnc: deriveAlgorithmKey(kgnb, algDistRRCEnc, byte(ciph)),
		KRRCInt: deriveAlgorithmKey(kgnb, algDistRRCInt, byte(integ)),
		KUPEnc:  deriveAlgorithmKey(kgnb, algDistUPEnc, byte(ciph)),
		KUPInt:  deriveAlgorithmKey(kgnb, algDistUPInt, byte(integ)),
		// pdcp.NEA0..NEA3 / NIA0..NIA3 are the same TS 33.501
		// §5.11.1 identities as the RRC ENUMERATED indices, so the
		// PDCP selection is derived from the RRC one rather than
		// chosen a second time.
		CipherAlg: pdcp.CipherAlg(ciph),
		IntegAlg:  pdcp.IntegAlg(integ),
		NCC:       initialNCC,
	}
}

// ───── NGAP IE extraction ─────────────────────────────────────────

// securityFromICS pulls the AS security inputs out of an NGAP Initial
// Context Setup Request: the Security Key IE (K_gNB) and the UE
// Security Capabilities IE.
//
// The IE semantics are verified against checked-in local TS 38.413 v19.3.0
// clauses 9.2.2.1 and 9.3.1.87. The generated codec's SecurityKey is
// `aper:"sizeLB:256,sizeUB:256"`, a 256-bit BIT STRING, which is the
// width TS 33.501 §6.2.2 requires of K_gNB ("the input key shall be
// the 256-bit KgNB").
func securityFromICS(pdu *ngapgen.InitialContextSetupRequest) (kgnb [32]byte, caps *ngapgen.UESecurityCapabilities, ok bool) {
	if pdu == nil {
		return kgnb, nil, false
	}
	haveKey := false
	for _, ie := range pdu.ProtocolIEs {
		switch {
		case ie.Value.SecurityKey != nil:
			bs := runtime.BitString(*ie.Value.SecurityKey)
			if bs.BitLength != uint64(len(kgnb))*8 || len(bs.Bytes) < len(kgnb) {
				continue
			}
			copy(kgnb[:], bs.Bytes[:len(kgnb)])
			haveKey = true
		case ie.Value.UESecurityCapabilities != nil:
			caps = ie.Value.UESecurityCapabilities
		}
	}
	return kgnb, caps, haveKey
}

// activateASSecurity runs TS 33.501 §6.7.3.0 algorithm selection and
// §A.8 key derivation for one UE and hands the result to RRC, which is
// what lets the SecurityModeCommand of TS 38.331 §5.3.4 carry a
// securityAlgorithmConfig the UE will accept. Returns false when the
// AMF supplied no usable security context, or when no permitted
// algorithm intersects the UE's capabilities — in which case AS
// security is NOT activated and no SecurityModeCommand is sent.
func (o *Orchestrator) activateASSecurity(ran uint64, pdu *ngapgen.InitialContextSetupRequest) bool {
	kgnb, caps, ok := securityFromICS(pdu)
	if !ok {
		o.log.Warnf("[orch] InitialContextSetup ran=%d carried no 256-bit Security Key — "+
			"AS security not activated, no SecurityModeCommand sent", ran)
		return false
	}
	pol := o.algorithmPolicy()
	ciph, cok := selectCiphering(caps, pol.Ciphering)
	integ, iok := selectIntegrity(caps, pol.Integrity)
	if !cok || !iok {
		// TS 33.501 §6.7.3.0 has the gNB choose an algorithm "which
		// has the highest priority from its configured list and is
		// also present in the UE 5G security capabilities". When the
		// intersection is empty there is no such algorithm, so there
		// is nothing legitimate to put in the AS SMC.
		o.log.Warnf("[orch] InitialContextSetup ran=%d: no permitted AS algorithm is also "+
			"present in the UE 5G security capabilities (ciphering ok=%v, integrity ok=%v) — "+
			"AS security not activated", ran, cok, iok)
		return false
	}

	sc := buildSecurityContext(kgnb, ciph, integ)
	if o.rrc != nil {
		cuue := o.f1UEFor(ran)
		if cuue == 0 {
			o.log.Warnf("[orch] InitialContextSetup ran=%d: no F1 UE context yet — "+
				"AS security context recorded but SecurityModeCommand deferred", ran)
		} else {
			o.rrc.SetSecurityContext(uint32(cuue), rrc.SecurityContext{
				Ciphering: ciph,
				Integrity: integ,
				KRRCEnc:   sc.KRRCEnc,
				KRRCInt:   sc.KRRCInt,
				// TS 33.501 §6.9.2.1.1 fixes this at zero for the
				// initial context; it is not read from the AMF
				// because the AMF does not send NH at initial setup.
				NextHopChainingCount: initialNCC,
			})
		}
	}
	o.log.Infof("[orch] AS security ran=%d: ciphering=%s integrity=%s ncc=%d (TS 33.501 §6.7.3.0)",
		ran, ciph.String(), integ.String(), initialNCC)

	// SetSecurityContext persists the keys and drives the RRC
	// SecurityModeCommand on SRB1.
	o.SetSecurityContext(ran, sc)
	return true
}

// f1UEFor returns the CU UE F1AP ID bound to an NGAP RAN UE ID, or 0.
func (o *Orchestrator) f1UEFor(ran uint64) f1ap.UEID {
	o.mu.RLock()
	defer o.mu.RUnlock()
	if rec, ok := o.byRAN[ran]; ok {
		return rec.CUUEF1ID
	}
	return 0
}
