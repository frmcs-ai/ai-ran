// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package tracectx

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestNewTraceIDLength(t *testing.T) {
	id, err := NewTraceID()
	if err != nil {
		t.Fatal(err)
	}
	if len(id) != 32 {
		t.Errorf("TraceID length = %d, want 32 (hex of 16 bytes)", len(id))
	}
}

func TestStartGeneratesTraceWhenAbsent(t *testing.T) {
	ctx, err := Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	tid := TraceFrom(ctx)
	if tid == "" {
		t.Fatalf("expected trace ID generated")
	}
	sid := SpanFrom(ctx)
	if sid == "" {
		t.Fatalf("expected span ID generated")
	}
}

func TestStartPreservesExistingTrace(t *testing.T) {
	parent := WithTraceID(context.Background(), TraceID("aaaabbbbccccddddeeeeffff00001111"))
	child, err := Start(parent)
	if err != nil {
		t.Fatal(err)
	}
	if got := TraceFrom(child); got != "aaaabbbbccccddddeeeeffff00001111" {
		t.Errorf("trace not preserved: %s", got)
	}
	if SpanFrom(child) == SpanFrom(parent) {
		t.Errorf("span should be fresh on Start")
	}
}

func TestHTTPRoundTrip(t *testing.T) {
	ctx, err := Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	originalTrace := TraceFrom(ctx)
	originalSpan := SpanFrom(ctx)

	r, _ := http.NewRequest("GET", "/x", nil)
	if err := InjectHTTP(ctx, r.Header, TraceFlagsSampled); err != nil {
		t.Fatal(err)
	}
	tp := r.Header.Get("traceparent")
	if !strings.HasPrefix(tp, "00-") {
		t.Errorf("traceparent header malformed: %s", tp)
	}

	// Receive side.
	rxCtx := ExtractHTTP(context.Background(), r.Header)
	if TraceFrom(rxCtx) != originalTrace {
		t.Errorf("trace did not propagate: %s != %s", TraceFrom(rxCtx), originalTrace)
	}
	if SpanFrom(rxCtx) != originalSpan {
		t.Errorf("span did not propagate: %s != %s", SpanFrom(rxCtx), originalSpan)
	}
}

func TestExtractHTTPMissing(t *testing.T) {
	r, _ := http.NewRequest("GET", "/x", nil)
	out := ExtractHTTP(context.Background(), r.Header)
	if TraceFrom(out) != "" {
		t.Errorf("expected no trace when header absent")
	}
}

func TestExtractHTTPMalformed(t *testing.T) {
	r, _ := http.NewRequest("GET", "/x", nil)
	r.Header.Set("traceparent", "garbage")
	out := ExtractHTTP(context.Background(), r.Header)
	if TraceFrom(out) != "" {
		t.Errorf("expected malformed traceparent to be ignored")
	}
}

func TestLogAttrs(t *testing.T) {
	ctx, err := Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	attrs := LogAttrs(ctx)
	if len(attrs) != 4 {
		t.Errorf("expected 4 attrs (trace_id, value, span_id, value): got %d", len(attrs))
	}
}
