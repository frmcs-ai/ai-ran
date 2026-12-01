// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package tracectx threads a stable correlation ID across protocol
// layers in the mmt-studio-gnb stack. The motivation: F1AP carries a
// per-association TransactionID, E2AP carries its own, NGAP / XnAP /
// A1 / O1 each carry theirs — none cross-references the others.
// Without a shared trace ID, walking a UE attach from RRC Setup
// (over RRC ↔ F1AP ↔ NGAP) is a manual log-grep exercise.
//
// This package provides:
//
//   - A 16-octet randomly-generated TraceID, hex-encoded for transport.
//   - A 8-octet SpanID for child spans within one trace.
//   - context.Context helpers so subsystems can read/write the trace
//     without taking a hard dependency on this package.
//   - An HTTP traceparent codec for REST surfaces.
//
// TraceID propagation rules:
//
//  1. The first PDU in a flow (e.g. RRC Setup Request decoded by the
//     DU) generates a fresh TraceID.
//  2. Every onward PDU on that flow (e.g. F1AP InitialULRRC → NGAP
//     InitialUEMessage at the CU) carries the same TraceID.
//  3. Each component logs the TraceID alongside its own local IDs so
//     a Loki/ELK query `trace_id="..."` returns the full call tree.
//  4. HTTP callers may emit the TraceID through the external traceparent
//     interoperability contract. This is not a 3GPP/O-RAN compliance claim;
//     no W3C normative source is checked into the local specs directory.
package tracectx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// TraceID is a 16-octet identifier stored as hex so it round-trips through
// HTTP and JSON without re-encoding.
type TraceID string

// SpanID is an 8-octet identifier stored as hex.
type SpanID string

// NewTraceID returns a freshly-randomized TraceID. Crypto/rand is
// used for collision resistance across distributed components.
func NewTraceID() (TraceID, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate trace ID: %w", err)
	}
	if allZero(b[:]) {
		return "", errors.New("generate trace ID: random source returned the reserved all-zero value")
	}
	return TraceID(hex.EncodeToString(b[:])), nil
}

// NewSpanID returns a freshly-randomized SpanID.
func NewSpanID() (SpanID, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate span ID: %w", err)
	}
	if allZero(b[:]) {
		return "", errors.New("generate span ID: random source returned the reserved all-zero value")
	}
	return SpanID(hex.EncodeToString(b[:])), nil
}

func allZero(value []byte) bool {
	for _, octet := range value {
		if octet != 0 {
			return false
		}
	}
	return true
}

type ctxKey int

const (
	keyTraceID ctxKey = iota
	keySpanID
)

// WithTraceID returns a child context carrying the given trace.
func WithTraceID(ctx context.Context, id TraceID) context.Context {
	return context.WithValue(ctx, keyTraceID, id)
}

// WithSpanID returns a child context carrying the given span.
func WithSpanID(ctx context.Context, id SpanID) context.Context {
	return context.WithValue(ctx, keySpanID, id)
}

// TraceFrom extracts the trace from ctx and returns an empty value when absent.
func TraceFrom(ctx context.Context) TraceID {
	if v, ok := ctx.Value(keyTraceID).(TraceID); ok && v != "" {
		return v
	}
	return ""
}

// SpanFrom extracts the span from ctx (zero value when absent).
func SpanFrom(ctx context.Context) SpanID {
	if v, ok := ctx.Value(keySpanID).(SpanID); ok {
		return v
	}
	return ""
}

// Start returns a child context with a fresh span ID; the trace ID
// is inherited if present, or generated otherwise. Used at every
// per-PDU entry point.
func Start(ctx context.Context) (context.Context, error) {
	tid := TraceFrom(ctx)
	if tid == "" {
		var err error
		tid, err = NewTraceID()
		if err != nil {
			return nil, err
		}
		ctx = WithTraceID(ctx, tid)
	} else if !validHexID(string(tid), 16) {
		return nil, errors.New("start trace context: inherited trace ID is invalid")
	}
	sid, err := NewSpanID()
	if err != nil {
		return nil, err
	}
	return WithSpanID(ctx, sid), nil
}

// ───── HTTP traceparent interoperability ──────────────────────────

const headerTraceparent = "traceparent"

// TraceFlags is supplied explicitly by the caller. TraceFlagsSampled is an
// external traceparent wire bit, not deployment policy or a local-spec claim.
type TraceFlags byte

const TraceFlagsSampled TraceFlags = 0x01

// InjectHTTP writes the external traceparent interoperability header. The
// caller explicitly owns sampling flags. Missing trace/span identity and
// entropy failure are returned rather than silently omitting correlation.
func InjectHTTP(ctx context.Context, h http.Header, flags TraceFlags) error {
	tid := TraceFrom(ctx)
	if !validHexID(string(tid), 16) {
		return errors.New("inject traceparent: context has no valid trace ID")
	}
	sid := SpanFrom(ctx)
	if sid == "" {
		var err error
		sid, err = NewSpanID()
		if err != nil {
			return err
		}
	} else if !validHexID(string(sid), 8) {
		return errors.New("inject traceparent: context has no valid span ID")
	}
	if h == nil {
		return errors.New("inject traceparent: target header map is nil")
	}
	h.Set(headerTraceparent, fmt.Sprintf("00-%s-%s-%02x", tid, sid, byte(flags)))
	return nil
}

// ExtractHTTP parses the external traceparent interoperability header. It
// returns the input context unchanged when the header is absent or invalid.
func ExtractHTTP(ctx context.Context, h http.Header) context.Context {
	v := h.Get(headerTraceparent)
	if v == "" {
		return ctx
	}
	parts := strings.Split(v, "-")
	if len(parts) != 4 {
		return ctx
	}
	if parts[0] != "00" || !validHexID(parts[1], 16) || !validHexID(parts[2], 8) || !validHex(parts[3], 1) {
		return ctx
	}
	ctx = WithTraceID(ctx, TraceID(parts[1]))
	ctx = WithSpanID(ctx, SpanID(parts[2]))
	return ctx
}

func validHexID(value string, octets int) bool {
	decoded, ok := decodeHex(value, octets)
	return ok && !allZero(decoded)
}

func validHex(value string, octets int) bool {
	_, ok := decodeHex(value, octets)
	return ok
}

func decodeHex(value string, octets int) ([]byte, bool) {
	if len(value) != 2*octets {
		return nil, false
	}
	decoded, err := hex.DecodeString(value)
	return decoded, err == nil
}

// ───── slog-style attrs ──────────────────────────────────────────

// LogAttrs returns the standard logger key/value pairs (trace_id,
// span_id) to attach to every record emitted from ctx. Callers use:
//
//	log.With(tracectx.LogAttrs(ctx)...).Infof(...)
func LogAttrs(ctx context.Context) []any {
	tid := TraceFrom(ctx)
	sid := SpanFrom(ctx)
	out := make([]any, 0, 4)
	if tid != "" {
		out = append(out, "trace_id", string(tid))
	}
	if sid != "" {
		out = append(out, "span_id", string(sid))
	}
	return out
}
