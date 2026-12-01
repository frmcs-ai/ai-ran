// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package runobs

import (
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"
)

const TraceSchemaVersion = "mmt.protocol-trace/v1"

// Packet is a capture observation, never a claim of remote receipt, protocol
// acceptance or conformance. Multiple PDUs in one frame remain in Layers.
type Packet struct {
	Messages          []ProtocolMessage   `json:"messages"`
	TransportMessages []ProtocolMessage   `json:"transport_messages"`
	ID                string              `json:"id"`
	Frame             string              `json:"frame"`
	Epoch             string              `json:"epoch"`
	Source            string              `json:"source"`
	Destination       string              `json:"destination"`
	Protocols         []string            `json:"protocols"`
	Summary           string              `json:"summary"`
	Bytes             string              `json:"bytes"`
	Evidence          string              `json:"evidence"`
	DecodeStatus      string              `json:"decode_status"`
	Identities        map[string][]string `json:"identities"`
	Fields            map[string][]string `json:"fields"`
	Layers            json.RawMessage     `json:"layers"`
	RawHex            string              `json:"raw_hex"`
}

type TraceResult struct {
	SchemaVersion     string            `json:"schema_version"`
	RunID             string            `json:"run_id"`
	GNBID             string            `json:"gnb_id"`
	Stream            string            `json:"stream"`
	Capture           string            `json:"capture"`
	CaptureBytes      int64             `json:"capture_bytes"`
	CaptureGrowing    bool              `json:"capture_growing"`
	ConfigSHA256      string            `json:"config_sha256"`
	PacketLimit       int               `json:"packet_limit"`
	Window            string            `json:"window"`
	Packets           []Packet          `json:"packets"`
	DecoderValidation DecoderValidation `json:"decoder_validation"`
	DeclaredCoverage  string            `json:"declared_coverage"`
}

// Decode tshark JSON without dropping duplicate field values. -x supplies raw
// bytes; --no-duplicate-keys preserves repeated IEs as arrays. Field identifiers
// are dissector API names, not radio policy or spec-compliance assertions.
func normalizePackets(raw json.RawMessage, run, stream, capture string) ([]Packet, error) {
	var input []struct {
		Source struct {
			Layers json.RawMessage `json:"layers"`
		} `json:"_source"`
	}
	if err := json.Unmarshal(raw, &input); err != nil {
		return nil, fmt.Errorf("packet JSON: %w", err)
	}
	result := make([]Packet, 0, len(input))
	for _, item := range input {
		var layers map[string]any
		if err := json.Unmarshal(item.Source.Layers, &layers); err != nil || layers == nil {
			return nil, fmt.Errorf("missing packet layers")
		}
		fields := map[string][]string{}
		flattenFields(layers, fields)
		frame := single(fields["frame.number"])
		if n, err := strconv.ParseUint(frame, 10, 64); err != nil || n == 0 {
			return nil, fmt.Errorf("invalid frame number")
		}
		protocols := strings.Split(single(fields["frame.protocols"]), ":")
		if len(protocols) == 1 && protocols[0] == "" {
			protocols = []string{}
		}
		packet := Packet{ID: run + "/" + stream + "/" + capture + "#" + frame, Frame: frame,
			Epoch: epochSeconds(single(fields["frame.time_epoch"])), Bytes: single(fields["frame.len"]),
			Source: packetEndpoint(fields, "src"), Destination: packetEndpoint(fields, "dst"),
			Protocols: protocols, Fields: fields, Layers: item.Source.Layers,
			Identities: map[string][]string{}, Evidence: "captured", DecodeStatus: "decoded"}
		for field, values := range fields {
			lower := strings.ToLower(field)
			if strings.Contains(lower, "rnti") || strings.Contains(lower, "ue_ngap_id") || strings.Contains(lower, "ue_f1ap_id") || strings.Contains(lower, "ue_e1ap_id") || strings.Contains(lower, "srbid") || strings.Contains(lower, "drbid") || strings.Contains(lower, "pdu_session_id") {
				packet.Identities[field] = values
			}
		}
		if len(protocols) == 0 || protocols[len(protocols)-1] == "data" {
			packet.DecodeStatus = "undissected"
		}
		if len(fields["_ws.expert.message"]) > 0 {
			packet.DecodeStatus = "expert-information"
		}
		if _, exists := layers["_ws.malformed"]; exists {
			packet.DecodeStatus = "malformed"
		}
		for field := range fields {
			if strings.HasSuffix(field, ".coverage") && strings.HasPrefix(field, "oai_l1_") && packet.DecodeStatus == "decoded" {
				packet.DecodeStatus = "header-only"
			}
			if strings.HasSuffix(field, ".malformed") && strings.HasPrefix(field, "oai_l1_") {
				packet.DecodeStatus = "malformed"
			}
		}
		if rawFrame, ok := layers["frame_raw"].([]any); ok && len(rawFrame) > 0 {
			packet.RawHex, _ = rawFrame[0].(string)
		}
		DescribePacket(&packet)
		result = append(result, packet)
	}
	return result, nil
}

// tshark 4.2 emits decimal epoch fields; 4.6 JSON can emit RFC3339 values for
// absolute-time fields. Preserve raw fields, normalize only the timeline key.
func epochSeconds(value string) string {
	if parsed, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return fmt.Sprintf("%d.%09d", parsed.Unix(), parsed.Nanosecond())
	}
	return value
}

func single(values []string) string {
	if len(values) == 1 {
		return values[0]
	}
	return ""
}
func flattenFields(value any, fields map[string][]string) {
	switch v := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if strings.HasSuffix(k, "_raw") {
				continue
			}
			switch child := v[k].(type) {
			case string:
				fields[k] = append(fields[k], child)
			case []any:
				for _, entry := range child {
					if s, ok := entry.(string); ok {
						fields[k] = append(fields[k], s)
					} else {
						flattenFields(entry, fields)
					}
				}
			default:
				flattenFields(child, fields)
			}
		}
	}
}
func packetEndpoint(fields map[string][]string, side string) string {
	ip := single(fields["ip."+side])
	if ip == "" {
		ip = single(fields["ipv6."+side])
	}
	if ip == "" {
		return ""
	} // Ambiguous tunneled endpoints must not be invented.
	for _, transport := range []string{"sctp", "udp", "tcp"} {
		if port := single(fields[transport+"."+side+"port"]); port != "" {
			return net.JoinHostPort(ip, port)
		}
	}
	return ip
}
