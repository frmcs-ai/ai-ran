// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package logger

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Stable attribute names shared by the structured sinks, observability
// contract, and GUI filters. These names describe runtime evidence; they are
// not configuration fallbacks.
const (
	AttrRunID          = "run_id"
	AttrGNBID          = "gnb_id"
	AttrCellID         = "cell_id"
	AttrUEID           = "ue_id"
	AttrRNTI           = "rnti"
	AttrCUUEF1APID     = "cu_ue_f1ap_id"
	AttrDUUEF1APID     = "du_ue_f1ap_id"
	AttrRANUENGAPID    = "ran_ue_ngap_id"
	AttrPDUSessionID   = "pdu_session_id"
	AttrSRBID          = "srb_id"
	AttrDRBID          = "drb_id"
	AttrCorrelationID  = "correlation_id"
	AttrLayer          = "layer"
	AttrEvent          = "event"
	AttrInterface      = "interface"
	AttrState          = "state"
	AttrTransport      = "transport"
	AttrProcedure      = "procedure"
	AttrLocalEndpoint  = "local_endpoint"
	AttrRemoteEndpoint = "remote_endpoint"
	AttrAssociationID  = "association_id"
	AttrPeerNode       = "peer_node"
	AttrPPID           = "ppid"
	AttrStreams        = "streams"
	// AttrSFN / AttrSlot carry a record's radio time explicitly; the DU ring
	// otherwise stamps its MAC clock (Ring.SetRadioClock).
	AttrSFN  = "sfn"
	AttrSlot = "slot"
)

var contextIdentifierPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)

// EventContext carries stable correlation fields for one log stream or event.
// UEID is an operator-safe alias, never an IMSI/SUPI or authentication value.
//
// RNTI is serialized as four-digit hexadecimal. TS 38.331 defines RNTI-Value
// as the radio identifier carried by RRC, while TS 38.473 defines both F1AP UE
// identifiers as INTEGER (0..4294967295). Numeric Go types enforce those
// widths before the values reach a log sink.
type EventContext struct {
	RunID         string
	GNBID         string
	CellID        string
	UEID          string
	RNTI          *uint16
	CUUEF1APID    *uint32
	DUUEF1APID    *uint32
	RANUENGAPID   *uint64
	PDUSessionID  *uint8
	SRBID         *uint8
	DRBID         *uint8
	CorrelationID string
}

// AssociationContext carries the operational evidence for one interface
// lifecycle transition. Interface, procedure, transport and state are kept
// separate from Message so the SMO can filter them without parsing prose.
// Endpoint values are runtime socket observations or explicit local
// configuration; callers must not manufacture a peer address when the active
// SCTP path is unknown.
type AssociationContext struct {
	Event          string
	Interface      string
	State          string
	Transport      string
	Procedure      string
	LocalEndpoint  string
	RemoteEndpoint string
	AssociationID  string
	PeerNode       string
	PPID           *uint32
	Streams        *uint16
}

