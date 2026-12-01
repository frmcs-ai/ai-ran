// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import (
	"encoding/binary"
	"fmt"
	"net"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
	"github.com/mmt/mmt-studio-gnb/libs/qos"
	slicepkg "github.com/mmt/mmt-studio-gnb/libs/slice"
)

// UPFTunnelFromTransfer extracts the UPF's UL NG-U (N3) GTP-U tunnel — the
// endpoint the CU-UP forwards uplink user data to — from a
// PDUSessionResourceSetupRequestTransfer (TS 38.413 §9.3.2.2,
// UL-NGU-UP-TNL-Information / IdULNGUUPTNLInformation). Returns the UPF
// address (dotted string), the N3 TEID, and ok=false if absent.
func UPFTunnelFromTransfer(transfer []byte) (addr string, teid uint32, ok bool) {
	if len(transfer) == 0 {
		return "", 0, false
	}
	xfer := &ngapgen.PDUSessionResourceSetupRequestTransfer{}
	if err := xfer.UnmarshalAPER(transfer); err != nil {
		return "", 0, false
	}
	for _, ie := range xfer.ProtocolIEs {
		if int64(ie.Id) != int64(ngapgen.IdULNGUUPTNLInformation) {
			continue
		}
		up := ie.Value.UPTransportLayerInformation
		if up == nil || up.Present != ngapgen.UPTransportLayerInformationPresentGTPTunnel ||
			up.GTPTunnel == nil {
			continue
		}
		gt := up.GTPTunnel
		ipBytes := gt.TransportLayerAddress.Bytes
		if (len(ipBytes) != 4 && len(ipBytes) != 16) || len(gt.GTPTEID) < 4 {
			continue
		}
		return net.IP(ipBytes).String(), binary.BigEndian.Uint32([]byte(gt.GTPTEID)[:4]), true
	}
	return "", 0, false
}

// FlowProfile is the per-QoS-Flow shape the orchestrator + E1AP
// setup paths need: 5QI mapped to a qos.Behavior, plus the
// AMF-provided ARP overrides applied on top.
//
// One PDU Session may carry multiple flows. The 5QI evidence describes QoS
// characteristics only; it does not infer a service/slice category.
type FlowProfile struct {
	QFI                  uint8
	Behavior             qos.Behavior
	ARPPriority          uint8
	PreemptCapability    bool
	PreemptVulnerability bool
	// The Behavior value is a per-flow copy. Optional non-dynamic descriptor
	// fields override standardized table values as required by local TS 23.501
	// v19.8.0 clauses 5.7.3.3, 5.7.3.6 and 5.7.3.7. Presence remains explicit
	// so observability can distinguish a table value from signalled evidence.
	PriorityLevelOverridePresent          bool
	AveragingWindowOverridePresent        bool
	MaximumDataBurstVolumeOverridePresent bool

	// Guaranteed Flow Bit Rate (TS 38.413 §9.3.1.20), kbit/s. Non-zero
	// only for GBR flows carrying GBR-QosInformation; drives per-slice
	// GBR admission (TS 23.501 §5.7.2).
	GFBRDLKbps int64
	GFBRULKbps int64
}

// IsDelayCriticalGBR reports only the standardized resource type represented
// by the 5QI. It deliberately does not infer URLLC or any other service label.
func (f FlowProfile) IsDelayCriticalGBR() bool { return f.Behavior.IsDelayCriticalGBR() }

