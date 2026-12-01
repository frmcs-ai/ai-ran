// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

import (
	"fmt"
	"github.com/mmt/mmt-studio-gnb/internal/protocolmeta"
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

func (m *Manager) tracePDU(stage string, assoc sctp.AssocID, stream uint16, payload []byte, sendErr error) {
	log := logpkg.Module(m.log, "e1ap.transport")
	if sendErr == nil && !protocolmeta.TraceEnabled(log) {
		return
	}
	endpoints := m.sctp.Endpoints()
	from, to, association := "CU-UP", "CU-CP", ""
	if m.cfg.Role == RoleCUCP {
		endpoints = m.srv.Endpoints(assoc)
		from, to, association = "CU-CP", "CU-UP", fmt.Sprint(assoc)
	}
	if stage == "received" {
		from, to = to, from
	}
	if sendErr != nil {
		stage = "queue-rejected"
	}
	pdu, err := DecodePDU(payload)
	if err != nil {
		log.Warnf("E1 envelope summary unavailable from=%s to=%s %s association_id=%s stage=%s stream=%d wire_bytes=%d decode_error=%v send_error=%v", from, to, endpoints, association, stage, stream, len(payload), err, sendErr)
		return
	}
	protocolmeta.Trace(log, logpkg.MessageContext{
		Interface: "e1", From: from, To: to, LocalEndpoint: endpoints.Local, RemoteEndpoint: endpoints.Remote, AssociationID: association,
		Procedure: protocolmeta.Procedure("e1ap", pdu.ProcedureCode), ProcedureCode: pdu.ProcedureCode,
		Outcome: protocolmeta.Outcome(pdu.Present), Stage: stage, Stream: stream, Bytes: len(payload),
	}, sendErr)
}
