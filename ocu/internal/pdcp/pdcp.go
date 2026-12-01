// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package pdcp wraps the CU-UP C-side PDCP entity table (TS 38.323).
// The library lives in ocu/c/src/pdcp/ and is built into ocu/c/build/
// libocuup.a; this package is the cgo bridge ocu-up calls into.
package pdcp

// #cgo CFLAGS: -I${SRCDIR}/../../c/include
// #cgo LDFLAGS: -L${SRCDIR}/../../c/build -locuup -lpthread -lcrypto -lz
//
// #include <stdint.h>
// #include <stdlib.h>
// #include "pdcp.h"
import "C"

import (
	"errors"
	"fmt"
	"sync"
	"unsafe"
)

// RBType (TS 38.323 §4.2.2).
type RBType uint8

const (
	RBSRB     RBType = 0 // SRB0-3
	RBDRB     RBType = 1 // Uu DRB
	RBMRB     RBType = 2 // MBS radio bearer
	RBSLSRB   RBType = 3
	RBSLDRB   RBType = 4
	RBSLMRB   RBType = 5
	RBSLBCDRB RBType = 6
)

// RLCMode (TS 38.323 §4.3.2).
type RLCMode uint8

const (
	RLCTM RLCMode = 0
	RLCUM RLCMode = 1
	RLCAM RLCMode = 2
)

// SNSize — only 12 and 18 are legal (TS 38.323 §6.2.2).
type SNSize uint8

const (
	SN12 SNSize = 12
	SN18 SNSize = 18
)

// Config is the Go mirror of struct pdcp_config (pdcp_entity.h).
// Only the fields ocu-up populates today are surfaced; new ones grow
// in as the bearer setup path needs them.
type Config struct {
	RBType    RBType
	RLCMode   RLCMode
	SNSize    SNSize
	CipherAlg CipherAlg
	CipherKey [16]byte // NEA0 → leave zero
	IntegAlg  IntegAlg
	IntegKey  [16]byte // NIA0 → leave zero
	Bearer    uint8    // 0..31, DRB-ID-1
	// DirectionUL is the flow this entity TRANSMITS: false on the gNB
	// (it transmits downlink and receives uplink), true on a UE. The C
	// entity derives the on-air DIRECTION bit per leg from it (TS 33.501
	// D.2.1.1: "0 for uplink and 1 for downlink").
	DirectionUL        bool
	DiscardTimerMs     uint64
	TReorderingMs      uint64
	OutOfOrderDelivery bool
}

// Init brings up the per-process PDCP entity table. Idempotent.
// Most callers should go through ocu/internal/up.Init instead so
// ue_table_init runs first.
func Init(maxEntitiesPerUE uint32) error {
	mu.Lock()
	defer mu.Unlock()
	if initialized {
		pdcpLoggerValue.Load().(pdcpLogBinding).logger.Debugf("[pdcp] Init ignored: entity table already initialized")
		return nil
	}
	if maxEntitiesPerUE == 0 {
		return errors.New("pdcp: max entities per UE must be greater than zero")
	}
	if rc := C.pdcp_ent_init(C.uint32_t(maxEntitiesPerUE)); rc != 0 {
		pdcpLoggerValue.Load().(pdcpLogBinding).logger.Errorf("[pdcp] entity table initialization failed rc=%d", int(rc))
		return errors.New("pdcp: entity table requires the explicitly sized CU-UP UE table; initialize through up.Init")
	}
	initialized = true
	pdcpLoggerValue.Load().(pdcpLogBinding).logger.Infof("[pdcp] entity table initialized")
	return nil
}

// Shutdown tears the table down.
func Shutdown() {
	mu.Lock()
	defer mu.Unlock()
	if !initialized {
		return
	}
	C.pdcp_ent_shutdown()
	initialized = false
	pdcpLoggerValue.Load().(pdcpLogBinding).logger.Infof("[pdcp] entity table stopped")
}