// QosFlowProfilesFromTransfer decodes the per-PDU-session
// PDUSessionResourceSetupRequestTransfer OCTET STRING and extracts
// one FlowProfile per QoSFlowSetupRequestItem.
//
// Empty, malformed, dynamically assigned, and unknown standardized
// profiles are rejected. The current E1/F1 flow model carries only a
// standardized 5QI; accepting a dynamic profile here would discard the
// complete characteristics that TS 23.501 v19.8.0 section 5.7 requires.
func QosFlowProfilesFromTransfer(transfer []byte) ([]FlowProfile, error) {
	if len(transfer) == 0 {
		return nil, fmt.Errorf("NGAP QoS transfer is empty")
	}
	xfer := &ngapgen.PDUSessionResourceSetupRequestTransfer{}
	if err := xfer.UnmarshalAPER(transfer); err != nil {
		return nil, fmt.Errorf("decode NGAP QoS transfer: %w", err)
	}
	var profiles []FlowProfile
	foundList := false
	for _, ie := range xfer.ProtocolIEs {
		if int64(ie.Id) != int64(ngapgen.IdQosFlowSetupRequestList) {
			continue
		}
		list := ie.Value.QosFlowSetupRequestList
		if list == nil {
			return nil, fmt.Errorf("NGAP QoS flow setup list IE has no value")
		}
		foundList = true
		for _, flow := range *list {
			fp, err := flowProfileFromItem(flow)
			if err != nil {
				return nil, err
			}
			profiles = append(profiles, fp)
		}
	}
	if !foundList || len(profiles) == 0 {
		return nil, fmt.Errorf("NGAP QoS transfer contains no flow setup items")
	}
	return profiles, nil
}

func flowProfileFromItem(item ngapgen.QosFlowSetupRequestItem) (FlowProfile, error) {
	out := FlowProfile{
		QFI: uint8(int64(item.QosFlowIdentifier)),
	}
	params := item.QosFlowLevelQosParameters
	switch params.QosCharacteristics.Present {
	case ngapgen.QosCharacteristicsPresentNonDynamic5QI:
		if params.QosCharacteristics.NonDynamic5QI == nil {
			return FlowProfile{}, fmt.Errorf("QFI %d: non-dynamic 5QI descriptor is absent", out.QFI)
		}
		fiveQI := uint8(int64(params.QosCharacteristics.NonDynamic5QI.FiveQI))
		behavior, ok := qos.Lookup(fiveQI)
		if !ok {
			return FlowProfile{}, fmt.Errorf("QFI %d: standardized 5QI %d is not implemented", out.QFI, fiveQI)
		}
		out.Behavior = behavior // copy; never mutate libs/qos standardized rows
		desc := params.QosCharacteristics.NonDynamic5QI
		if desc.PriorityLevelQos != nil {
			v := int64(*desc.PriorityLevelQos)
			if v < 1 || v > 127 {
				return FlowProfile{}, fmt.Errorf("QFI %d: Priority Level QoS %d is outside 1..127", out.QFI, v)
			}
			out.Behavior.PriorityLevel = uint8(v)
			out.PriorityLevelOverridePresent = true
		}
		if desc.AveragingWindow != nil {
			v := int64(*desc.AveragingWindow)
			if v < 0 || v > 4095 {
				return FlowProfile{}, fmt.Errorf("QFI %d: Averaging Window %d ms is outside 0..4095", out.QFI, v)
			}
			out.Behavior.AveragingWindowMs = uint16(v)
			out.AveragingWindowOverridePresent = true
		}
		if desc.MaximumDataBurstVolume != nil {
			v := int64(*desc.MaximumDataBurstVolume)
			if v < 0 || v > 2_000_000 {
				return FlowProfile{}, fmt.Errorf("QFI %d: Maximum Data Burst Volume %d bytes is outside 0..2000000", out.QFI, v)
			}
			out.Behavior.MaximumDataBurstVolumeBytes = uint32(v)
			out.MaximumDataBurstVolumeOverridePresent = true
		}
	case ngapgen.QosCharacteristicsPresentDynamic5QI:
		return FlowProfile{}, fmt.Errorf("QFI %d: dynamic 5QI requires end-to-end characteristic propagation", out.QFI)
	default:
		return FlowProfile{}, fmt.Errorf("QFI %d: unsupported QoS characteristics choice %d", out.QFI, params.QosCharacteristics.Present)
	}
	// ARP overrides from the AMF.
	arp := params.AllocationAndRetentionPriority
	out.ARPPriority = uint8(int64(arp.PriorityLevelARP))
	// Capability enum (TS 38.413 §9.3.1.40):
	//   0 = shall-not-trigger-pre-emption
	//   1 = may-trigger-pre-emption
	// Vulnerability enum:
	//   0 = not-pre-emptable
	//   1 = pre-emptable
	out.PreemptCapability = int64(arp.PreEmptionCapability) == 1
	out.PreemptVulnerability = int64(arp.PreEmptionVulnerability) == 1
	// GBR-QosInformation (TS 38.413 §9.3.1.20) — present only for GBR
	// flows. GFBR is in bit/s; store as kbit/s for slice accounting.
	if gbr := params.GBRQosInformation; gbr != nil {
		dlBits := int64(gbr.GuaranteedFlowBitRateDL)
		ulBits := int64(gbr.GuaranteedFlowBitRateUL)
		if dlBits < 0 || ulBits < 0 {
			return FlowProfile{}, fmt.Errorf("QFI %d: GFBR must be non-negative", out.QFI)
		}
		// Existing CU admission ABI is kbit/s. Use ceiling conversion so any
		// positive signalled bit rate reserves at least 1 kbit/s and never
		// understates the requested guaranteed rate.
		out.GFBRDLKbps = dlBits / 1000
		if dlBits%1000 != 0 {
			out.GFBRDLKbps++
		}
		out.GFBRULKbps = ulBits / 1000
		if ulBits%1000 != 0 {
			out.GFBRULKbps++
		}
	}
	return out, nil
}

