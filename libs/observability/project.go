// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package observability

import logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"

// FromLogger projects one shared logger-ring entry into the producer
// observability contract without parsing message text.
func FromLogger(entry logpkg.Entry) LogEntry {
	entity := &Entity{
		CellID: entry.CellID, UEID: entry.UEID, RNTI: entry.RNTI,
		CUUEF1APID: entry.CUUEF1APID, DUUEF1APID: entry.DUUEF1APID,
		RANUENGAPID: entry.RANUENGAPID, PDUSessionID: entry.PDUSessionID,
		SRBID: entry.SRBID, DRBID: entry.DRBID,
	}
	if *entity == (Entity{}) {
		entity = nil
	}
	association := &Association{
		Event: entry.Event, Interface: entry.Interface, State: entry.State,
		Transport: entry.Transport, Procedure: entry.Procedure,
		LocalEndpoint: entry.LocalEndpoint, RemoteEndpoint: entry.RemoteEndpoint,
		AssociationID: entry.AssociationID, PeerNode: entry.PeerNode,
		PPID: entry.PPID, Streams: entry.Streams,
	}
	if *association == (Association{}) {
		association = nil
	}
	return LogEntry{
		MessageContext: entry.MessageContext.Clone(),
		Sequence:       entry.Sequence, At: entry.At.UTC(), Level: entry.Level,
		Layer: entry.Layer, Module: entry.Module, RunID: entry.RunID, GNBID: entry.GNBID,
		CorrelationID: entry.CorrelationID, Entity: entity, Association: association,
		SFN: entry.SFN, Slot: entry.Slot, Message: entry.Message,
	}
}
