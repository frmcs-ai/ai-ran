// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package bridge

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"math/rand"
	"sync"
	"syscall"
	"testing"
	"time"
)

// nea2XOR applies the NEA2 keystream (AES-128-CTR per TS 33.501 §D.2.1.3)
// to data in place. Used by cipher tests to simulate the peer endpoint
// that the gNB would normally talk to (UE on DL/UL, AMF on SRB paths).
func nea2XOR(key []byte, count uint32, bearer uint8, directionUL bool, data []byte) {
	var iv [16]byte
	iv[0] = byte(count >> 24)
	iv[1] = byte(count >> 16)
	iv[2] = byte(count >> 8)
	iv[3] = byte(count)
	dirBit := byte(0)
	if directionUL {
		dirBit = 1
	}
	iv[4] = (bearer&0x1F)<<3 | dirBit<<2
	block, _ := aes.NewCipher(key)
	stream := cipher.NewCTR(block, iv[:])
	stream.XORKeyStream(data, data)
}

// Event type codes mirrored from c/include/events.h.
const (
	evPong                     = uint32(1)
	evUEContextSetupComplete   = uint32(2)
	evUEContextReleaseComplete = uint32(3)
	evNFAPIRX                  = uint32(4)
	evULSDU                    = uint32(5)
)

// TestPingPongRoundTrip proves the milestone 1 contract:
// Go -> CMD_PING -> C worker -> EV_PONG -> Go drain -> dispatch.
//
// Sends N pings with random nonces, collects all pongs on a channel,
// asserts every nonce round-tripped.
func TestPingPongRoundTrip(t *testing.T) {
	const N = 100

	if err := Init(testBridgeConfig(64, 256)); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(Shutdown)

	pongs := make(chan uint32, N)
	dispatch := func(evType uint32, payload []byte) {
		if evType != evPong {
			t.Errorf("unexpected event type: %d", evType)
			return
		}
		if len(payload) < 8 {
			t.Errorf("short pong payload: %d bytes", len(payload))
			return
		}
		// wire format: [uint32 ev_type][uint32 nonce]
		nonce := binary.LittleEndian.Uint32(payload[4:8])
		pongs <- nonce
	}

	if err := Start(dispatch); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(Stop)

	if err := LaunchWorkers(); err != nil {
		t.Fatalf("LaunchWorkers: %v", err)
	}

	rng := rand.New(rand.NewSource(1))
	sent := make([]uint32, N)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < N; i++ {
			nonce := rng.Uint32()
			sent[i] = nonce
			for {
				err := Ping(nonce)
				if err == nil {
					break
				}
				// cmd ring full — back off briefly.
				time.Sleep(200 * time.Microsecond)
			}
		}
	}()
	wg.Wait()

	// Collect pongs with a budget.
	received := make(map[uint32]int, N)
	deadline := time.After(5 * time.Second)
	for len(received) < N {
		select {
		case n := <-pongs:
			received[n]++
		case <-deadline:
			t.Fatalf("timeout: got %d/%d pongs", len(received), N)
		}
	}

	// Every sent nonce must appear.
	for _, n := range sent {
		if received[n] == 0 {
			t.Errorf("missing pong for nonce %#08x", n)
		}
	}
}

// TestUEContextSetupRelease proves the milestone 2 contract:
//
//	Go -> UEContextSetup(42)       -> C ue_create -> EV_UE_CONTEXT_SETUP_COMPLETE rc=0
//	Go -> UEContextSetup(42)       -> already active -> ack rc=-EEXIST
//	Go -> UEContextRelease(42)     -> C ue_release -> ack rc=0
//	Go -> UEContextRelease(42)     -> no entry    -> ack rc=-ENOENT
//
// Acks come back on the drain goroutine's dispatch callback; the test
// routes them to per-type channels and asserts on (ue_id, rc) tuples.
func TestUEContextSetupRelease(t *testing.T) {
	if err := Init(testBridgeConfig(64, 256)); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(Shutdown)

	type ack struct {
		ueID uint32
		rc   int32
	}
	setupAcks := make(chan ack, 16)
	releaseAcks := make(chan ack, 16)

	dispatch := func(evType uint32, payload []byte) {
		if len(payload) < 12 {
			return
		}
		a := ack{
			ueID: binary.LittleEndian.Uint32(payload[4:8]),
			rc:   int32(binary.LittleEndian.Uint32(payload[8:12])),
		}
		switch evType {
		case evUEContextSetupComplete:
			setupAcks <- a
		case evUEContextReleaseComplete:
			releaseAcks <- a
		}
	}

	if err := Start(dispatch); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(Stop)
	if err := LaunchWorkers(); err != nil {
		t.Fatalf("LaunchWorkers: %v", err)
	}

	waitAck := func(ch chan ack, deadline time.Duration) (ack, bool) {
		select {
		case a := <-ch:
			return a, true
		case <-time.After(deadline):
			return ack{}, false
		}
	}

	const ueID uint32 = 42

	// 1. First setup must succeed.
	if err := UEContextSetup(ueID, []byte("cfg-v0")); err != nil {
		t.Fatalf("UEContextSetup: %v", err)
	}
	if a, ok := waitAck(setupAcks, time.Second); !ok {
		t.Fatal("no setup ack #1")
	} else if a.ueID != ueID || a.rc != 0 {
		t.Fatalf("setup ack #1 = %+v, want {ueID:%d rc:0}", a, ueID)
	}

	// 2. Second setup on same UE must return -EEXIST.
	if err := UEContextSetup(ueID, []byte("cfg-v1")); err != nil {
		t.Fatalf("UEContextSetup #2: %v", err)
	}
	if a, ok := waitAck(setupAcks, time.Second); !ok {
		t.Fatal("no setup ack #2")
	} else if a.ueID != ueID || a.rc != -int32(syscall.EEXIST) {
		t.Fatalf("setup ack #2 = %+v, want rc=-%d (EEXIST)", a, syscall.EEXIST)
	}

	// 3. Release must succeed.
	if err := UEContextRelease(ueID); err != nil {
		t.Fatalf("UEContextRelease: %v", err)
	}
	if a, ok := waitAck(releaseAcks, time.Second); !ok {
		t.Fatal("no release ack #1")
	} else if a.ueID != ueID || a.rc != 0 {
		t.Fatalf("release ack #1 = %+v, want rc=0", a)
	}

	// 4. Release on a released UE must return -ENOENT.
	if err := UEContextRelease(ueID); err != nil {
		t.Fatalf("UEContextRelease #2: %v", err)
	}
	if a, ok := waitAck(releaseAcks, time.Second); !ok {
		t.Fatal("no release ack #2")
	} else if a.ueID != ueID || a.rc != -int32(syscall.ENOENT) {
		t.Fatalf("release ack #2 = %+v, want rc=-%d (ENOENT)", a, syscall.ENOENT)
	}
}