// SessionFlowProfiles is the per-PDU-session flow list extracted
// from a full PDUSessionResourceSetupRequest. One entry per
// PDUSessionResourceSetupItemSUReq, with the per-flow profiles
// decoded from its transfer container.
type SessionFlowProfiles struct {
	PDUSessionID              uint8
	PDUSessionType            uint8
	SliceSST                  uint8  // S-NSSAI SST per TS 23.501 §5.15.2.1
	SliceSD                   uint32 // 24-bit SD value; zero is a valid value
	SliceSDPresent            bool   // SD is OPTIONAL; preserve presence separately
	IntegrityProtection       uint8
	ConfidentialityProtection uint8
	SecurityIndicationPresent bool
	NGULAddr                  []byte
	NGULTEID                  uint32
	Flows                     []FlowProfile
}

func sessionSetupFromTransfer(transfer []byte) (sessionType, integrity, confidentiality uint8, securityPresent bool, addr []byte, teid uint32, err error) {
	xfer := &ngapgen.PDUSessionResourceSetupRequestTransfer{}
	if err = xfer.UnmarshalAPER(transfer); err != nil {
		return 0, 0, 0, false, nil, 0, fmt.Errorf("decode NGAP session transfer: %w", err)
	}
	var haveType, haveSecurity, haveTunnel bool
	for _, ie := range xfer.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(ngapgen.IdPDUSessionType):
			if ie.Value.PDUSessionType != nil {
				sessionType = uint8(*ie.Value.PDUSessionType)
				haveType = true
			}
		case int64(ngapgen.IdSecurityIndication):
			if ie.Value.SecurityIndication != nil {
				integrity = uint8(ie.Value.SecurityIndication.IntegrityProtectionIndication)
				confidentiality = uint8(ie.Value.SecurityIndication.ConfidentialityProtectionIndication)
				haveSecurity = true
			}
		case int64(ngapgen.IdULNGUUPTNLInformation):
			up := ie.Value.UPTransportLayerInformation
			if up != nil && up.Present == ngapgen.UPTransportLayerInformationPresentGTPTunnel && up.GTPTunnel != nil &&
				(len(up.GTPTunnel.TransportLayerAddress.Bytes) == 4 || len(up.GTPTunnel.TransportLayerAddress.Bytes) == 16) && len(up.GTPTunnel.GTPTEID) == 4 {
				addr = append([]byte(nil), up.GTPTunnel.TransportLayerAddress.Bytes...)
				teid = binary.BigEndian.Uint32(up.GTPTunnel.GTPTEID)
				haveTunnel = teid != 0
			}
		}
	}
	if !haveType || !haveTunnel {
		return 0, 0, 0, false, nil, 0, fmt.Errorf("NGAP session transfer missing mandatory PDU type or UL NG-U tunnel")
	}
	return sessionType, integrity, confidentiality, haveSecurity, addr, teid, nil
}

