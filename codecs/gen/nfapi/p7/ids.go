// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package p7 — SCF 222.10.x P7 slot-timed message codecs.
//
// Nine core messages that span the MAC↔PHY data path:
//
//	┌── MAC → PHY (gNB-side "requests") ───────────┐
//	│  DL_TTI.req   0x0080   slot DL schedule       │
//	│  UL_TTI.req   0x0081   slot UL schedule       │
//	│  UL_DCI.req   0x0083   slot UL DCI list       │
//	│  TX_Data.req  0x0084   DL PDU bytes           │
//	└───────────────────────────────────────────────┘
//	┌── PHY → MAC (gNB-side "indications") ─────────┐
//	│  Slot.ind     0x0082   slot boundary tick     │
//	│  RX_Data.ind  0x0085   UL PDU bytes           │
//	│  CRC.ind      0x0086   PUSCH CRC results      │
//	│  UCI.ind      0x0087   UCI on PUSCH/PUCCH     │
//	│  RACH.ind     0x0089   RA preamble detection  │
//	└───────────────────────────────────────────────┘
package p7

// SCF 222.10.04 §3.4.1 — P7 message IDs (16-bit).
const (
	MsgIDDLTTIReq   uint16 = 0x0080
	MsgIDULTTIReq   uint16 = 0x0081
	MsgIDSlotInd    uint16 = 0x0082
	MsgIDULDCIReq   uint16 = 0x0083
	MsgIDTXDataReq  uint16 = 0x0084
	MsgIDRXDataInd  uint16 = 0x0085
	MsgIDCRCInd     uint16 = 0x0086
	MsgIDUCIInd     uint16 = 0x0087
	MsgIDSRSInd     uint16 = 0x0088
	MsgIDRACHInd    uint16 = 0x0089
)
