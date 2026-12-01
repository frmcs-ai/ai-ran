// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package p5 — SCF 222.10.x P5 configuration-plane messages and the
// VNF/PNF state machine they drive.
//
//	VNF (MAC / L2-side)           PNF (PHY / L1-side)
//	───────────────────          ────────────────────
//	       ── PARAM.req ──────────►
//	       ◄── PARAM.rsp ─────────
//	       ── CONFIG.req ─────────►
//	       ◄── CONFIG.rsp ────────
//	       ── START.req ──────────►
//	       ◄── START.rsp ─────────
//	             (P7 flows)
//	       ── STOP.req ───────────►
//	       ◄── STOP.rsp ──────────
//	       ◄── ERROR.ind ── (any time, from PNF)
//
// State machine:
//
//	IDLE ── PARAM.rsp ──► IDLE_PARAMETERISED
//	IDLE_PARAMETERISED ── CONFIG.rsp ──► CONFIGURED
//	CONFIGURED ── START.rsp ──► RUNNING
//	RUNNING ── STOP.rsp ──► CONFIGURED
//	(any) ── ERROR.ind ──► IDLE  (per error severity)
package p5

// SCF 222.10.04 §3.3.1 — P5 message IDs. Values are from the
// vendor-extension range; real wire values may differ slightly
// between v2.10.x minor releases.
const (
	MsgIDParamReq  uint16 = 0x0001
	MsgIDParamRsp  uint16 = 0x0002
	MsgIDConfigReq uint16 = 0x0003
	MsgIDConfigRsp uint16 = 0x0004
	MsgIDStartReq  uint16 = 0x0005
	MsgIDStartRsp  uint16 = 0x0006
	MsgIDStopReq   uint16 = 0x0007
	MsgIDStopRsp   uint16 = 0x0008
	MsgIDErrorInd  uint16 = 0x0009
)

// Error codes for ERROR.ind (SCF 222.10.04 §3.3.1.8).
const (
	ErrMsgInvalidState     uint8 = 0x01
	ErrMsgInvalidConfig    uint8 = 0x02
	ErrMsgSFNOutOfSync     uint8 = 0x03
	ErrMsgSlotErr          uint8 = 0x04
)

// P5 TLV tags (SCF 222.10.04 §3.3.2). Generic "configuration" family —
// the full spec defines ~100 TLVs; we start with the handful used by
// state-machine transitions and tests. More can be added without
// codec changes.
const (
	TagReleaseVersion    uint16 = 0x0001
	TagPhyState          uint16 = 0x0002
	TagCellID            uint16 = 0x0003
	TagSubcarrierSpacing uint16 = 0x0004
	TagDLBandwidth       uint16 = 0x0005
	TagULBandwidth       uint16 = 0x0006
	TagErrorCode         uint16 = 0x0007
	TagSFN               uint16 = 0x0008
	TagSlot              uint16 = 0x0009
	TagVendorData        uint16 = 0x0FFE
)
