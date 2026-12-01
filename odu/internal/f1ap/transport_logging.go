// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"github.com/mmt/mmt-studio-gnb/internal/protocolmeta"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

// sendLogged preserves transport behavior and distinguishes queue acceptance
// from a peer response. Actual socket writes are logged by internal/sctp.
func (m *Manager) sendLogged(stream uint16, payload []byte) error {
	err := m.sctp.Send(stream, payload)
	m.tracePDU("queued", stream, payload, err)
	return err
}

func (m *Manager) tracePDU(stage string, stream uint16, payload []byte, sendErr error) {
	log := logpkg.Module(m.log, "f1ap.transport")
	if sendErr == nil && !protocolmeta.TraceEnabled(log) {
		return
	}
	endpoints := m.sctp.Endpoints()
	from, to := "DU", "CU-CP"
	if stage == "received" {
		from, to = to, from
	}
	if sendErr != nil {
		stage = "queue-rejected"
	}
	pdu, decodeErr := DecodePDU(payload)
	if decodeErr != nil {
		log.Warnf("f1ap envelope summary unavailable: from=%s to=%s stage=%s %s association_id=%s stream=%d wire_bytes=%d decode_error=%v send_error=%v", from, to, stage, endpoints, "", stream, len(payload), decodeErr, sendErr)
		return
	}
	detail := logpkg.MessageContext{
		Interface: "f1-c", From: from, To: to,
		LocalEndpoint: endpoints.Local, RemoteEndpoint: endpoints.Remote, AssociationID: "",
		Procedure: protocolmeta.Procedure("f1ap", pdu.ProcedureCode), ProcedureCode: pdu.ProcedureCode,
		Outcome: protocolmeta.Outcome(pdu.Present), Stage: stage, Stream: stream, Bytes: len(payload),
	}
	protocolmeta.Trace(log, detail, sendErr)
}
