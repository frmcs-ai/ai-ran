// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package runobs

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
)

// DetailNode is one line of Wireshark's packet-details pane: the dissector's
// display text ("procedureCode: id-F1Setup (1)"), the byte range it covers in
// the frame, and its nested fields. It is tshark's PDML output (-T pdml)
// re-shaped as JSON, so the details read exactly as Wireshark shows them;
// the field abbreviation (Name) is kept for filtering.
type DetailNode struct {
	Name     string       `json:"name"`
	Show     string       `json:"show"`
	Value    string       `json:"value,omitempty"`
	Pos      int          `json:"pos"`
	Size     int          `json:"size"`
	Children []DetailNode `json:"children,omitempty"`
}

// PacketDetail is the packet-details tree of one recorded frame.
type PacketDetail struct {
	SchemaVersion string       `json:"schema_version"`
	RunID         string       `json:"run_id"`
	Stream        string       `json:"stream"`
	Capture       string       `json:"capture"`
	Frame         uint64       `json:"frame"`
	Protocols     []DetailNode `json:"protocols"`
}

const DetailSchemaVersion = "mmt.packet-detail/v1"

type pdmlField struct {
	Name     string      `xml:"name,attr"`
	Showname string      `xml:"showname,attr"`
	Show     string      `xml:"show,attr"`
	Pos      string      `xml:"pos,attr"`
	Size     string      `xml:"size,attr"`
	Hide     string      `xml:"hide,attr"`
	Fields   []pdmlField `xml:"field"`
	Protos   []pdmlField `xml:"proto"`
}

type pdmlPacket struct {
	Protos []pdmlField `xml:"proto"`
}

type pdmlDocument struct {
	Packets []pdmlPacket `xml:"packet"`
}

// Detail decodes one frame of a recording as Wireshark's packet-details
// tree, with exactly the stream's configured decoder profile.
func (m *Manager) Detail(ctx context.Context, request DecodeRequest, frame uint64) (PacketDetail, error) {
	if frame == 0 || frame > uint64(^uint32(0)) {
		return PacketDetail{}, errors.New("an explicit frame number is required")
	}
	if !m.decodeMu.TryLock() {
		return PacketDetail{}, errors.New("component decoder is busy; retry this frame")
	}
	defer m.decodeMu.Unlock()
	if !m.cfg.Enabled {
		return PacketDetail{}, errors.New("packet decoding is disabled by local deployment policy")
	}
	if !namePattern.MatchString(request.RunID) || !namePattern.MatchString(request.Stream) {
		return PacketDetail{}, errors.New("configured run_id and stream identifiers are required")
	}
	stream, ok := m.stream(request.Stream)
	if !ok {
		return PacketDetail{}, fmt.Errorf("capture stream %q is not configured", request.Stream)
	}
	capture, err := m.capturePath(request.RunID, stream, request.Capture)
	if err != nil {
		return PacketDetail{}, err
	}
	session, err := m.readSession(request.RunID)
	if err != nil || session.CaptureConfigSHA256 != m.configDigest {
		return PacketDetail{}, errors.New("capture policy differs from current policy; refusing to decode with different dissectors")
	}
	if err := m.preflight(); err != nil {
		return PacketDetail{}, err
	}
	number := strconv.FormatUint(frame, 10)
	args := []string{"-n", "-r", capture, "-c", number, "-Y", "frame.number == " + number, "-T", "pdml"}
	args = append(args, m.decoderArguments(stream)...)
	decodeCtx, cancel := context.WithTimeout(ctx, m.cfg.DecodeTimeout)
	defer cancel()
	cmd := exec.CommandContext(decodeCtx, m.cfg.TSharkPath, args...)
	stdout := limitedBuffer{limit: m.cfg.DecodeMaxBytes}
	stderr := limitedBuffer{limit: m.cfg.ProcessOutputMaxBytes}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return PacketDetail{}, fmt.Errorf("tshark detail: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	if stdout.exceeded || stderr.exceeded {
		return PacketDetail{}, fmt.Errorf("tshark output exceeds configured bounds (decode_max_bytes %d)", m.cfg.DecodeMaxBytes)
	}
	protocols, err := parsePDML(stdout.Bytes())
	if err != nil {
		return PacketDetail{}, err
	}
	return PacketDetail{SchemaVersion: DetailSchemaVersion, RunID: request.RunID, Stream: request.Stream, Capture: request.Capture, Frame: frame, Protocols: protocols}, nil
}

// parsePDML turns one PDML packet into detail nodes. Hidden fields (Wireshark
// does not show them) and the pseudo "geninfo"/"fake-field-wrapper" blocks are
// dropped; every kept
// line is the dissector's showname, falling back to its value or name.
func parsePDML(raw []byte) ([]DetailNode, error) {
	var doc pdmlDocument
	if err := xml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("tshark returned invalid PDML: %w", err)
	}
	if len(doc.Packets) != 1 {
		return nil, fmt.Errorf("expected one decoded frame, tshark returned %d", len(doc.Packets))
	}
	out := []DetailNode{}
	for _, proto := range doc.Packets[0].Protos {
		// geninfo is PDML bookkeeping; fake-field-wrapper is Wireshark's
		// internal holder for Lua expert items. Neither is a packet-details line.
		if proto.Name == "geninfo" || proto.Name == "fake-field-wrapper" {
			continue
		}
		if node, ok := detailNode(proto); ok {
			out = append(out, node)
		}
	}
	return out, nil
}

func detailNode(f pdmlField) (DetailNode, bool) {
	if f.Hide == "yes" {
		return DetailNode{}, false
	}
	show := f.Showname
	if show == "" {
		show = f.Show
	}
	if show == "" {
		show = f.Name
	}
	pos, _ := strconv.Atoi(f.Pos)
	size, _ := strconv.Atoi(f.Size)
	// Value is PDML's show attribute: the field's own value as Wireshark
	// would compare it in a display filter (numbers unformatted, strings bare).
	node := DetailNode{Name: f.Name, Show: show, Value: f.Show, Pos: pos, Size: size}
	for _, child := range f.Fields {
		if n, ok := detailNode(child); ok {
			node.Children = append(node.Children, n)
		}
	}
	for _, child := range f.Protos {
		if n, ok := detailNode(child); ok {
			node.Children = append(node.Children, n)
		}
	}
	return node, true
}

// handleDetail — GET /api/v1/detail?run_id&stream&capture&frame.
func (m *Manager) handleDetail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", 405)
		return
	}
	request, err := traceRequest(r)
	if err != nil {
		http.Error(w, "invalid request", 400)
		return
	}
	frame, err := strconv.ParseUint(r.URL.Query().Get("frame"), 10, 32)
	if err != nil || frame == 0 {
		http.Error(w, "explicit frame number required", 400)
		return
	}
	if !m.allowTraceScope(w, r, request.RunID) {
		return
	}
	detail, err := m.Detail(r.Context(), request, frame)
	if err != nil {
		http.Error(w, err.Error(), 422)
		return
	}
	writeCaptureJSON(w, detail)
}