// Establish creates one PDCP entity for (ueID, rbID). If one already
// exists the C side returns the existing handle; we surface that as
// success.
func Establish(ueID uint32, rbID uint8, cfg Config) error {
	if err := validateSecurityAlgorithms(cfg.CipherAlg, cfg.IntegAlg); err != nil {
		entityLogger(ueID, rbID, cfg.RBType).Warnf("[pdcp] establish rejected: %v", err)
		return err
	}
	c := C.struct_pdcp_config{
		rb_type:          C.enum_pdcp_rb_type(cfg.RBType),
		rlc_mode:         C.enum_pdcp_rlc_mode(cfg.RLCMode),
		sn_size:          C.enum_pdcp_sn_size(cfg.SNSize),
		cipher_alg:       C.enum_pdcp_cipher_alg(cfg.CipherAlg),
		integ_alg:        C.enum_pdcp_integ_alg(cfg.IntegAlg),
		bearer:           C.uint8_t(cfg.Bearer),
		direction_ul:     cboolU8(cfg.DirectionUL),
		discard_timer_ms: C.uint64_t(cfg.DiscardTimerMs),
		t_reordering_ms:  C.uint64_t(cfg.TReorderingMs),
	}
	for i, b := range cfg.CipherKey {
		c.cipher_key[i] = C.uint8_t(b)
	}
	for i, b := range cfg.IntegKey {
		c.integ_key[i] = C.uint8_t(b)
	}
	if cfg.OutOfOrderDelivery {
		c.out_of_order_delivery = 1
	}
	if h := C.pdcp_ent_establish(C.uint32_t(ueID), C.uint8_t(rbID), &c); h == nil {
		entityLogger(ueID, rbID, cfg.RBType).Errorf("[pdcp] establish failed rlc_mode=%d sn_bits=%d cipher_alg=%d integrity_alg=%d",
			cfg.RLCMode, cfg.SNSize, cfg.CipherAlg, cfg.IntegAlg)
		return fmt.Errorf("pdcp: establish failed for ue=%d rb=%d", ueID, rbID)
	}
	// Apply any pre-declared duplication policy (URLLC flows
	// preregister duplication via RequestDuplication before the
	// PDCP entity actually exists). TS 38.323 §5.2.1.2.
	if dupActive(ueID, rbID) {
		if err := SetDuplication(ueID, rbID, true); err != nil {
			entityLogger(ueID, rbID, cfg.RBType).Errorf("[pdcp] apply predeclared duplication policy: %v", err)
			return err
		}
	}
	entityLogger(ueID, rbID, cfg.RBType).Infof("[pdcp] entity established rlc_mode=%d sn_bits=%d cipher_alg=%d integrity_alg=%d direction_ul=%t discard_timer_ms=%d t_reordering_ms=%d duplication=%t",
		cfg.RLCMode, cfg.SNSize, cfg.CipherAlg, cfg.IntegAlg, cfg.DirectionUL,
		cfg.DiscardTimerMs, cfg.TReorderingMs, dupActive(ueID, rbID))
	return nil
}

// Reestablish triggers TS 38.323 §5.1.2.
func Reestablish(ueID uint32, rbID uint8) error {
	if rc := C.pdcp_ent_reestablish(C.uint32_t(ueID), C.uint8_t(rbID)); rc != 0 {
		entityLogger(ueID, rbID, RBType(255)).Errorf("[pdcp] re-establish failed rc=%d", int(rc))
		return errors.New("pdcp: reestablish failed")
	}
	entityLogger(ueID, rbID, RBType(255)).Infof("[pdcp] entity re-established")
	return nil
}

// Suspend triggers TS 38.323 §5.1.4.
func Suspend(ueID uint32, rbID uint8) error {
	if rc := C.pdcp_ent_suspend(C.uint32_t(ueID), C.uint8_t(rbID)); rc != 0 {
		entityLogger(ueID, rbID, RBType(255)).Errorf("[pdcp] suspend failed rc=%d", int(rc))
		return errors.New("pdcp: suspend failed")
	}
	entityLogger(ueID, rbID, RBType(255)).Infof("[pdcp] entity suspended")
	return nil
}