// TestULSDUPipeline proves DL and UL are inverses.
//
// Flow: send a DL SDU, capture the emitted TB on the way out, feed
// that TB back in as a simulated UL TB, and expect EV_UL_SDU
// carrying the original bytes with matching (ue_id, drb_id, lcid,
// sn).
func TestULSDUPipeline(t *testing.T) {
	if err := Init(testBridgeConfig(64, 256)); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(Shutdown)
	configureTestScheduler(t)

	tbCh := make(chan []byte, 4)
	type ulRx struct {
		ueID    uint32
		drbID   uint8
		lcid    uint8
		sn      uint16
		payload []byte
	}
	ulCh := make(chan ulRx, 4)

	dispatch := func(evType uint32, p []byte) {
		switch evType {
		case evNFAPIRX:
			if len(p) < 16 {
				return
			}
			bodyLen := binary.LittleEndian.Uint32(p[4:8])
			if uint32(len(p)-8) < bodyLen || bodyLen < 8 {
				return
			}
			frame := p[8 : 8+bodyLen]
			h, err := NFAPIDecodeHdr(frame)
			if err != nil || h.MsgID != 0x0085 || h.MessageLength != bodyLen {
				return
			}
			ind, err := NFAPIDecodeRXDataInd(frame[8:])
			if err != nil || len(ind.PDUs) != 1 {
				return
			}
			tb := append([]byte(nil), ind.PDUs[0].Data...)
			tbCh <- tb
		case evULSDU:
			// struct ev_ul_sdu_hdr (packed):
			//   [0..4)   ev_type
			//   [4..8)   ue_id
			//   [8]      drb_id
			//   [9]      lcid
			//   [10..12) sn
			//   [12..14) sdu_len
			//   [14..16) reserved
			//   [16..)   sdu
			if len(p) < 16 {
				return
			}
			sdu_len := binary.LittleEndian.Uint16(p[12:14])
			if int(sdu_len) > len(p)-16 {
				return
			}
			payload := make([]byte, sdu_len)
			copy(payload, p[16:16+int(sdu_len)])
			ulCh <- ulRx{
				ueID:    binary.LittleEndian.Uint32(p[4:8]),
				drbID:   p[8],
				lcid:    p[9],
				sn:      binary.LittleEndian.Uint16(p[10:12]),
				payload: payload,
			}
		}
	}

	if err := Start(dispatch); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(Stop)
	if err := LaunchWorkers(); err != nil {
		t.Fatalf("LaunchWorkers: %v", err)
	}

	// Derived, not hardcoded: this used to be a literal that was
	// only valid while the UE table held 1024 entries.
	ueID := uint32(MaxUEs()) - 3
	const drbID uint8 = 1
	lcid := establishTestDRB(t, ueID, drbID)

	original := []byte("uplink round-trip payload — DL/UL inverse check")
	if err := DLSDU(ueID, drbID, lcid, original); err != nil {
		t.Fatalf("DLSDU: %v", err)
	}

	var tb []byte
	select {
	case tb = <-tbCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("no DL TB within 2s: stats=%+v policyReady=%v radioReady=%v",
			DataPathStats(), SchedulerPolicyReady(), SchedulerRadioReady())
	}

	if err := InjectULTB(ueID, drbID, tb); err != nil {
		t.Fatalf("InjectULTB: %v", err)
	}

	select {
	case got := <-ulCh:
		if got.ueID != ueID {
			t.Errorf("UL ue_id = %d, want %d", got.ueID, ueID)
		}
		if got.drbID != drbID {
			t.Errorf("UL drb_id = %d, want %d", got.drbID, drbID)
		}
		if got.lcid != lcid {
			t.Errorf("UL lcid = %d, want %d", got.lcid, lcid)
		}
		// DL used SN=0 for this UE's first TX; UL decode must see the same.
		if got.sn != 0 {
			t.Errorf("UL sn = %d, want 0", got.sn)
		}
		if string(got.payload) != string(original) {
			t.Fatalf("UL SDU mismatch:\n  got:  %q\n  want: %q",
				got.payload, original)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no EV_UL_SDU within 2s")
	}
}
