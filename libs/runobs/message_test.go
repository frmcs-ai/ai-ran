// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package runobs

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestMessageDescriptionsUseDecodedTypesNotPortOrProcedureGuesses(t *testing.T) {
	cases := []struct {
		name, tree string
		protocols  []string
		want       string
		count      int
	}{
		{"P5", `{"oai_l1_p5":{"oai_l1_p5.message_name":"STOP.indication","oai_l1_p5.message_id":"0x0006"}}`, []string{"ip", "sctp", "oai_l1_p5"}, "nFAPI P5 · STOP.indication", 1},
		{"P7", `{"oai_l1_p7":{"oai_l1_p7.message_name":"SLOT.indication","oai_l1_p7.message_id":"0x0082"}}`, []string{"udp", "oai_l1_p7"}, "nFAPI P7 · SLOT.indication", 1},
		{"Heartbeat", `{"sctp":{"HEARTBEAT chunk (Information: 56 bytes)":{"sctp.chunk_type":"4"}}}`, []string{"ip", "sctp"}, "SCTP · HEARTBEAT", 0},
		{"Heartbeat ack", `{"sctp":{"HEARTBEAT_ACK chunk (Information: 56 bytes)":{"sctp.chunk_type":"5"}}}`, []string{"ip", "sctp"}, "SCTP · HEARTBEAT_ACK", 0},
		{"Unknown DATA", `{"sctp":{"DATA chunk (ordered)":{"sctp.chunk_type":"0"}}}`, []string{"ip", "sctp", "data"}, "SCTP · DATA | Payload message type unavailable", 0},
		{"Procedure alone", `{"ngap":{"ngap.procedureCode":"21"}}`, []string{"sctp", "ngap"}, "Message type unavailable (ngap.procedureCode=21)", 0},
		{"NGAP", `{"ngap":{"ngap.initiatingMessage_element":{"ngap.procedureCode":"21","ngap.value_element":{"ngap.NGSetupRequest_element":{"ngap.value_element":{"ngap.SomeIE_element":{}}}}}}}`, []string{"ngap"}, "NGAP · NGSetupRequest", 1},
		{"F1AP", `{"f1ap":{"f1ap.successfulOutcome_element":{"f1ap.value_element":{"f1ap.F1SetupResponse_element":{}}}}}`, []string{"f1ap"}, "F1AP · F1SetupResponse", 1},
		{"E1AP", `{"e1ap":{"e1ap.initiatingMessage_element":{"e1ap.value_element":{"e1ap.ErrorIndication_element":{}}}}}`, []string{"e1ap"}, "E1AP · ErrorIndication", 1},
		{"E2AP", `{"e2ap":{"e2ap.unsuccessfulOutcome_element":{"e2ap.value_element":{"e2ap.E2setupFailure_element":{}}}}}`, []string{"e2ap"}, "E2AP · E2setupFailure", 1},
		{"RRC", `{"nr-rrc":{"nr-rrc.UL_CCCH_Message_tree":{"nr-rrc.message_tree":{"nr-rrc.c1_tree":{"nr-rrc.rrcSetupRequest_element":{"nr-rrc.criticalExtensions_tree":{}}}}}}}`, []string{"f1ap", "nr-rrc"}, "NR RRC · rrcSetupRequest", 1},
		{"NAS numeric type", `{"nas-5gs":{"nas-5gs.mm.message_type":"0x41"}}`, []string{"nas-5gs"}, "NAS-5GS · mm.message_type=0x41 (type name unavailable)", 1},
		{"GTP numeric type", `{"gtp":{"gtp.message":"255"}}`, []string{"gtp"}, "GTP · message=255 (type name unavailable)", 1},
		{"Not an RRC message", `{"nr-rrc":{"nr-rrc.someIE_tree":{"nr-rrc.c1_tree":{"nr-rrc.notAMessage_element":{}}}}}`, []string{"nr-rrc"}, "Message type unavailable", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := Packet{Layers: json.RawMessage(tc.tree), Protocols: tc.protocols, Summary: "invented", DecodeStatus: "malformed", Source: "127.0.0.1:50001"}
			DescribePacket(&p)
			if p.Summary != tc.want || len(p.Messages) != tc.count || p.DecodeStatus != "malformed" {
				t.Fatalf("got %+v", p)
			}
			previous := p
			DescribePacket(&p)
			if !reflect.DeepEqual(previous, p) {
				t.Fatal("normalization not idempotent")
			}
		})
	}
}

func TestMessageDescriptionsPreserveBundledMessagesAndRawEvidence(t *testing.T) {
	raw := json.RawMessage(`{"oai_l1_p5":[{"oai_l1_p5.message_name":"CONFIG.request"},{"oai_l1_p5.message_name":"CONFIG.request"}],"sctp":{"SACK chunk (ack)":{"sctp.chunk_type":"3"}}}`)
	p := Packet{ID: "frame1", Layers: raw, Protocols: []string{"sctp", "oai_l1_p5"}, Fields: map[string][]string{"oai_l1_p5.message_name": {"forged"}}}
	DescribePacket(&p)
	if len(p.Messages) != 2 || len(p.TransportMessages) != 1 || strings.Contains(p.Summary, "forged") || string(p.Layers) != string(raw) || p.ID != "frame1" {
		t.Fatalf("evidence changed: %+v", p)
	}
}
