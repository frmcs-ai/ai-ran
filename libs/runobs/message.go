// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package runobs

import (
	"encoding/json"
	"sort"
	"strings"
)

// ProtocolMessage names an observed decoder field/tree node, not a procedure
// inferred from a port, stream label, direction, procedure code or radio spec.
type ProtocolMessage struct {
	Protocol string `json:"protocol"`
	Name     string `json:"name"`
	Field    string `json:"field"`
}

// DescribePacket is shared by source normalization and SMO evidence admission.
// It only describes the existing decoded tree; it does not dissect bytes, change
// packet identities/status, or establish protocol conformance. SMO always applies
// it before hashing its immutable snapshot so Messages and MSC use one label.
func DescribePacket(packet *Packet) {
	packet.Messages = []ProtocolMessage{}
	packet.TransportMessages = []ProtocolMessage{}
	var layers map[string]any
	if json.Unmarshal(packet.Layers, &layers) != nil || layers == nil {
		packet.Summary = "Message type unavailable (decoded tree missing)"
		return
	}
	// Use the tree as the authority, not a potentially inconsistent summary or
	// flattened-field cache supplied by a capture owner.
	fields := map[string][]string{}
	flattenFields(layers, fields)
	if packet.Fields == nil {
		packet.Fields = fields
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	named := map[string]bool{}
	for _, key := range keys {
		if strings.HasSuffix(key, ".message_name") {
			protocol, _, _ := strings.Cut(key, ".")
			for _, name := range fields[key] {
				if strings.TrimSpace(name) != "" {
					packet.Messages = append(packet.Messages, ProtocolMessage{protocol, name, key})
					named[protocol] = true
				}
			}
		}
	}
	var walk func(any, string)
	walk = func(value any, parent string) {
		switch object := value.(type) {
		case []any:
			for _, child := range object {
				walk(child, parent)
			}
		case map[string]any:
			ordered := make([]string, 0, len(object))
			for key := range object {
				ordered = append(ordered, key)
			}
			sort.Strings(ordered)
			for _, key := range ordered {
				child := object[key]
				protocol, _, _ := strings.Cut(key, ".")
				outcome := strings.HasSuffix(key, ".initiatingMessage_element") || strings.HasSuffix(key, ".successfulOutcome_element") || strings.HasSuffix(key, ".unsuccessfulOutcome_element")
				if outcome {
					// Only an outcome envelope's immediate value contains the message type.
					// IE value_element nodes can hold structures and must not become messages.
					eachObject(child, func(envelope map[string]any) {
						eachObject(envelope[protocol+".value_element"], func(v map[string]any) { appendMessageElements(packet, v, protocol, named) })
					})
				}
				if (protocol == "nr-rrc" || protocol == "rrc") && strings.HasSuffix(parent, ".message_tree") {
					if strings.HasSuffix(key, "_tree") {
						eachObject(child, func(v map[string]any) { appendMessageElements(packet, v, protocol, named) })
					}
				}
				// Wireshark's JSON SCTP tree labels carry its decoded chunk names. Use
				// those names verbatim; do not maintain a second numeric chunk registry.
				if parent == "sctp" || strings.HasPrefix(parent, "sctp.") {
					if i := strings.Index(key, " chunk"); i > 0 {
						eachObject(child, func(v map[string]any) {
							if _, ok := v["sctp.chunk_type"]; ok {
								packet.TransportMessages = append(packet.TransportMessages, ProtocolMessage{"sctp", key[:i], "sctp.chunk_type"})
							}
						})
					}
				}
				if !strings.HasSuffix(key, "_raw") {
					walk(child, key)
				}
			}
		}
	}
	walk(layers, "")
	// Numeric type IDs are useful evidence, but never invent a request/response
	// name from them. Named messages above take precedence within that protocol.
	for _, key := range keys {
		protocol, field, _ := strings.Cut(key, ".")
		lower := strings.ToLower(field)
		if named[protocol] {
			continue
		}
		if strings.HasSuffix(lower, "message_id") || strings.HasSuffix(lower, "message_type") || lower == "msgtype" || lower == "msg_type" || key == "gtp.message" {
			for _, id := range fields[key] {
				packet.Messages = append(packet.Messages, ProtocolMessage{protocol, field + "=" + id + " (type name unavailable)", key})
			}
		}
	}
	labels := []string{}
	for _, message := range packet.Messages {
		labels = append(labels, protocolLabel(message.Protocol)+" · "+message.Name)
	}
	if len(labels) == 0 {
		// Column text, when explicitly supplied by a decoder, is evidence too. It is
		// not normally included by tshark 4.2's complete-tree JSON export.
		for _, key := range []string{"_ws.col.info", "_ws.col.Info"} {
			if info := single(fields[key]); info != "" {
				labels = append(labels, info)
				break
			}
		}
	}
	if len(labels) == 0 {
		for _, message := range packet.TransportMessages {
			labels = append(labels, protocolLabel(message.Protocol)+" · "+message.Name)
		}
		for _, protocol := range packet.Protocols {
			if protocol == "data" {
				labels = append(labels, "Payload message type unavailable")
				break
			}
		}
	}
	if len(labels) == 0 {
		codes := []string{}
		for _, key := range keys {
			if strings.HasSuffix(strings.ToLower(key), ".procedurecode") {
				codes = append(codes, key+"="+strings.Join(fields[key], ","))
			}
		}
		packet.Summary = "Message type unavailable"
		if len(codes) > 0 {
			packet.Summary += " (" + strings.Join(codes, "; ") + ")"
		}
	} else {
		packet.Summary = strings.Join(labels, " | ")
	}
}

func eachObject(value any, visit func(map[string]any)) {
	switch v := value.(type) {
	case map[string]any:
		visit(v)
	case []any:
		for _, child := range v {
			eachObject(child, visit)
		}
	}
}

func appendMessageElements(packet *Packet, value map[string]any, protocol string, named map[string]bool) {
	keys := []string{}
	for key := range value {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if !strings.HasPrefix(key, protocol+".") || !strings.HasSuffix(key, "_element") {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(key, protocol+"."), "_element")
		count := 1
		if repeated, ok := value[key].([]any); ok {
			count = len(repeated)
		}
		for i := 0; i < count; i++ {
			packet.Messages = append(packet.Messages, ProtocolMessage{protocol, name, key})
		}
		named[protocol] = true
	}
}

func protocolLabel(protocol string) string {
	switch protocol {
	case "oai_l1_p5":
		return "nFAPI P5"
	case "oai_l1_p7":
		return "nFAPI P7"
	case "nr-rrc":
		return "NR RRC"
	}
	return strings.ToUpper(protocol)
}
