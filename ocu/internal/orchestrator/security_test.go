// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package orchestrator

import (
	"crypto/hmac"
	"crypto/sha256"
	"testing"
	"time"

	runtime "github.com/makemytechnology/asn1go/pkg/runtime"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/f1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/rrc"
)

func testAlgorithmPolicy() AlgorithmPolicy {
	return AlgorithmPolicy{
		Ciphering: []rrcgen.CipheringAlgorithm{
			rrcgen.CipheringAlgorithm_Nea2,
			rrcgen.CipheringAlgorithm_Nea0,
		},
		Integrity: []rrcgen.IntegrityProtAlgorithm{
			rrcgen.IntegrityProtAlgorithm_Nia2,
		},
	}
}

// caps16 builds a 16-bit NGAP algorithm bitmap with the given
// algorithm identities (1..15) set, MSB-first from algorithm 1.
func caps16(algs ...byte) runtime.BitString {
	b := make([]byte, 2)
	for _, a := range algs {
		idx := int(a) - 1
		b[idx/8] |= 0x80 >> (idx % 8)
	}
	return runtime.BitString{Bytes: b, BitLength: 16}
}

func ueCaps(enc, integ runtime.BitString) *ngapgen.UESecurityCapabilities {
	return &ngapgen.UESecurityCapabilities{
		NRencryptionAlgorithms:          ngapgen.NRencryptionAlgorithms(enc),
		NRintegrityProtectionAlgorithms: ngapgen.NRintegrityProtectionAlgorithms(integ),
	}
}

// TestSelectAlgorithmsHighestPriorityPresent covers TS 33.501 §6.7.3.0:
// "The gNB/ng-eNB shall choose the ciphering algorithm which has the
// highest priority from its configured list and is also present in the
// UE 5G security capabilities."
func TestSelectAlgorithmsHighestPriorityPresent(t *testing.T) {
	pol := testAlgorithmPolicy()

	// The UE supports the build's AES algorithms, so the configured
	// highest-priority pair is selected.
	caps := ueCaps(caps16(2), caps16(2))
	c, ok := selectCiphering(caps, pol.Ciphering)
	if !ok || c != rrcgen.CipheringAlgorithm_Nea2 {
		t.Fatalf("ciphering = %v ok=%v, want nea2", c, ok)
	}
	i, ok := selectIntegrity(caps, pol.Integrity)
	if !ok || i != rrcgen.IntegrityProtAlgorithm_Nia2 {
		t.Fatalf("integrity = %v ok=%v, want nia2", i, ok)
	}

	// Full support → the head of the list wins.
	caps = ueCaps(caps16(1, 2, 3), caps16(1, 2, 3))
	if c, _ := selectCiphering(caps, pol.Ciphering); c != rrcgen.CipheringAlgorithm_Nea2 {
		t.Fatalf("ciphering = %v, want nea2", c)
	}
	if i, _ := selectIntegrity(caps, pol.Integrity); i != rrcgen.IntegrityProtAlgorithm_Nia2 {
		t.Fatalf("integrity = %v, want nia2", i)
	}

	// No integrity algorithm in common: the configured policy omits
	// nia0 per TS 38.331 §6.3.2 ("The network does not configure nia0
	// except for unauthenticated emergency sessions..."), so a UE
	// advertising nothing has no permitted intersection.
	if _, ok := selectIntegrity(ueCaps(caps16(1), caps16()), pol.Integrity); ok {
		t.Fatal("integrity selection should fail when the intersection is empty")
	}
	// Ciphering still succeeds there, because nea0 is in the list and
	// TS 33.501 §5.11.1.1 gives it identity "0000" with no bitmap bit.
	if c, ok := selectCiphering(ueCaps(caps16(), caps16()), pol.Ciphering); !ok || c != rrcgen.CipheringAlgorithm_Nea0 {
		t.Fatalf("ciphering = %v ok=%v, want explicitly configured nea0", c, ok)
	}
}

func TestAlgorithmPolicyRejectsUnimplementedAlgorithms(t *testing.T) {
	if _, err := ParseAlgorithmPolicy([]string{"nea2", "nea0"}, []string{"nia2"}); err != nil {
		t.Fatalf("implemented policy rejected: %v", err)
	}
	for _, tt := range []struct {
		name      string
		ciphering []string
		integrity []string
	}{
		{"nea1", []string{"nea1"}, []string{"nia2"}},
		{"nea3", []string{"nea3"}, []string{"nia2"}},
		{"nia1", []string{"nea2"}, []string{"nia1"}},
		{"nia3", []string{"nea2"}, []string{"nia3"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ParseAlgorithmPolicy(tt.ciphering, tt.integrity); err == nil {
				t.Fatal("unimplemented algorithm was accepted")
			}
		})
	}
}