// FlowProfilesFromRequest walks the full
// PDUSessionResourceSetupRequest, decoding each session's transfer
// container and returning the per-session flow lists.
func FlowProfilesFromRequest(pdu *ngapgen.PDUSessionResourceSetupRequest) ([]SessionFlowProfiles, error) {
	if pdu == nil {
		return nil, fmt.Errorf("PDU Session Resource Setup Request is nil")
	}
	var out []SessionFlowProfiles
	foundList := false
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) != int64(ngapgen.IdPDUSessionResourceSetupListSUReq) {
			continue
		}
		list := ie.Value.PDUSessionResourceSetupListSUReq
		if list == nil {
			return nil, fmt.Errorf("PDU Session Resource Setup list IE has no value")
		}
		foundList = true
		for _, item := range *list {
			var sst uint8
			if len(item.SNSSAI.SST) > 0 {
				sst = item.SNSSAI.SST[0]
			}
			var sd uint32
			sdPresent := item.SNSSAI.SD != nil
			if item.SNSSAI.SD != nil {
				b := []byte(*item.SNSSAI.SD)
				if len(b) != 3 {
					return nil, fmt.Errorf("PDU session %d: S-NSSAI SD must contain exactly 3 octets", int64(item.PDUSessionID))
				}
				sd = uint32(b[0])<<16 | uint32(b[1])<<8 | uint32(b[2])
				// Checked-in TS 23.003 v19.7.0 clause 28.4.2 reserves
				// FFFFFF to mean that no SD is associated with the SST.
				if sd == 0xFFFFFF {
					sd = 0
					sdPresent = false
				}
			}
			if err := (slicepkg.Key{SST: sst, SD: sd, SDPresent: sdPresent}).Validate(); err != nil {
				return nil, fmt.Errorf("PDU session %d: invalid S-NSSAI: %w", int64(item.PDUSessionID), err)
			}
			flows, err := QosFlowProfilesFromTransfer(item.PDUSessionResourceSetupRequestTransfer)
			if err != nil {
				return nil, fmt.Errorf("PDU session %d: %w", int64(item.PDUSessionID), err)
			}
			sessionType, integrity, confidentiality, securityPresent, ngulAddr, ngulTEID, err := sessionSetupFromTransfer(item.PDUSessionResourceSetupRequestTransfer)
			if err != nil {
				return nil, fmt.Errorf("PDU session %d: %w", int64(item.PDUSessionID), err)
			}
			out = append(out, SessionFlowProfiles{
				PDUSessionID:              uint8(int64(item.PDUSessionID)),
				PDUSessionType:            sessionType,
				SliceSST:                  sst,
				SliceSD:                   sd,
				SliceSDPresent:            sdPresent,
				IntegrityProtection:       integrity,
				ConfidentialityProtection: confidentiality,
				SecurityIndicationPresent: securityPresent,
				NGULAddr:                  ngulAddr,
				NGULTEID:                  ngulTEID,
				Flows:                     flows,
			})
		}
	}
	if !foundList || len(out) == 0 {
		return nil, fmt.Errorf("PDU Session Resource Setup Request contains no sessions")
	}
	return out, nil
}

// DominantFlow returns the flow with the highest URLLC stringency.
// Order:
//  1. URLLC (delay-critical GBR) before GBR before non-GBR
//  2. Within tier, lower PriorityLevel wins (lower number = higher
//     priority per TS 23.501 §5.7.3.3)
//  3. Within priority, lower PDB wins
//
// Returns the zero-value FlowProfile if the input is empty.
func DominantFlow(profiles []FlowProfile) FlowProfile {
	if len(profiles) == 0 {
		return FlowProfile{}
	}
	best := profiles[0]
	for _, p := range profiles[1:] {
		if dominates(p, best) {
			best = p
		}
	}
	return best
}

func dominates(a, b FlowProfile) bool {
	rankA, rankB := resourceRank(a.Behavior.Resource), resourceRank(b.Behavior.Resource)
	if rankA != rankB {
		return rankA > rankB
	}
	if a.Behavior.PriorityLevel != b.Behavior.PriorityLevel {
		return a.Behavior.PriorityLevel < b.Behavior.PriorityLevel
	}
	return a.Behavior.PacketDelayBudgetMs < b.Behavior.PacketDelayBudgetMs
}

func resourceRank(r qos.ResourceType) int {
	switch r {
	case qos.ResourceTypeDelayCriticalGBR:
		return 3
	case qos.ResourceTypeGBR:
		return 2
	}
	return 1
}