// WithContext returns a child logger annotated with validated run and entity
// fields. Empty fields are omitted; invalid or secret-like free-form values
// are rejected instead of being normalized or truncated.
func WithContext(parent Logger, ctx EventContext) (Logger, error) {
	if parent == nil {
		return nil, errors.New("logger: context parent is required")
	}
	values := []struct {
		name  string
		value string
	}{
		{AttrRunID, ctx.RunID},
		{AttrGNBID, ctx.GNBID},
		{AttrCellID, ctx.CellID},
		{AttrUEID, ctx.UEID},
		{AttrCorrelationID, ctx.CorrelationID},
	}
	for _, value := range values {
		if value.value == "" {
			continue
		}
		if value.value != strings.TrimSpace(value.value) || !contextIdentifierPattern.MatchString(value.value) {
			return nil, fmt.Errorf("logger: %s must be a trimmed 1-128 character identifier", value.name)
		}
	}
	kv := make([]any, 0, 24)
	for _, value := range values {
		if value.value != "" {
			kv = append(kv, value.name, value.value)
		}
	}
	if ctx.RNTI != nil {
		kv = append(kv, AttrRNTI, fmt.Sprintf("0x%04x", *ctx.RNTI))
	}
	if ctx.CUUEF1APID != nil {
		kv = append(kv, AttrCUUEF1APID, strconv.FormatUint(uint64(*ctx.CUUEF1APID), 10))
	}
	if ctx.DUUEF1APID != nil {
		kv = append(kv, AttrDUUEF1APID, strconv.FormatUint(uint64(*ctx.DUUEF1APID), 10))
	}
	if ctx.RANUENGAPID != nil {
		kv = append(kv, AttrRANUENGAPID, strconv.FormatUint(*ctx.RANUENGAPID, 10))
	}
	if ctx.PDUSessionID != nil {
		kv = append(kv, AttrPDUSessionID, strconv.FormatUint(uint64(*ctx.PDUSessionID), 10))
	}
	if ctx.SRBID != nil {
		kv = append(kv, AttrSRBID, strconv.FormatUint(uint64(*ctx.SRBID), 10))
	}
	if ctx.DRBID != nil {
		kv = append(kv, AttrDRBID, strconv.FormatUint(uint64(*ctx.DRBID), 10))
	}
	if len(kv) == 0 {
		return nil, errors.New("logger: context contains no fields")
	}
	return parent.With(kv...), nil
}

// WithAssociation returns a child logger carrying validated association
// fields. Event, interface, state and transport are mandatory so an isolated
// record still explains what changed and on which protocol boundary.
func WithAssociation(parent Logger, ctx AssociationContext) (Logger, error) {
	if parent == nil {
		return nil, errors.New("logger: association parent is required")
	}
	required := []struct {
		name  string
		value string
	}{
		{AttrEvent, ctx.Event},
		{AttrInterface, ctx.Interface},
		{AttrState, ctx.State},
		{AttrTransport, ctx.Transport},
	}
	for _, field := range required {
		if !contextIdentifierPattern.MatchString(field.value) {
			return nil, fmt.Errorf("logger: association %s must be a 1-128 character identifier", field.name)
		}
	}
	optionalIDs := []struct {
		name  string
		value string
	}{
		{AttrProcedure, ctx.Procedure},
		{AttrAssociationID, ctx.AssociationID},
		{AttrPeerNode, ctx.PeerNode},
	}
	for _, field := range optionalIDs {
		if field.value != "" && !contextIdentifierPattern.MatchString(field.value) {
			return nil, fmt.Errorf("logger: association %s must be a 1-128 character identifier", field.name)
		}
	}
	for _, endpoint := range []struct {
		name  string
		value string
	}{{AttrLocalEndpoint, ctx.LocalEndpoint}, {AttrRemoteEndpoint, ctx.RemoteEndpoint}} {
		if endpoint.value == "" {
			continue
		}
		if endpoint.value != strings.TrimSpace(endpoint.value) || len(endpoint.value) > 255 || strings.ContainsAny(endpoint.value, "\r\n\t") {
			return nil, fmt.Errorf("logger: association %s must be a trimmed endpoint of at most 255 characters", endpoint.name)
		}
	}
	kv := []any{
		AttrEvent, ctx.Event,
		AttrInterface, ctx.Interface,
		AttrState, ctx.State,
		AttrTransport, ctx.Transport,
	}
	for _, field := range optionalIDs {
		if field.value != "" {
			kv = append(kv, field.name, field.value)
		}
	}
	if ctx.LocalEndpoint != "" {
		kv = append(kv, AttrLocalEndpoint, ctx.LocalEndpoint)
	}
	if ctx.RemoteEndpoint != "" {
		kv = append(kv, AttrRemoteEndpoint, ctx.RemoteEndpoint)
	}
	if ctx.PPID != nil {
		kv = append(kv, AttrPPID, strconv.FormatUint(uint64(*ctx.PPID), 10))
	}
	if ctx.Streams != nil {
		kv = append(kv, AttrStreams, strconv.FormatUint(uint64(*ctx.Streams), 10))
	}
	return parent.With(kv...), nil
}