func TestSelectionSkipsUnimplementedWireIdentities(t *testing.T) {
	caps := ueCaps(caps16(1, 3), caps16(1, 3))
	c, ok := selectCiphering(caps, []rrcgen.CipheringAlgorithm{
		rrcgen.CipheringAlgorithm_Nea1,
		rrcgen.CipheringAlgorithm_Nea3,
		rrcgen.CipheringAlgorithm_Nea0,
	})
	if !ok || c != rrcgen.CipheringAlgorithm_Nea0 {
		t.Fatalf("ciphering = %v ok=%v, want implemented nea0", c, ok)
	}
	if i, ok := selectIntegrity(caps, []rrcgen.IntegrityProtAlgorithm{
		rrcgen.IntegrityProtAlgorithm_Nia1,
		rrcgen.IntegrityProtAlgorithm_Nia3,
	}); ok {
		t.Fatalf("selected unimplemented integrity algorithm %v", i)
	}
}

// TestDeriveAlgorithmKeyMatchesAnnexA8 checks the derivation against a
// hand-built S string, exactly as TS 33.501 Annex A.8 specifies it:
// FC = 0x69, P0 = distinguisher, L0 = 0x00 0x01, P1 = algorithm
// identity, L1 = 0x00 0x01, KEY = the 256-bit K_gNB, and "the n least
// significant bits of the 256 bits of the KDF output".
func TestDeriveAlgorithmKeyMatchesAnnexA8(t *testing.T) {
	var kgnb [32]byte
	for i := range kgnb {
		kgnb[i] = byte(i)
	}
	got := deriveAlgorithmKey(kgnb, algDistRRCEnc, byte(rrcgen.CipheringAlgorithm_Nea2))

	mac := hmac.New(sha256.New, kgnb[:])
	mac.Write([]byte{0x69, 0x03, 0x00, 0x01, 0x02, 0x00, 0x01})
	sum := mac.Sum(nil)
	var want [16]byte
	copy(want[:], sum[16:])

	if got != want {
		t.Fatalf("K_RRCenc = %x, want %x", got, want)
	}
	// The four distinguishers must give four different keys, else the
	// Table A.8-1 values are not reaching the KDF.
	sc := buildSecurityContext(kgnb, rrcgen.CipheringAlgorithm_Nea2, rrcgen.IntegrityProtAlgorithm_Nia2)
	seen := map[[16]byte]string{
		sc.KRRCEnc: "KRRCEnc", sc.KRRCInt: "KRRCInt",
		sc.KUPEnc: "KUPEnc", sc.KUPInt: "KUPInt",
	}
	if len(seen) != 4 {
		t.Fatalf("expected 4 distinct AS keys, got %d", len(seen))
	}
	if sc.KgNB != kgnb {
		t.Fatal("K_gNB not carried into the security context")
	}
}

// TestOnInitialContextSetupActivatesASSecurity is the regression for
// the defect this file fixes: OnInitialContextSetup ignored the
// InitialContextSetupRequest entirely, so SetSecurityContext had no
// caller and no SecurityModeCommand was ever sent.
func TestOnInitialContextSetupActivatesASSecurity(t *testing.T) {
	o, _, f1, _ := newTestOrch(t)

	// Bind an RRC layer and give the UE an F1 context, as the DU's
	// Initial UL RRC would have done before InitialContextSetup.
	l := newRRCStub()
	o.SetRRC(l)
	l.SetCellGroupConfig(7, []byte{0x00})
	// Create the per-UE RRC FSM the way a real UL CCCH would: an
	// RRCSetupRequest on SRB0 (TS 38.331 §5.3.3).
	rv := runtime.BitString{Bytes: []byte{0, 0, 0, 0, 0}, BitLength: 39}
	setupReq, err := (&rrcgen.RRCSetupRequest{RrcSetupRequest: rrcgen.RRCSetupRequestIEs{
		UeIdentity: rrcgen.InitialUEIdentity{
			Present:     rrcgen.InitialUEIdentityPresentRandomValue,
			RandomValue: &rv,
		},
		Spare: runtime.BitString{Bytes: []byte{0}, BitLength: 1},
	}}).MarshalUPER()
	if err != nil {
		t.Fatalf("build RRCSetupRequest: %v", err)
	}
	if !l.HandleULMessage(7, 0, setupReq) {
		t.Fatal("UL CCCH RRCSetupRequest not accepted — no per-UE RRC context")
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		ss := l.Snapshot()
		if len(ss) == 1 && ss[0].State == rrc.StateSetupSent {
			break
		}
		time.Sleep(time.Millisecond)
	}
	setupComplete, err := (&rrcgen.RRCSetupComplete{
		CriticalExtensions: rrcgen.RRCSetupCompleteCriticalExtensions{
			Present: rrcgen.RRCSetupCompleteCriticalExtensionsPresentRrcSetupComplete,
			RrcSetupComplete: &rrcgen.RRCSetupCompleteIEs{
				SelectedPLMNIdentity: 1,
				DedicatedNASMessage:  rrcgen.DedicatedNASMessage{0x7e, 0x00},
			},
		},
	}).MarshalUPER()
	if err != nil || !l.HandleULMessage(7, 1, setupComplete) {
		t.Fatalf("RRCSetupComplete failed encode=%v", err)
	}
	for time.Now().Before(deadline) {
		ss := l.Snapshot()
		if len(ss) == 1 && ss[0].State == rrc.StateConnected {
			break
		}
		time.Sleep(time.Millisecond)
	}

	o.mu.Lock()
	o.byRAN[100].CUUEF1ID = f1ap.UEID(7)
	o.mu.Unlock()

	var key [32]byte
	for i := range key {
		key[i] = byte(0xA0 + i)
	}
	sk := ngapgen.SecurityKey(runtime.BitString{Bytes: key[:], BitLength: 256})
	caps := ueCaps(caps16(1, 2, 3), caps16(1, 2, 3))
	pdu := &ngapgen.InitialContextSetupRequest{
		ProtocolIEs: []ngapgen.InitialContextSetupRequestIEsEntry{
			{Value: ngapgen.InitialContextSetupRequestIEsValue{SecurityKey: &sk}},
			{Value: ngapgen.InitialContextSetupRequestIEsValue{UESecurityCapabilities: caps}},
		},
	}

	before := f1.dlRRCSends
	o.OnInitialContextSetup(100, 200, pdu)

	rec := o.findByRAN(100)
	if rec == nil || rec.Sec == nil {
		t.Fatal("InitialContextSetup did not record a security context")
	}
	if rec.Sec.KgNB != key {
		t.Fatalf("K_gNB = %x, want %x", rec.Sec.KgNB, key)
	}
	if rec.Sec.CipherAlg != 2 || rec.Sec.IntegAlg != 2 {
		t.Fatalf("chosen algorithms = %d/%d, want NEA2/NIA2", rec.Sec.CipherAlg, rec.Sec.IntegAlg)
	}
	deadline = time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		f1.mu.Lock()
		sent := f1.dlRRCSends
		f1.mu.Unlock()
		if sent > before {
			break
		}
		time.Sleep(time.Millisecond)
	}
	f1.mu.Lock()
	sent := f1.dlRRCSends
	f1.mu.Unlock()
	if sent <= before {
		t.Fatal("no DL RRC message sent — SecurityModeCommand never left the CU")
	}

	// And the message the RRC layer produced is a real PDU, not the
	// zero-byte encode that used to pass unnoticed.
	smc, err := l.EncodeDLMessage(7, rrc.DLSecurityModeCommand)
	if err != nil {
		t.Fatalf("encode SecurityModeCommand: %v", err)
	}
	if len(smc) == 0 {
		t.Fatal("SecurityModeCommand encoded to zero bytes")
	}
}

