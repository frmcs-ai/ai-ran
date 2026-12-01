// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package pdcp

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/subtle"
	"errors"
	"fmt"
	"sync"
)

// SRBEntity is the CU-CP-terminated PDCP entity for one signalling radio
// bearer. Local TS 38.473 v19.3.0 clauses 8.4.2/8.4.3 and the RRC-Container
// semantics in clause 9.2 require F1 to carry PDCP PDUs; the DU terminates
// RLC, not PDCP. Local TS 38.323 v19.2.0 clauses 5.8, 5.9 and 6.2.2.1 define
// the cipher/integrity scope and 12-bit SRB header used below.
type SRBEntity struct {
	mu sync.Mutex

	srbID  uint8
	txNext uint32
	rxNext uint32

	configured bool
	active     bool
	cipherAlg  CipherAlg
	integAlg   IntegAlg
	kEnc       [16]byte
	kInt       [16]byte
}

func NewSRBEntity(srbID uint8) (*SRBEntity, error) {
	if srbID < 1 || srbID > 3 {
		return nil, fmt.Errorf("pdcp: SRB identity %d outside 1..3", srbID)
	}
	return &SRBEntity{srbID: srbID}, nil
}

func (e *SRBEntity) SetSecurity(cipherAlg CipherAlg, integAlg IntegAlg, kEnc, kInt [16]byte) error {
	if err := validateSecurityAlgorithms(cipherAlg, integAlg); err != nil {
		return err
	}
	e.mu.Lock()
	e.cipherAlg, e.integAlg = cipherAlg, integAlg
	e.kEnc, e.kInt = kEnc, kInt
	e.configured = true
	e.mu.Unlock()
	return nil
}

func (e *SRBEntity) Activate() {
	e.mu.Lock()
	e.active = true
	e.mu.Unlock()
}

// EncodeDL creates the exact PDCP PDU carried by F1. securityCommand is true
// only for the RRC SecurityModeCommand: it is integrity protected with the
// selected context, while ciphering starts after SecurityModeComplete.
func (e *SRBEntity) EncodeDL(rrc []byte, securityCommand bool) ([]byte, error) {
	if len(rrc) == 0 {
		return nil, errors.New("pdcp: empty SRB SDU")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	count := e.txNext
	e.txNext++
	sn := count & 0xfff
	header := []byte{byte(sn >> 8), byte(sn)}
	plain := append(append([]byte(nil), header...), rrc...)
	var mac [4]byte
	if e.configured && e.integAlg == NIA2 {
		mac = nia2(e.kInt, count, e.srbID-1, false, plain)
	}
	body := append(append([]byte(nil), rrc...), mac[:]...)
	if e.configured && e.active && !securityCommand && e.cipherAlg == NEA2 {
		nea2(e.kEnc, count, e.srbID-1, false, body)
	}
	return append(header, body...), nil
}

// DecodeUL verifies and deciphers the UL PDCP PDU before RRC sees it. Once a
// security context is configured, SecurityModeComplete itself uses that
// context; activation for later traffic occurs only after this method and RRC
// decoding both succeed.
func (e *SRBEntity) DecodeUL(pdu []byte) ([]byte, error) {
	if len(pdu) < 6 {
		return nil, errors.New("pdcp: short SRB PDU")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	sn := uint32(pdu[0]&0x0f)<<8 | uint32(pdu[1])
	count := sn // HFN remains zero until the first 4096 PDUs.
	if count < e.rxNext {
		return nil, fmt.Errorf("pdcp: replayed SRB COUNT %d below RX_NEXT %d", count, e.rxNext)
	}
	header := append([]byte(nil), pdu[:2]...)
	body := append([]byte(nil), pdu[2:]...)
	// TS 38.331 clause 5.3.4 completes activation with
	// SecurityModeComplete. That response is integrity protected using the
	// new context but is not ciphered; ciphering applies only after it.
	if e.configured && e.active && e.cipherAlg == NEA2 {
		nea2(e.kEnc, count, e.srbID-1, true, body)
	}
	data, gotMAC := body[:len(body)-4], body[len(body)-4:]
	if e.configured && e.integAlg == NIA2 {
		want := nia2(e.kInt, count, e.srbID-1, true, append(header, data...))
		if subtle.ConstantTimeCompare(gotMAC, want[:]) != 1 {
			return nil, errors.New("pdcp: SRB integrity verification failed")
		}
	}
	e.rxNext = count + 1
	return append([]byte(nil), data...), nil
}

// nia2 is local TS 33.401 v19.2.0 Annex B.2.3: AES-CMAC over COUNT,
// BEARER, DIRECTION and MESSAGE; MAC-I is the most significant 32 bits.
func nia2(key [16]byte, count uint32, bearer uint8, uplink bool, message []byte) [4]byte {
	prefix := []byte{byte(count >> 24), byte(count >> 16), byte(count >> 8), byte(count), byte((bearer & 0x1f) << 3), 0, 0, 0}
	if !uplink {
		prefix[4] |= 1 << 2
	}
	full := aesCMAC(key, append(prefix, message...))
	return [4]byte{full[0], full[1], full[2], full[3]}
}

// nea2 is local TS 33.401 v19.2.0 Annex B.1.3 / TS 33.501 Annex D.2:
// AES-128 CTR with COUNT, BEARER and DIRECTION in the initial counter.
func nea2(key [16]byte, count uint32, bearer uint8, uplink bool, data []byte) {
	block, _ := aes.NewCipher(key[:])
	iv := make([]byte, aes.BlockSize)
	iv[0], iv[1], iv[2], iv[3] = byte(count>>24), byte(count>>16), byte(count>>8), byte(count)
	iv[4] = byte((bearer & 0x1f) << 3)
	if !uplink {
		iv[4] |= 1 << 2
	}
	cipher.NewCTR(block, iv).XORKeyStream(data, data)
}

func aesCMAC(key [16]byte, message []byte) [16]byte {
	block, _ := aes.NewCipher(key[:])
	var zero, l [16]byte
	block.Encrypt(l[:], zero[:])
	k1 := cmacDouble(l)
	k2 := cmacDouble(k1)
	n := (len(message) + 15) / 16
	complete := len(message) != 0 && len(message)%16 == 0
	// AES-CMAC always processes one final block, including for an empty
	// message. This is algorithm structure, not a queue/capacity default.
	// Production NIA2 calls cannot be empty because nia2 prepends the local
	// TS 33.401 v19.2.0 Annex B.2.3 COUNT/BEARER/DIRECTION input.
	if n == 0 {
		n = 1
	}
	var last [16]byte
	if complete {
		copy(last[:], message[(n-1)*16:])
		for i := range last {
			last[i] ^= k1[i]
		}
	} else {
		rem := len(message) - (n-1)*16
		if rem > 0 {
			copy(last[:], message[(n-1)*16:])
		}
		last[rem] = 0x80
		for i := range last {
			last[i] ^= k2[i]
		}
	}
	var x, y [16]byte
	for i := 0; i < n-1; i++ {
		for j := range y {
			y[j] = x[j] ^ message[i*16+j]
		}
		block.Encrypt(x[:], y[:])
	}
	for i := range y {
		y[i] = x[i] ^ last[i]
	}
	block.Encrypt(x[:], y[:])
	return x
}

func cmacDouble(in [16]byte) (out [16]byte) {
	carry := byte(0)
	for i := 15; i >= 0; i-- {
		next := in[i] >> 7
		out[i] = in[i]<<1 | carry
		carry = next
	}
	if in[0]&0x80 != 0 {
		out[15] ^= 0x87
	}
	return out
}
