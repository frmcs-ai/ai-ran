// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package runobs defines fail-closed configuration and evidence manifests for
// one-UE and later multi-UE diagnostic runs.
package runobs

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const CaptureSchemaVersion = "mmt.gnb.capture/v1"

const (
	// docs/capture-library.md requires capture evidence to stay source-local.
	// GroupReadAccess explicitly selects group-readable capture directories,
	// session manifests and recovery receipts: with a dedicated capture
	// worker the recording owner is the worker account and the NF reads the
	// run catalog through its group, so a manifest the group cannot read
	// would hide every closed run from the NF's library. Without
	// GroupReadAccess everything stays owner-private.
	privateCaptureDirectoryMode os.FileMode = 0o700
	groupCaptureDirectoryMode   os.FileMode = 0o750
	privateCaptureFileMode      os.FileMode = 0o600
	groupCaptureFileMode        os.FileMode = 0o640
	captureWorkerSocketMode     os.FileMode = 0o660
	// The capture worker socket directory may be owner/group-readable and
	// searchable, but cannot be writable by the group or accessible by others.
	captureWorkerParentForbiddenMode os.FileMode = 0o027
)

var (
	namePattern         = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	sha256Pattern       = regexp.MustCompile(`^[0-9a-f]{64}$`)
	preferencePattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	decoderFieldPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9._-]{0,127}$`)
)

// CaptureConfig is local deployment policy. The runtime must not invent
// interfaces, filters, ports, paths, rotation limits, or dissector settings.
type CaptureConfig struct {
	SchemaVersion string `json:"schema_version" yaml:"schema_version"`
	Enabled       bool   `json:"enabled" yaml:"enabled"`
	ArtifactRoot  string `json:"artifact_root" yaml:"artifact_root"`
	DumpcapPath   string `json:"dumpcap_path" yaml:"dumpcap_path"`
	TSharkPath    string `json:"tshark_path" yaml:"tshark_path"`
	// A configured worker owns capture privileges; failures never fall back to
	// executing dumpcap inside the NF. Empty explicitly selects in-process capture.
	CaptureWorkerSocket   string        `json:"capture_worker_socket,omitempty" yaml:"capture_worker_socket,omitempty"`
	GroupReadAccess       bool          `json:"group_read_access,omitempty" yaml:"group_read_access,omitempty"`
	RotationBytes         int64         `json:"rotation_bytes" yaml:"rotation_bytes"`
	RotationFiles         int           `json:"rotation_files" yaml:"rotation_files"`
	StopTimeout           time.Duration `json:"stop_timeout" yaml:"stop_timeout"`
	DecodeTimeout         time.Duration `json:"decode_timeout" yaml:"decode_timeout"`
	DecodeMaxPackets      int           `json:"decode_max_packets" yaml:"decode_max_packets"`
	DecodeMaxBytes        int64         `json:"decode_max_bytes" yaml:"decode_max_bytes"`
	ControlMaxBodyBytes   int64         `json:"control_max_body_bytes" yaml:"control_max_body_bytes"`
	DisplayFilterMaxBytes int           `json:"display_filter_max_bytes" yaml:"display_filter_max_bytes"`
	ProcessOutputMaxBytes int64         `json:"process_output_max_bytes" yaml:"process_output_max_bytes"`
	Streams               []Stream      `json:"streams" yaml:"streams"`
	Dissectors            []Dissector   `json:"dissectors" yaml:"dissectors"`
}

type Stream struct {
	Name          string `json:"name" yaml:"name"`
	Interface     string `json:"interface" yaml:"interface"`
	CaptureFilter string `json:"capture_filter" yaml:"capture_filter"`
	OutputName    string `json:"output_name" yaml:"output_name"`
	SnapLength    int    `json:"snap_length" yaml:"snap_length"`
	// Empty means native tshark only. Lua decoders are never applied globally.
	Dissectors []string `json:"dissectors" yaml:"dissectors"`
	// Intended coverage is a declaration, not evidence that traffic was seen.
	Coverage           string           `json:"coverage" yaml:"coverage"`
	ValidationFixtures []DecoderFixture `json:"validation_fixtures" yaml:"validation_fixtures"`
	// Endpoints name the sides of the stream's transport. NFs set them from
	// their own effective configuration (SetStreamEndpoints); a policy may
	// also declare them. They label frames, they never select them.
	Endpoints []Endpoint `json:"endpoints,omitempty" yaml:"endpoints,omitempty"`
}

// Endpoint is one side of a stream's transport as the NF knows it: Layer is
// the module speaking there (MAC, PHY, F1AP, NGAP, GTP-U, ...), Address is
// "ip:port", "ip" or "" when the side uses a kernel-picked port or is only
// known as "the other side", Local marks this NF's own side. The SMO labels a
// frame's source and destination with the matching endpoint.
type Endpoint struct {
	Layer   string `json:"layer" yaml:"layer"`
	Address string `json:"address,omitempty" yaml:"address,omitempty"`
	Local   bool   `json:"local,omitempty" yaml:"local,omitempty"`
}

// DecoderFixture is an explicit assertion against a pinned local recording.
// It validates only the named frame/fields, never an entire protocol standard.
type DecoderFixture struct {
	Name                 string              `json:"name" yaml:"name"`
	Path                 string              `json:"path" yaml:"path"`
	SHA256               string              `json:"sha256" yaml:"sha256"`
	Frame                uint64              `json:"frame" yaml:"frame"`
	ExpectedFields       map[string][]string `json:"expected_fields" yaml:"expected_fields"`
	ExpectedDecodeStatus string              `json:"expected_decode_status" yaml:"expected_decode_status"`
}

// Dissector pins third-party decoder identity and behavior. A configured Lua
// file is evidence tooling, not proof that a wire exchange conforms to nFAPI.
type Dissector struct {
	Name        string            `json:"name" yaml:"name"`
	Path        string            `json:"path" yaml:"path"`
	SHA256      string            `json:"sha256" yaml:"sha256"`
	Protocol    string            `json:"protocol" yaml:"protocol"`
	DecodeAs    []DecodeAs        `json:"decode_as" yaml:"decode_as"`
	Preferences map[string]string `json:"preferences" yaml:"preferences"`
}

type DecodeAs struct {
	Selector string `json:"selector" yaml:"selector"`
	Port     uint16 `json:"port" yaml:"port"`
	Protocol string `json:"protocol" yaml:"protocol"`
}

func (c CaptureConfig) Validate() error {
	var errs []error
	if c.SchemaVersion != CaptureSchemaVersion {
		errs = append(errs, fmt.Errorf("schema_version must equal %q", CaptureSchemaVersion))
	}
	if !c.Enabled {
		if c.ArtifactRoot != "" || c.DumpcapPath != "" || c.TSharkPath != "" || c.CaptureWorkerSocket != "" || c.GroupReadAccess || c.RotationBytes != 0 || c.RotationFiles != 0 || c.StopTimeout != 0 || c.DecodeTimeout != 0 || c.DecodeMaxPackets != 0 || c.DecodeMaxBytes != 0 || c.ControlMaxBodyBytes != 0 || c.DisplayFilterMaxBytes != 0 || c.ProcessOutputMaxBytes != 0 || len(c.Streams) != 0 || len(c.Dissectors) != 0 {
			errs = append(errs, errors.New("disabled capture must not carry dormant runtime settings"))
		}
		return errors.Join(errs...)
	}
	if c.CaptureWorkerSocket != "" && (!path.IsAbs(c.CaptureWorkerSocket) || path.Clean(c.CaptureWorkerSocket) != c.CaptureWorkerSocket || strings.ContainsAny(c.CaptureWorkerSocket, "\r\n\x00")) {
		errs = append(errs, errors.New("capture_worker_socket must be a clean absolute Unix socket path"))
	}
	for name, value := range map[string]string{"artifact_root": c.ArtifactRoot, "dumpcap_path": c.DumpcapPath, "tshark_path": c.TSharkPath} {
		if !isAbsolute(value) {
			errs = append(errs, fmt.Errorf("%s must be an absolute path", name))
		}
	}
	if c.RotationBytes <= 0 || c.RotationFiles <= 0 {
		errs = append(errs, errors.New("rotation_bytes and rotation_files must be positive"))
	}
	if c.StopTimeout <= 0 || c.DecodeTimeout <= 0 || c.DecodeMaxPackets <= 0 || c.DecodeMaxBytes <= 0 || c.ControlMaxBodyBytes <= 0 || c.DisplayFilterMaxBytes <= 0 || c.ProcessOutputMaxBytes <= 0 {
		errs = append(errs, errors.New("stop_timeout, decode_timeout, decode_max_packets, decode_max_bytes, control_max_body_bytes, display_filter_max_bytes, and process_output_max_bytes must be positive"))
	}
	if len(c.Streams) == 0 {
		errs = append(errs, errors.New("at least one capture stream is required"))
	}
	seenStreams := map[string]bool{}
	outputs := []string{}
	for i, stream := range c.Streams {
		prefix := fmt.Sprintf("streams[%d]", i)
		if !namePattern.MatchString(stream.Name) || seenStreams[stream.Name] {
			errs = append(errs, fmt.Errorf("%s.name must be unique and lower-case", prefix))
		}
		seenStreams[stream.Name] = true
		if strings.TrimSpace(stream.Interface) == "" || strings.TrimSpace(stream.CaptureFilter) == "" {
			errs = append(errs, fmt.Errorf("%s requires interface and capture_filter", prefix))
		}
		if stream.OutputName == "" || path.Base(strings.ReplaceAll(stream.OutputName, "\\", "/")) != stream.OutputName || !strings.HasSuffix(stream.OutputName, ".pcapng") {
			errs = append(errs, fmt.Errorf("%s.output_name must be a base filename ending in .pcapng", prefix))
		}
		for _, output := range outputs {
			if streamFile(stream.OutputName, output) || streamFile(output, stream.OutputName) {
				errs = append(errs, fmt.Errorf("%s.output_name overlaps another stream's artifact prefix", prefix))
			}
		}
		outputs = append(outputs, stream.OutputName)
		if stream.SnapLength <= 0 {
			errs = append(errs, fmt.Errorf("%s.snap_length must be positive", prefix))
		}
		if len(stream.ValidationFixtures) > c.DecodeMaxPackets {
			errs = append(errs, fmt.Errorf("%s.validation_fixtures exceeds decode_max_packets", prefix))
		}
		fixtureNames := map[string]bool{}
		for _, fixture := range stream.ValidationFixtures {
			if !namePattern.MatchString(fixture.Name) || fixtureNames[fixture.Name] || !isAbsolute(fixture.Path) || !sha256Pattern.MatchString(fixture.SHA256) || fixture.Frame == 0 || fixture.Frame > uint64(c.DecodeMaxPackets) || len(fixture.ExpectedFields) == 0 || len(fixture.ExpectedFields) > c.DecodeMaxPackets {
				errs = append(errs, fmt.Errorf("%s.validation_fixtures requires unique names, pinned absolute files, bounded frames and nonempty expected_fields", prefix))
			}
			fixtureNames[fixture.Name] = true
			switch fixture.ExpectedDecodeStatus {
			case "decoded", "header-only", "expert-information", "malformed", "undissected":
			default:
				errs = append(errs, fmt.Errorf("%s fixture %s has invalid expected_decode_status", prefix, fixture.Name))
			}
			for field, values := range fixture.ExpectedFields {
				if !decoderFieldPattern.MatchString(field) || len(values) == 0 || len(values) > c.DecodeMaxPackets {
					errs = append(errs, fmt.Errorf("%s fixture %s has invalid expected field", prefix, fixture.Name))
				}
			}
		}
	}
	seenDissectors := map[string]bool{}
	for i, dissector := range c.Dissectors {
		prefix := fmt.Sprintf("dissectors[%d]", i)
		if !namePattern.MatchString(dissector.Name) || seenDissectors[dissector.Name] {
			errs = append(errs, fmt.Errorf("%s.name must be unique and lower-case", prefix))
		}
		seenDissectors[dissector.Name] = true
		if !isAbsolute(dissector.Path) || !sha256Pattern.MatchString(dissector.SHA256) || strings.TrimSpace(dissector.Protocol) == "" {
			errs = append(errs, fmt.Errorf("%s requires absolute path, lower-case SHA-256, and protocol", prefix))
		}
		if len(dissector.DecodeAs) == 0 {
			errs = append(errs, fmt.Errorf("%s.decode_as must be explicit", prefix))
		}
		for j, decode := range dissector.DecodeAs {
			if decode.Selector != "udp.port" && decode.Selector != "udp.srcport" && decode.Selector != "udp.dstport" && decode.Selector != "sctp.port" {
				errs = append(errs, fmt.Errorf("%s.decode_as[%d].selector is invalid", prefix, j))
			}
			if decode.Port == 0 || decode.Protocol != dissector.Protocol {
				errs = append(errs, fmt.Errorf("%s.decode_as[%d] requires a port and matching protocol", prefix, j))
			}
		}
		for key, value := range dissector.Preferences {
			if !preferencePattern.MatchString(key) || strings.ContainsAny(value, "\r\n") {
				errs = append(errs, fmt.Errorf("%s.preferences contains an invalid key or value", prefix))
			}
		}
	}
	assigned := map[string]bool{}
	for _, stream := range c.Streams {
		seen := map[string]bool{}
		for _, name := range stream.Dissectors {
			if !seenDissectors[name] || seen[name] {
				errs = append(errs, fmt.Errorf("stream %s has unknown or duplicate dissector %s", stream.Name, name))
			}
			seen[name] = true
			assigned[name] = true
		}
	}
	for name := range seenDissectors {
		if !assigned[name] {
			errs = append(errs, fmt.Errorf("dissector %s must be explicitly assigned to a stream", name))
		}
	}
	return errors.Join(errs...)
}

func (c CaptureConfig) artifactDirectoryMode() os.FileMode {
	if c.GroupReadAccess {
		return groupCaptureDirectoryMode
	}
	return privateCaptureDirectoryMode
}

// metadataFileMode is the mode of session manifests and recovery receipts.
func (c CaptureConfig) metadataFileMode() os.FileMode {
	if c.GroupReadAccess {
		return groupCaptureFileMode
	}
	return privateCaptureFileMode
}

func (d DecodeAs) TSharkArgument() string {
	return d.Selector + "==" + strconv.FormatUint(uint64(d.Port), 10) + "," + d.Protocol
}

func isAbsolute(value string) bool {
	return value != "" && (filepath.IsAbs(value) || path.IsAbs(strings.ReplaceAll(value, "\\", "/")))
}