// TestNoSecurityKeyDoesNotActivate — an InitialContextSetupRequest with
// no Security Key IE must not fabricate a context or send an AS SMC.
func TestNoSecurityKeyDoesNotActivate(t *testing.T) {
	o, _, f1, _ := newTestOrch(t)
	o.SetRRC(newRRCStub())
	o.mu.Lock()
	o.byRAN[100].CUUEF1ID = f1ap.UEID(7)
	o.mu.Unlock()

	before := f1.dlRRCSends
	o.OnInitialContextSetup(100, 200, &ngapgen.InitialContextSetupRequest{})
	if rec := o.findByRAN(100); rec != nil && rec.Sec != nil {
		t.Fatal("security context recorded without a Security Key IE")
	}
	if f1.dlRRCSends != before {
		t.Fatal("SecurityModeCommand sent without AS keys")
	}
}

// TestInitialContextNASWaitsForASSecurityComplete covers the ordering
// required by TS 38.331 v19.3.0 clause 5.3.4: the optional NAS-PDU in
// Initial Context Setup is retained while SecurityModeCommand is in flight
// and is sent exactly once after the UE confirms AS security activation.
func TestInitialContextNASWaitsForASSecurityComplete(t *testing.T) {
	o, _, f1, _ := newTestOrch(t)
	l := newRRCStub()
	o.SetRRC(l)
	o.mu.Lock()
	o.byRAN[100].CUUEF1ID = f1ap.UEID(7)
	o.mu.Unlock()

	nas := ngapgen.NASPDU{0x7e, 0x02, 0x42}
	pdu := &ngapgen.InitialContextSetupRequest{ProtocolIEs: []ngapgen.InitialContextSetupRequestIEsEntry{{
		Id: ngapgen.ProtocolIEID(ngapgen.IdNASPDU),
		Value: ngapgen.InitialContextSetupRequestIEsValue{
			NASPDU: &nas,
		},
	}}}
	o.OnInitialContextSetup(100, 200, pdu)
	if got := o.findByRAN(100).PendingInitialContextNAS; len(got) != len(nas) {
		t.Fatalf("pending NAS bytes = %d, want %d", len(got), len(nas))
	}
	before := f1.dlRRCSends
	o.onSecurityModeComplete(7)
	if f1.dlRRCSends != before+1 {
		t.Fatalf("DL NAS sends = %d, want %d", f1.dlRRCSends, before+1)
	}
	if got := o.findByRAN(100).PendingInitialContextNAS; got != nil {
		t.Fatalf("pending NAS was not cleared: %x", got)
	}
	o.onSecurityModeComplete(7)
	if f1.dlRRCSends != before+1 {
		t.Fatal("Initial Context NAS was sent more than once")
	}
}
