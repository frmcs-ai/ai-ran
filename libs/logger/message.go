// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package logger

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

const AttrMessageContext = "message_context"

// MessageContext describes one observed protocol boundary, not connection
// health. Keeping it separate from Association prevents a queued PDU or an
// unsuccessful procedure from changing the GUI's association topology state.
// No raw payload or unbounded map of decoded IEs is accepted here.
type MessageContext struct {
	Interface      string `json:"interface"`
	From           string `json:"from"`
	To             string `json:"to"`
	LocalEndpoint  string `json:"local_endpoint,omitempty"`
	RemoteEndpoint string `json:"remote_endpoint,omitempty"`
	AssociationID  string `json:"association_id,omitempty"`
	Procedure      string `json:"procedure"`
	ProcedureCode  int64  `json:"procedure_code"`
	Outcome        string `json:"outcome"`
	Stage          string `json:"stage"`
	Stream         uint16 `json:"stream"`
	Bytes          int    `json:"bytes"`
}

func (m MessageContext) Validate() error {
	for _, v := range []string{m.Interface, m.From, m.To, m.Procedure, m.Outcome, m.Stage} {
		if !contextIdentifierPattern.MatchString(v) {
			return errors.New("message context requires bounded identifiers")
		}
	}
	if m.AssociationID != "" && !contextIdentifierPattern.MatchString(m.AssociationID) {
		return errors.New("message context association identifier is invalid")
	}
	for _, v := range []string{m.LocalEndpoint, m.RemoteEndpoint} {
		if len(v) > 255 || strings.TrimSpace(v) != v || strings.IndexFunc(v, unicode.IsControl) >= 0 {
			return errors.New("message context endpoint is invalid")
		}
	}
	if m.Bytes < 0 || m.ProcedureCode < 0 {
		return errors.New("message context byte count and procedure code must be non-negative")
	}
	return nil
}

// Clone separates retained history from callers mutating a returned snapshot.
func (m *MessageContext) Clone() *MessageContext {
	if m == nil {
		return nil
	}
	copy := *m
	return &copy
}

func (m MessageContext) String() string {
	return fmt.Sprintf("%s %s from=%s to=%s interface=%s local=%q remote=%q association_id=%q procedure_code=%d outcome=%s stream=%d wire_bytes=%d",
		m.Procedure, m.Stage, m.From, m.To, m.Interface, m.LocalEndpoint, m.RemoteEndpoint, m.AssociationID, m.ProcedureCode, m.Outcome, m.Stream, m.Bytes)
}