// Release tears one entity down.
func Release(ueID uint32, rbID uint8) error {
	if rc := C.pdcp_ent_release(C.uint32_t(ueID), C.uint8_t(rbID)); rc != 0 {
		entityLogger(ueID, rbID, RBType(255)).Errorf("[pdcp] release failed rc=%d", int(rc))
		return errors.New("pdcp: release failed")
	}
	entityLogger(ueID, rbID, RBType(255)).Infof("[pdcp] entity released")
	return nil
}

// ReestablishWithKeys re-establishes a PDCP entity with new cipher
// and integrity keys. Wraps pdcp_entity_reconfigure with the updated
// config (preserves RB type, RLC mode, SN size).
func ReestablishWithKeys(ueID uint32, rbID uint8, cfg Config) error {
	if err := validateSecurityAlgorithms(cfg.CipherAlg, cfg.IntegAlg); err != nil {
		entityLogger(ueID, rbID, cfg.RBType).Warnf("[pdcp] reconfigure rejected: %v", err)
		return err
	}
	ent := C.pdcp_ent_find(C.uint32_t(ueID), C.uint8_t(rbID))
	if ent == nil {
		entityLogger(ueID, rbID, cfg.RBType).Warnf("[pdcp] reconfigure rejected: entity not found")
		return fmt.Errorf("pdcp: no entity for ue=%d rb=%d", ueID, rbID)
	}
	c := C.struct_pdcp_config{
		rb_type:          C.enum_pdcp_rb_type(cfg.RBType),
		rlc_mode:         C.enum_pdcp_rlc_mode(cfg.RLCMode),
		sn_size:          C.enum_pdcp_sn_size(cfg.SNSize),
		cipher_alg:       C.enum_pdcp_cipher_alg(cfg.CipherAlg),
		integ_alg:        C.enum_pdcp_integ_alg(cfg.IntegAlg),
		bearer:           C.uint8_t(cfg.Bearer),
		direction_ul:     cboolU8(cfg.DirectionUL),
		discard_timer_ms: C.uint64_t(cfg.DiscardTimerMs),
		t_reordering_ms:  C.uint64_t(cfg.TReorderingMs),
	}
	for i, b := range cfg.CipherKey {
		c.cipher_key[i] = C.uint8_t(b)
	}
	for i, b := range cfg.IntegKey {
		c.integ_key[i] = C.uint8_t(b)
	}
	if rc := C.pdcp_entity_reconfigure(
		(*C.struct_pdcp_entity)(unsafe.Pointer(ent)),
		&c,
	); rc != 0 {
		entityLogger(ueID, rbID, cfg.RBType).Errorf("[pdcp] reconfigure failed rc=%d cipher_alg=%d integrity_alg=%d", int(rc), cfg.CipherAlg, cfg.IntegAlg)
		return fmt.Errorf("pdcp: reconfigure failed for ue=%d rb=%d", ueID, rbID)
	}
	entityLogger(ueID, rbID, cfg.RBType).Infof("[pdcp] entity reconfigured cipher_alg=%d integrity_alg=%d sn_bits=%d",
		cfg.CipherAlg, cfg.IntegAlg, cfg.SNSize)
	return nil
}

// SetDuplication toggles PDCP duplication (TS 38.323 §5.2.1.2) for
// the entity.
func SetDuplication(ueID uint32, rbID uint8, active bool) error {
	ent := C.pdcp_ent_find(C.uint32_t(ueID), C.uint8_t(rbID))
	if ent == nil {
		entityLogger(ueID, rbID, RBType(255)).Warnf("[pdcp] duplication update rejected: entity not found")
		return fmt.Errorf("pdcp: no entity for ue=%d rb=%d", ueID, rbID)
	}
	var v C.uint8_t
	if active {
		v = 1
	}
	C.pdcp_duplication_set(
		(*C.struct_pdcp_entity)(unsafe.Pointer(ent)),
		v,
	)
	entityLogger(ueID, rbID, RBType(255)).Infof("[pdcp] duplication state changed active=%t", active)
	return nil
}

func cboolU8(b bool) C.uint8_t {
	if b {
		return 1
	}
	return 0
}

var (
	mu          sync.Mutex
	initialized bool
)
