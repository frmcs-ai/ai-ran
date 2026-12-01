// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package sdap wraps the CU-UP C-side SDAP entity table (TS 37.324).
// One entity per (ue_id, pdu_session_id) maps QoS flows onto DRBs.
package sdap

// #cgo CFLAGS: -I${SRCDIR}/../../c/include
// #cgo LDFLAGS: -L${SRCDIR}/../../c/build -locuup -lpthread -lcrypto -lz
//
// #include <errno.h>
// #include <stdint.h>
// #include <stdlib.h>
// #include "sdap.h"
// #include "sdap_ent_table.h"
import "C"

import (
	"errors"
	"fmt"
	"sync"
	"unsafe"
)

var configuredMaxDRBsPerSession uint32

// DRBConfig mirrors struct sdap_drb_cfg.
type DRBConfig struct {
	DRBID        uint8
	DLSDAPHeader bool
	ULSDAPHeader bool
	DefaultDRB   bool
}

// Config mirrors struct sdap_config.
type Config struct {
	PDUSessionID      uint32
	DRBs              []DRBConfig
	Sidelink          bool
	SidelinkGroupcast bool
}

// Init brings up the per-process SDAP entity table.
func Init(maxSessionsPerUE, maxDRBsPerSession uint32) error {
	mu.Lock()
	defer mu.Unlock()
	if initialized {
		sdapLoggerValue.Load().(sdapLogBinding).logger.Debugf("[sdap] Init ignored: entity table already initialized")
		return nil
	}
	if maxSessionsPerUE == 0 || maxDRBsPerSession == 0 || maxDRBsPerSession > 29 {
		return errors.New("sdap: max sessions per UE and max DRBs per session must be explicit; DRB limit must be within TS 38.331 maxDRB=29")
	}
	if rc := C.sdap_set_max_drbs_per_session(C.uint32_t(maxDRBsPerSession)); rc != 0 {
		return fmt.Errorf("sdap: configure max DRBs per session rc=%d", int(rc))
	}
	// The C runtime (gnb_up_init) sizes the entity table itself from the
	// UE table it just created; that call returns -EALREADY (114) here
	// and is the expected path from up.Init. Any other refusal means the
	// UE table is not sized, which only up.Init can fix.
	rc := C.sdap_ent_init(C.uint32_t(maxSessionsPerUE))
	if rc != 0 && rc != -C.EALREADY {
		sdapLoggerValue.Load().(sdapLogBinding).logger.Errorf("[sdap] entity table initialization failed rc=%d", int(rc))
		return errors.New("sdap: entity table requires the explicitly sized CU-UP UE table; initialize through up.Init")
	}
	ownsTable = rc == 0
	initialized = true
	configuredMaxDRBsPerSession = maxDRBsPerSession
	sdapLoggerValue.Load().(sdapLogBinding).logger.Infof("[sdap] entity table initialized")
	return nil
}

// Shutdown tears the table down.
func Shutdown() {
	mu.Lock()
	defer mu.Unlock()
	if !initialized {
		return
	}
	// Only tear down a table this package created; when the C runtime
	// sized it (the up.Init path), gnb_up_shutdown releases it.
	if ownsTable {
		C.sdap_ent_shutdown()
	}
	ownsTable = false
	initialized = false
	configuredMaxDRBsPerSession = 0
	sdapLoggerValue.Load().(sdapLogBinding).logger.Infof("[sdap] entity table stopped")
}

