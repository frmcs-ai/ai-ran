// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import (
	"fmt"
	"strings"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
	"github.com/mmt/mmt-studio-gnb/internal/protocolmeta"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

func (m *Manager) logSetupRequest(wireBytes int) {
	endpoints := m.sctp.Endpoints()
	detail := logpkg.MessageContext{Interface: "ng", From: "CU-CP", To: "AMF", LocalEndpoint: endpoints.Local, RemoteEndpoint: endpoints.Remote,
		Procedure: protocolmeta.Procedure("ngap", ProcNGSetup), ProcedureCode: ProcNGSetup, Outcome: protocolmeta.Outcome(PresentInitiatingMessage), Stage: "queued", Stream: m.nonUEStream(), Bytes: wireBytes}
	logpkg.Module(m.log, "ngap.setup").With(logpkg.AttrMessageContext, detail).Infof("NGSetupRequest TX queued from=CU-CP to=AMF stream=%d wire_bytes=%d global_gnb_id=%q node_name=%q supported_tas=%s paging_drx=%s(%d) response_guard=%s next=await-NGSetupResponse-or-Failure",
		m.nonUEStream(), wireBytes, m.cfg.GlobalGNBID, m.cfg.NodeName, setupTASummary(m.cfg.TALs), ngapgen.PagingDRX(*m.cfg.PagingDRX).String(), *m.cfg.PagingDRX, m.cfg.SetupResponseTimeout)
}

// Setup summaries use the allowlisted network configuration IEs from local
// TS 38.413 v19.3.0 clauses 9.2.6.1-3. NAS, security keys and UE payloads are
// never formatted. Observation is separate from the association FSM decision.
func setupTASummary(tas []TAEntry) string {
	var out []string
	for _, ta := range tas {
		var slices []string
		for _, slice := range ta.Slice {
			s := fmt.Sprintf("sst=%d", slice.SST)
			if slice.SD != nil {
				s += fmt.Sprintf("/sd=%x", *slice.SD)
			}
			slices = append(slices, s)
		}
		out = append(out, fmt.Sprintf("{plmn_bcd=%x tac=%x slices=[%s]}", ta.PLMN, ta.TAC, strings.Join(slices, ",")))
	}
	return "[" + strings.Join(out, ",") + "]"
}

func setupCause(c *ngapgen.Cause) string {
	if c == nil {
		return "absent"
	}
	switch c.Present {
	case ngapgen.CausePresentRadioNetwork:
		if c.RadioNetwork != nil {
			return fmt.Sprintf("radio-network:%s(%d)", c.RadioNetwork.String(), *c.RadioNetwork)
		}
	case ngapgen.CausePresentTransport:
		if c.Transport != nil {
			return fmt.Sprintf("transport:%s(%d)", c.Transport.String(), *c.Transport)
		}
	case ngapgen.CausePresentNas:
		if c.Nas != nil {
			return fmt.Sprintf("nas:%s(%d)", c.Nas.String(), *c.Nas)
		}
	case ngapgen.CausePresentProtocol:
		if c.Protocol != nil {
			return fmt.Sprintf("protocol:%s(%d)", c.Protocol.String(), *c.Protocol)
		}
	case ngapgen.CausePresentMisc:
		if c.Misc != nil {
			return fmt.Sprintf("misc:%s(%d)", c.Misc.String(), *c.Misc)
		}
	}
	return fmt.Sprintf("unresolved-choice-%d", c.Present)
}

func (m *Manager) logSetupOutcome(stream uint16, pdu *DecodedPDU) {
	if pdu == nil || pdu.ProcedureCode != ProcNGSetup {
		return
	}
	log := logpkg.Module(m.log, "ngap.setup")
	switch pdu.Present {
	case PresentSuccessfulOutcome:
		var response ngapgen.NGSetupResponse
		if err := response.UnmarshalAPER(pdu.Body); err != nil {
			log.Warnf("NGSetupResponse RX from=AMF to=CU-CP stream=%d body_bytes=%d summary_decode_error=%v", stream, len(pdu.Body), err)
			return
		}
		name, capacity := "absent", "absent"
		guamis, plmns := "absent", "absent"
		for _, ie := range response.ProtocolIEs {
			v := ie.Value
			if v.AMFName != nil {
				name = string(*v.AMFName)
			}
			if v.RelativeAMFCapacity != nil {
				capacity = fmt.Sprint(*v.RelativeAMFCapacity)
			}
			if v.ServedGUAMIList != nil {
				guamis = fmt.Sprint(len(*v.ServedGUAMIList))
			}
			if v.PLMNSupportList != nil {
				var values []string
				for _, item := range *v.PLMNSupportList {
					values = append(values, fmt.Sprintf("{plmn_bcd=%x supported_slices=%d}", []byte(item.PLMNIdentity), len(item.SliceSupportList)))
				}
				plmns = "[" + strings.Join(values, ",") + "]"
			}
		}
		log.Infof("NGSetupResponse RX from=AMF to=CU-CP stream=%d amf_name=%q relative_capacity=%s served_guamis=%s plmn_support=%s ie_count=%d next=setup-state-machine", stream, name, capacity, guamis, plmns, len(response.ProtocolIEs))
	case PresentUnsuccessfulOutcome:
		var failure ngapgen.NGSetupFailure
		if err := failure.UnmarshalAPER(pdu.Body); err != nil {
			log.Warnf("NGSetupFailure RX from=AMF to=CU-CP stream=%d body_bytes=%d summary_decode_error=%v", stream, len(pdu.Body), err)
			return
		}
		cause, wait := "absent", "absent"
		for _, ie := range failure.ProtocolIEs {
			if ie.Value.Cause != nil {
				cause = setupCause(ie.Value.Cause)
			}
			if ie.Value.TimeToWait != nil {
				wait = ie.Value.TimeToWait.String()
			}
		}
		log.Warnf("NGSetupFailure RX from=AMF to=CU-CP stream=%d cause=%s peer_time_to_wait=%s ie_count=%d impact=NG-service-unavailable next=setup-state-machine", stream, cause, wait, len(failure.ProtocolIEs))
	}
}
