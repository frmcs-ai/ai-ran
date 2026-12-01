// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
)

// ParsedIndication peels the IEs out of a RIC Indication PDU into a
// flat struct downstream consumers (xApp hub, service-model
// dispatchers) can work with without dragging in codecs/gen/e2ap.
type ParsedIndication struct {
	RequestorID   uint16
	InstanceID    uint16
	RANFunctionID uint16
	ActionID      uint16
	SN            uint32
	Type          uint8 // 0=report, 1=insert
	Header        []byte
	Message       []byte
	CallProcessID []byte
}

// ParseIndication decodes the body of a RIC Indication DecodedPDU.
// Returns ok=false if the body isn't a valid RICindication.
func ParseIndication(pdu *DecodedPDU) (ParsedIndication, bool) {
	var out ParsedIndication
	if pdu == nil {
		return out, false
	}
	ind := &e2apgen.RICindication{}
	if err := ind.UnmarshalAPER(pdu.Body); err != nil {
		return out, false
	}
	for _, ie := range ind.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(e2apgen.IdRICrequestID):
			if ie.Value.RICrequestID != nil {
				out.RequestorID = uint16(ie.Value.RICrequestID.RicRequestorID)
				out.InstanceID = uint16(ie.Value.RICrequestID.RicInstanceID)
			}
		case int64(e2apgen.IdRANfunctionID):
			if ie.Value.RANfunctionID != nil {
				out.RANFunctionID = uint16(int64(*ie.Value.RANfunctionID))
			}
		case int64(e2apgen.IdRICactionID):
			if ie.Value.RICactionID != nil {
				out.ActionID = uint16(int64(*ie.Value.RICactionID))
			}
		case int64(e2apgen.IdRICindicationSN):
			if ie.Value.RICindicationSN != nil {
				out.SN = uint32(int64(*ie.Value.RICindicationSN))
			}
		case int64(e2apgen.IdRICindicationType):
			if ie.Value.RICindicationType != nil {
				out.Type = uint8(int64(*ie.Value.RICindicationType))
			}
		case int64(e2apgen.IdRICindicationHeader):
			if ie.Value.RICindicationHeader != nil {
				out.Header = []byte(*ie.Value.RICindicationHeader)
			}
		case int64(e2apgen.IdRICindicationMessage):
			if ie.Value.RICindicationMessage != nil {
				out.Message = []byte(*ie.Value.RICindicationMessage)
			}
		case int64(e2apgen.IdRICcallProcessID):
			if ie.Value.RICcallProcessID != nil {
				out.CallProcessID = []byte(*ie.Value.RICcallProcessID)
			}
		}
	}
	return out, true
}
