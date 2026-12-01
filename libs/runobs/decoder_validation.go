// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package runobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"time"
)

type DecoderValidation struct {
	Status       string     `json:"status"`
	Fingerprint  string     `json:"fingerprint"`
	TSharkSHA256 string     `json:"tshark_sha256"`
	CheckedAt    *time.Time `json:"checked_at,omitempty"`
	Assertions   int        `json:"assertions"`
	Scope        string     `json:"scope"`
	Error        string     `json:"error,omitempty"`
}

// Status alone is insufficient evidence for an admitted validation result.
func (r DecoderValidation) FixtureValidated() bool {
	return r.Status == "fixture-validated" && sha256Pattern.MatchString(r.Fingerprint) && sha256Pattern.MatchString(r.TSharkSHA256) && r.CheckedAt != nil && !r.CheckedAt.IsZero() && r.Assertions > 0 && r.Error == "" && r.Scope != ""
}

// Called with decodeMu held. A file/profile change invalidates any earlier pass.
// Native dissector registration and a Lua hash never manufacture a fixture pass.
func (m *Manager) currentValidation(stream Stream) (DecoderValidation, error) {
	tool, err := fileSHA256(m.cfg.TSharkPath)
	if err != nil {
		return DecoderValidation{}, err
	}
	identities := []string{m.configDigest, stream.Name, tool}
	for _, name := range stream.Dissectors {
		for _, decoder := range m.cfg.Dissectors {
			if decoder.Name != name {
				continue
			}
			actual, err := fileSHA256(decoder.Path)
			if err != nil || actual != decoder.SHA256 {
				return DecoderValidation{}, fmt.Errorf("decoder %s hash changed or unavailable", name)
			}
			identities = append(identities, actual)
		}
	}
	var fixtureBytes int64
	for _, fixture := range stream.ValidationFixtures {
		info, err := os.Lstat(fixture.Path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > m.cfg.DecodeMaxBytes-fixtureBytes {
			return DecoderValidation{}, fmt.Errorf("fixture %s must be regular and the stream's aggregate fixture bytes must fit decode_max_bytes", fixture.Name)
		}
		fixtureBytes += info.Size()
		actual, err := fileSHA256(fixture.Path)
		if err != nil || actual != fixture.SHA256 {
			return DecoderValidation{}, fmt.Errorf("fixture %s hash changed or unavailable", fixture.Name)
		}
		identities = append(identities, actual)
	}
	raw, err := json.Marshal(identities)
	if err != nil {
		return DecoderValidation{}, err
	}
	digest := sha256.Sum256(raw)
	fingerprint := hex.EncodeToString(digest[:])
	if cached, ok := m.validation[stream.Name]; ok && cached.Fingerprint == fingerprint {
		return cached, nil
	}
	return DecoderValidation{Status: "not-validated", Fingerprint: fingerprint, TSharkSHA256: tool, Scope: "Configured fixture assertions only; not protocol or standards conformance"}, nil
}

// Validation is operator-triggered; loading Messages never silently runs tests.
// This function only reads explicit pinned fixtures and runs bounded tshark.
func (m *Manager) validateDecoder(ctx context.Context, stream Stream) DecoderValidation {
	report, err := m.currentValidation(stream)
	checked := time.Now().UTC()
	if err != nil {
		return DecoderValidation{Status: "failed", CheckedAt: &checked, Error: err.Error()}
	}
	report.CheckedAt = &checked
	report.Assertions = 0
	report.Error = ""
	if len(stream.ValidationFixtures) == 0 {
		report.Status = "not-validated"
		report.Error = "No pinned validation fixtures configured for this stream"
		return report
	}
	report.Status = "fixture-validated"
	positive := false
	for _, fixture := range stream.ValidationFixtures {
		frame := strconv.FormatUint(fixture.Frame, 10)
		args := []string{"-n", "-r", fixture.Path, "-c", frame, "-x", "--no-duplicate-keys", "-Y", "frame.number == " + frame}
		args = append(args, m.decoderArguments(stream)...)
		raw, err := m.decodeFile(ctx, args)
		var packets []Packet
		if err == nil {
			packets, err = normalizePackets(raw, "fixture", stream.Name, fixture.Name)
		}
		if err == nil && (len(packets) != 1 || packets[0].Frame != frame || packets[0].DecodeStatus != fixture.ExpectedDecodeStatus) {
			err = fmt.Errorf("expected one selected frame with decode status %s", fixture.ExpectedDecodeStatus)
		}
		if err == nil {
			for field, expected := range fixture.ExpectedFields {
				if !reflect.DeepEqual(packets[0].Fields[field], expected) {
					err = fmt.Errorf("field %s does not match pinned expectation", field)
					break
				}
			}
		}
		if err != nil {
			report.Status = "failed"
			report.Error = fixture.Name + ": " + err.Error()
			break
		}
		if fixture.ExpectedDecodeStatus == "decoded" || fixture.ExpectedDecodeStatus == "header-only" {
			positive = true
		}
		report.Assertions += len(fixture.ExpectedFields) + 1
	}
	if report.Status == "fixture-validated" && !positive {
		report.Status = "failed"
		report.Error = "At least one positive decoded or header-only fixture is required"
	}
	after, err := m.currentValidation(stream)
	if err != nil || after.Fingerprint != report.Fingerprint {
		report.Status = "failed"
		report.Error = "Decoder or fixture changed during validation"
	}
	if m.validation == nil {
		m.validation = map[string]DecoderValidation{}
	}
	m.validation[stream.Name] = report
	return report
}
