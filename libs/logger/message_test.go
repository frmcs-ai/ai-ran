// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package logger

import (
	"testing"
	"time"
)

func TestMessageContextValidationAndRingIsolation(t *testing.T) {
	detail := &MessageContext{Interface: "NG-C", From: "CU-CP", To: "AMF", Procedure: "NGSetup", Outcome: "initiating-message", Stage: "queued", Bytes: 56, Stream: 0, LocalEndpoint: "192.0.2.1:38412"}
	if err := detail.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []string{"\x00", "a\nb", "a\tb", " a", "a "} {
		bad := *detail
		bad.RemoteEndpoint = endpoint
		if bad.Validate() == nil {
			t.Fatalf("accepted control/whitespace endpoint %q", endpoint)
		}
	}
	ring, _ := NewRing(2)
	ring.append(Entry{MessageContext: detail})
	detail.From = "changed-input"
	first := ring.Tail(1, time.Time{})
	if first[0].MessageContext.From != "CU-CP" {
		t.Fatal("ring retained mutable input")
	}
	first[0].MessageContext.From = "changed-output"
	if ring.Tail(1, time.Time{})[0].MessageContext.From != "CU-CP" {
		t.Fatal("tail exposed retained state")
	}
}