// Establish creates one SDAP entity for (ueID, pduSessionID). The local
// deployment policy supplied to Init bounds DRBs per session; TS 37.324 does
// not define an implementation storage capacity.
func Establish(ueID uint32, cfg Config) error {
	if configuredMaxDRBsPerSession == 0 {
		return errors.New("sdap: entity table policy is not initialized")
	}
	if uint32(len(cfg.DRBs)) > configuredMaxDRBsPerSession {
		sessionLogger(ueID, cfg.PDUSessionID, 0).Warnf("[sdap] establish rejected: drb_count=%d exceeds configured_limit=%d", len(cfg.DRBs), configuredMaxDRBsPerSession)
		return fmt.Errorf("sdap: too many DRBs (%d > %d)", len(cfg.DRBs), configuredMaxDRBsPerSession)
	}
	var c C.struct_sdap_config
	c.pdu_session_id = C.uint32_t(cfg.PDUSessionID)
	c.n_drbs = C.uint8_t(len(cfg.DRBs))
	if cfg.Sidelink {
		c.sidelink = 1
	}
	if cfg.SidelinkGroupcast {
		c.sidelink_groupcast = 1
	}
	for i, d := range cfg.DRBs {
		c.drbs[i].drb_id = C.uint8_t(d.DRBID)
		if d.DLSDAPHeader {
			c.drbs[i].dl_sdap_header = 1
		}
		if d.ULSDAPHeader {
			c.drbs[i].ul_sdap_header = 1
		}
		if d.DefaultDRB {
			c.drbs[i].default_drb = 1
		}
	}
	if h := C.sdap_ent_establish(C.uint32_t(ueID), C.uint32_t(cfg.PDUSessionID), &c, nil, nil); h == nil {
		sessionLogger(ueID, cfg.PDUSessionID, 0).Errorf("[sdap] entity establish failed drb_count=%d sidelink=%t groupcast=%t",
			len(cfg.DRBs), cfg.Sidelink, cfg.SidelinkGroupcast)
		return fmt.Errorf("sdap: establish failed for ue=%d pdu=%d", ueID, cfg.PDUSessionID)
	}
	sessionLogger(ueID, cfg.PDUSessionID, 0).Infof("[sdap] entity established drb_count=%d sidelink=%t groupcast=%t",
		len(cfg.DRBs), cfg.Sidelink, cfg.SidelinkGroupcast)
	for _, drb := range cfg.DRBs {
		sessionLogger(ueID, cfg.PDUSessionID, drb.DRBID).Debugf("[sdap] DRB mapping configured dl_header=%t ul_header=%t default_drb=%t",
			drb.DLSDAPHeader, drb.ULSDAPHeader, drb.DefaultDRB)
	}
	return nil
}

// Release tears one entity down.
func Release(ueID uint32, pduSessionID uint32) error {
	if rc := C.sdap_ent_release(C.uint32_t(ueID), C.uint32_t(pduSessionID)); rc != 0 {
		sessionLogger(ueID, pduSessionID, 0).Errorf("[sdap] entity release failed rc=%d", int(rc))
		return errors.New("sdap: release failed")
	}
	sessionLogger(ueID, pduSessionID, 0).Infof("[sdap] entity released")
	return nil
}

// SetULMapping sets a QFI→DRB binding rule and surfaces any end-
// marker PDU emitted as a side effect.
func SetULMapping(ueID, pduSessionID uint32, qfi, drbID uint8) (endMarker []byte, err error) {
	ent := C.sdap_ent_find(C.uint32_t(ueID), C.uint32_t(pduSessionID))
	if ent == nil {
		sessionLogger(ueID, pduSessionID, drbID).Warnf("[sdap] UL mapping rejected qfi=%d: entity not found", qfi)
		return nil, fmt.Errorf("sdap: no entity for ue=%d pdu=%d", ueID, pduSessionID)
	}
	buf := make([]byte, 4)
	var outLen C.uint32_t
	rc := C.sdap_set_ul_mapping(ent, C.uint8_t(qfi), C.uint8_t(drbID),
		(*C.uint8_t)(unsafe.Pointer(&buf[0])), C.uint32_t(len(buf)), &outLen)
	if rc != 0 {
		sessionLogger(ueID, pduSessionID, drbID).Errorf("[sdap] UL mapping failed qfi=%d rc=%d", qfi, int(rc))
		return nil, fmt.Errorf("sdap: set_ul_mapping rc=%d", int(rc))
	}
	if outLen > 0 {
		endMarker = buf[:outLen]
	}
	sessionLogger(ueID, pduSessionID, drbID).Infof("[sdap] UL QFI mapping changed qfi=%d end_marker=%t", qfi, outLen > 0)
	return endMarker, nil
}

var (
	mu          sync.Mutex
	initialized bool
	// ownsTable records whether Init created the C entity table itself
	// (standalone/test use) or found it already sized by gnb_up_init.
	ownsTable bool
)
