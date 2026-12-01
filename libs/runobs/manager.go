// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package runobs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const CaptureSessionSchemaVersion = "mmt.gnb.capture-session/v1"

// Manager owns one component-local run with independently controlled streams.
// Another gNB/run cannot replace the open run. A configured shared stream may
// still observe several peers; the run's gNB label is not packet isolation.
type Manager struct {
	ctx          context.Context
	cfg          CaptureConfig
	configDigest string
	workerOwner  bool // Only the dedicated worker may bypass Unix-socket delegation.

	controlMu  sync.Mutex // Serializes lifecycle changes, including direct callers.
	mu         sync.RWMutex
	decodeMu   sync.Mutex                   // One bounded decode per component; do not queue browser polls.
	validation map[string]DecoderValidation // protected by decodeMu; invalidated by tool/fixture hashes
	active     *captureRuntime
	latest     *CaptureSession
}

type CaptureSession struct {
	Revision            uint64          `json:"revision"`
	SchemaVersion       string          `json:"schema_version"`
	RunID               string          `json:"run_id"`
	GNBID               string          `json:"gnb_id"`
	Status              string          `json:"status"`
	StartedAt           time.Time       `json:"started_at"`
	EndedAt             *time.Time      `json:"ended_at,omitempty"`
	CaptureConfigSHA256 string          `json:"capture_config_sha256"`
	Streams             []CaptureStream `json:"streams"`
	Artifacts           []Artifact      `json:"artifacts"`
	Error               string          `json:"error,omitempty"`
}

type CaptureStream struct {
	CurrentFile string     `json:"current_file,omitempty"`
	ClosedFiles []string   `json:"closed_files,omitempty"`
	WriterError string     `json:"writer_error,omitempty"`
	Generation  uint64     `json:"generation"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	EndedAt     *time.Time `json:"ended_at,omitempty"`
	Name        string     `json:"name"`
	OutputName  string     `json:"output_name"`
	PID         int        `json:"pid,omitempty"`
	Status      string     `json:"status"`
	Error       string     `json:"error,omitempty"`
}

type PolicyView struct {
	ControlSchema    string          `json:"control_schema"`
	Enabled          bool            `json:"enabled"`
	RotationBytes    int64           `json:"rotation_bytes,omitempty"`
	RotationFiles    int             `json:"rotation_files,omitempty"`
	DecodeMaxPackets int             `json:"decode_max_packets,omitempty"`
	Streams          []StreamView    `json:"streams"`
	Dissectors       []DissectorView `json:"dissectors"`
}

type StreamView struct {
	Name                   string   `json:"name"`
	Interface              string   `json:"interface"`
	OutputName             string   `json:"output_name"`
	Dissectors             []string `json:"dissectors"`
	CaptureFilter          string   `json:"capture_filter"`
	Coverage               string   `json:"coverage"`
	ValidationFixtureCount int      `json:"validation_fixture_count"`
	// UI hints from explicit fixture fields, not evidence that decoding passed.
	DisplayProtocols []string   `json:"display_protocols"`
	Endpoints        []Endpoint `json:"endpoints,omitempty"`
}

type DissectorView struct {
	Name     string     `json:"name"`
	SHA256   string     `json:"sha256"`
	Protocol string     `json:"protocol"`
	DecodeAs []DecodeAs `json:"decode_as"`
}

type DecodeRequest struct {
	RunID      string
	Stream     string
	Capture    string
	StartFrame uint64
	// MaxFrames narrows the window below decode_max_packets (0 = the policy
	// window); a live tail uses it to keep a slot-rate stream inside the
	// decode byte bound.
	MaxFrames     uint64
	DisplayFilter string
}

type DecodeResult struct {
	RunID             string            `json:"run_id"`
	Stream            string            `json:"stream"`
	Capture           string            `json:"capture"`
	PacketJSON        json.RawMessage   `json:"packets"`
	DecoderValidation DecoderValidation `json:"decoder_validation"`
}

type captureRuntime struct {
	session CaptureSession
	dir     string
	procs   []*captureProcess
}

type captureProcess struct {
	writer   *captureWriter
	stopping bool // Protected by Manager.mu; expected per-stream exit.
	stream   Stream
	cmd      *exec.Cmd
	done     chan struct{}
	err      error
	stderr   limitedBuffer
}

func NewManager(ctx context.Context, cfg CaptureConfig) (*Manager, error) {
	if ctx == nil {
		return nil, errors.New("capture manager: process context is required")
	}
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("capture manager: %w", err)
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("capture manager: encode policy: %w", err)
	}
	digest := sha256.Sum256(raw)
	m := &Manager{ctx: ctx, cfg: cfg, configDigest: hex.EncodeToString(digest[:])}
	if cfg.Enabled {
		if err := m.preflight(); err != nil {
			return nil, err
		}
	}
	return m, nil
}

// SetStreamEndpoints records the transport endpoints of one configured
// stream from the NF's effective configuration (a label source for the SMO;
// the capture policy and its digest are unchanged). Unknown streams are
// ignored and reported false.
func (m *Manager) SetStreamEndpoints(stream string, endpoints []Endpoint) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.cfg.Streams {
		if m.cfg.Streams[i].Name == stream {
			m.cfg.Streams[i].Endpoints = append([]Endpoint{}, endpoints...)
			return true
		}
	}
	return false
}

// HostPort joins an address and a port the way the NF binds them; an empty
// address stays empty (unknown side) and a zero port means "any port".
func HostPort(addr string, port uint16) string {
	if addr == "" {
		return ""
	}
	if port == 0 {
		return addr
	}
	return net.JoinHostPort(addr, strconv.Itoa(int(port)))
}

func (m *Manager) Policy() PolicyView {
	view := PolicyView{ControlSchema: CaptureControlSchemaVersion, Enabled: m.cfg.Enabled, RotationBytes: m.cfg.RotationBytes,
		RotationFiles: m.cfg.RotationFiles, DecodeMaxPackets: m.cfg.DecodeMaxPackets,
		Streams: []StreamView{}, Dissectors: []DissectorView{}}
	for _, stream := range m.cfg.Streams {
		view.Streams = append(view.Streams, StreamView{Name: stream.Name, Interface: stream.Interface, OutputName: stream.OutputName, Dissectors: append([]string{}, stream.Dissectors...), CaptureFilter: stream.CaptureFilter, Coverage: stream.Coverage, ValidationFixtureCount: len(stream.ValidationFixtures), DisplayProtocols: fixtureProtocols(stream), Endpoints: append([]Endpoint{}, stream.Endpoints...)})
	}
	for _, dissector := range m.cfg.Dissectors {
		view.Dissectors = append(view.Dissectors, DissectorView{Name: dissector.Name, SHA256: dissector.SHA256,
			Protocol: dissector.Protocol, DecodeAs: append([]DecodeAs(nil), dissector.DecodeAs...)})
	}
	return view
}

func (m *Manager) Snapshot() *CaptureSession {
	if m.useWorker() {
		snapshot, err := m.workerRequest("status", "", "", "", "", nil, nil)
		if err != nil {
			return &CaptureSession{SchemaVersion: CaptureSessionSchemaVersion, Status: "unavailable", Error: err.Error()}
		}
		return snapshot
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.active != nil {
		copy := writerSnapshot(m.active)
		return &copy
	}
	if m.latest == nil {
		return nil
	}
	copy := cloneSession(*m.latest)
	return &copy
}

// Start is the explicit whole-source operation for in-process callers.
func (m *Manager) Start(runID, gnbID string) (CaptureSession, error) {
	names := make([]string, 0, len(m.cfg.Streams))
	for _, stream := range m.cfg.Streams {
		names = append(names, stream.Name)
	}
	return m.StartStreams(runID, gnbID, names)
}

func (m *Manager) Stop(status string) (CaptureSession, error) {
	return m.stopForGNB(status, "")
}

func (m *Manager) stopForGNB(status, gnb string) (CaptureSession, error) {
	session := m.Snapshot()
	if session == nil || session.RunID == "" {
		return CaptureSession{}, errors.New("no packet capture run is open")
	}
	if gnb == "" {
		gnb = session.GNBID
	}
	return m.CloseRun(session.RunID, gnb, status)
}

func (m *Manager) Decode(ctx context.Context, request DecodeRequest) (DecodeResult, error) {
	if !m.decodeMu.TryLock() {
		return DecodeResult{}, errors.New("component decoder is busy; retry this explicit window")
	}
	defer m.decodeMu.Unlock()
	if !m.cfg.Enabled {
		return DecodeResult{}, errors.New("packet decoding is disabled by local deployment policy")
	}
	if !namePattern.MatchString(request.RunID) || !namePattern.MatchString(request.Stream) {
		return DecodeResult{}, errors.New("configured run_id and stream identifiers are required")
	}
	filter := strings.TrimSpace(request.DisplayFilter)
	if len(filter) > m.cfg.DisplayFilterMaxBytes || strings.ContainsAny(filter, "\r\n") {
		return DecodeResult{}, fmt.Errorf("display filter must be a single line of at most %d bytes", m.cfg.DisplayFilterMaxBytes)
	}
	stream, ok := m.stream(request.Stream)
	if !ok {
		return DecodeResult{}, fmt.Errorf("capture stream %q is not configured", request.Stream)
	}
	capture, err := m.capturePath(request.RunID, stream, request.Capture)
	if err != nil {
		return DecodeResult{}, err
	}
	session, err := m.readSession(request.RunID)
	if err != nil || session.CaptureConfigSHA256 != m.configDigest {
		return DecodeResult{}, errors.New("capture policy differs from current policy; refusing to decode with different dissectors")
	}
	if err := m.preflight(); err != nil {
		return DecodeResult{}, err
	}
	opened, err := openRegular(capture)
	if err != nil {
		return DecodeResult{}, err
	}
	defer opened.Close()
	before, err := opened.Stat()
	if err != nil {
		return DecodeResult{}, err
	}
	start := request.StartFrame
	if start == 0 {
		start = 1
	}
	if uint64(m.cfg.DecodeMaxPackets) > uint64(^uint32(0)) || start > uint64(^uint32(0))-uint64(m.cfg.DecodeMaxPackets)+1 {
		return DecodeResult{}, errors.New("frame window exceeds supported frame range")
	}
	limit := uint64(m.cfg.DecodeMaxPackets)
	if request.MaxFrames > 0 && request.MaxFrames < limit {
		limit = request.MaxFrames
	}
	end := start + limit - 1
	args := []string{"-n", "-r", capture, "-c", strconv.FormatUint(end, 10), "-x", "--no-duplicate-keys"}
	window := "frame.number >= " + strconv.FormatUint(start, 10)
	if filter != "" {
		window += " && (" + filter + ")"
	}
	args = append(args, "-Y", window)
	args = append(args, m.decoderArguments(stream)...)
	validation, err := m.currentValidation(stream)
	if err != nil {
		return DecodeResult{}, err
	}
	decodeCtx, cancel := context.WithTimeout(ctx, m.cfg.DecodeTimeout)
	defer cancel()
	raw, err := m.decodeFile(decodeCtx, args)
	if err != nil {
		return DecodeResult{}, err
	}
	current, err := os.Lstat(capture)
	if err != nil || !current.Mode().IsRegular() || !os.SameFile(before, current) || current.Size() < before.Size() {
		return DecodeResult{}, errors.New("capture rotated or was replaced during decode; select the recorded file again")
	}
	if !captureGrowing(session, request.Stream, request.Capture) && (!current.ModTime().Equal(before.ModTime()) || current.Size() != before.Size()) {
		return DecodeResult{}, errors.New("closed capture changed during decode; evidence rejected")
	}
	after, err := m.currentValidation(stream)
	if err != nil || after.Fingerprint != validation.Fingerprint {
		return DecodeResult{}, errors.New("decoder or fixture changed during decode; refresh validation")
	}
	return DecodeResult{RunID: request.RunID, Stream: request.Stream,
		Capture: filepath.Base(capture), PacketJSON: raw, DecoderValidation: validation}, nil
}

// Both recorded packets and pinned fixtures use this exact decoder profile.
func (m *Manager) decoderArguments(stream Stream) []string {
	args := []string{}
	loadedScripts := map[string]bool{}
	for _, dissector := range m.cfg.Dissectors {
		selected := false
		for _, name := range stream.Dissectors {
			if name == dissector.Name {
				selected = true
			}
		}
		if !selected {
			continue
		}
		if !loadedScripts[dissector.Path] {
			args = append(args, "-X", "lua_script:"+dissector.Path)
			loadedScripts[dissector.Path] = true
		}
		for _, decode := range dissector.DecodeAs {
			args = append(args, "-d", decode.TSharkArgument())
		}
		keys := make([]string, 0, len(dissector.Preferences))
		for key := range dissector.Preferences {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			args = append(args, "-o", key+":"+dissector.Preferences[key])
		}
	}
	return args
}

func (m *Manager) decodeFile(ctx context.Context, args []string) (json.RawMessage, error) {
	args = append(args, "-T", "json")
	cmd := exec.CommandContext(ctx, m.cfg.TSharkPath, args...)
	stdout := limitedBuffer{limit: m.cfg.DecodeMaxBytes}
	stderr := limitedBuffer{limit: m.cfg.ProcessOutputMaxBytes}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("tshark decode: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	if stdout.exceeded || stderr.exceeded {
		return nil, fmt.Errorf("tshark output exceeds configured bounds (decode_max_bytes %d)", m.cfg.DecodeMaxBytes)
	}
	if !json.Valid(stdout.Bytes()) {
		return nil, errors.New("tshark returned invalid JSON")
	}
	return append(json.RawMessage(nil), stdout.Bytes()...), nil
}

func (m *Manager) preflight() error {
	for label, filename := range map[string]string{"dumpcap": m.cfg.DumpcapPath, "tshark": m.cfg.TSharkPath} {
		info, err := os.Lstat(filename)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 ||
			(runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0) {
			return fmt.Errorf("capture manager: configured %s path is unavailable: %s", label, filename)
		}
	}
	if err := os.MkdirAll(m.cfg.ArtifactRoot, m.cfg.artifactDirectoryMode()); err != nil {
		return fmt.Errorf("capture manager: artifact root: %w", err)
	}
	rootInfo, err := os.Lstat(m.cfg.ArtifactRoot)
	if err != nil || !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 || rootInfo.Mode().Perm() != m.cfg.artifactDirectoryMode() {
		return fmt.Errorf("capture manager: artifact root must be a non-symbolic-link directory with configured group_read_access permissions")
	}
	for _, dissector := range m.cfg.Dissectors {
		digest, err := fileSHA256(dissector.Path)
		if err != nil {
			return fmt.Errorf("capture manager: dissector %s: %w", dissector.Name, err)
		}
		if digest != dissector.SHA256 {
			return fmt.Errorf("capture manager: dissector %s SHA-256 mismatch: got %s", dissector.Name, digest)
		}
	}
	return nil
}

func (m *Manager) startStream(runtime *captureRuntime, stream Stream) (*captureProcess, error) {
	kilobytes := (m.cfg.RotationBytes + 1023) / 1024
	output := filepath.Join(runtime.dir, stream.OutputName)
	args := []string{"-q", "-i", stream.Interface, "-f", stream.CaptureFilter, "-s", strconv.Itoa(stream.SnapLength),
		"-b", "filesize:" + strconv.FormatInt(kilobytes, 10), "-b", "files:" + strconv.Itoa(m.cfg.RotationFiles), "-w", output}
	if m.cfg.GroupReadAccess {
		args = append(args, "-g")
	}
	proc := &captureProcess{stream: stream, done: make(chan struct{}), stderr: limitedBuffer{limit: m.cfg.ProcessOutputMaxBytes}}
	var err error
	proc.writer, err = watchCaptureWriter(runtime.dir, stream.OutputName, m.cfg.DecodeMaxPackets)
	if err != nil {
		return nil, fmt.Errorf("watch capture writer %s: %w", stream.Name, err)
	}
	proc.cmd = exec.CommandContext(m.ctx, m.cfg.DumpcapPath, args...)
	proc.cmd.Stdout, proc.cmd.Stderr = io.Discard, &proc.stderr
	if err := proc.cmd.Start(); err != nil {
		proc.writer.stop()
		return nil, fmt.Errorf("start capture stream %s: %w", stream.Name, err)
	}
	return proc, nil
}

func (m *Manager) beginWait(runtime *captureRuntime, proc *captureProcess) {
	go func() {
		proc.err = proc.cmd.Wait()
		proc.writer.stop()
		close(proc.done)
		m.recordExit(runtime, proc)
	}()
}

func (m *Manager) recordExit(rt *captureRuntime, proc *captureProcess) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active != rt || proc.stopping {
		return
	}
	entry := streamState(rt, proc.stream.Name)
	if entry == nil || entry.OutputName != proc.stream.OutputName {
		return
	}
	now := time.Now().UTC()
	entry.Status, entry.PID, entry.EndedAt = "exited", 0, &now
	entry.Error = strings.TrimSpace(proc.stderr.String())
	if entry.Error == "" {
		entry.Error = "capture process exited without a stop request"
		if proc.err != nil {
			entry.Error += ": " + proc.err.Error()
		}
	}
	m.recomputeLocked(rt)
	if err := m.persistLocked(rt); err != nil {
		rt.session.Error = err.Error()
	}
}

func (m *Manager) stream(name string) (Stream, bool) {
	for _, stream := range m.cfg.Streams {
		if stream.Name == name {
			return stream, true
		}
	}
	return Stream{}, false
}

func writeSession(dir string, session CaptureSession, mode os.FileMode) error {
	raw, err := json.MarshalIndent(session, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	temporary := filepath.Join(dir, ".capture-session.json.tmp")
	final := filepath.Join(dir, "capture-session.json")
	if err := os.WriteFile(temporary, raw, mode); err != nil {
		return fmt.Errorf("write capture session: %w", err)
	}
	if err := os.Rename(temporary, final); err != nil {
		return fmt.Errorf("publish capture session: %w", err)
	}
	return nil
}

func collectArtifacts(dir string) ([]Artifact, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	artifacts := make([]Artifact, 0)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".pcapng") {
			continue
		}
		filename := filepath.Join(dir, entry.Name())
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		digest, err := fileSHA256(filename)
		if err != nil {
			return nil, err
		}
		name := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
		if !namePattern.MatchString(name) {
			name = "capture-" + strconv.Itoa(len(artifacts)+1)
		}
		artifacts = append(artifacts, Artifact{Name: name, Kind: "pcapng", Path: filename,
			SHA256: digest, SizeBytes: info.Size(), MediaType: "application/vnd.tcpdump.pcap"})
	}
	sort.Slice(artifacts, func(i, j int) bool { return artifacts[i].Path < artifacts[j].Path })
	return artifacts, nil
}

func fileSHA256(filename string) (string, error) {
	info, err := os.Lstat(filename)
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", errors.New("path must be a regular non-symbolic-link file")
	}
	file, err := os.Open(filename)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func cloneSession(in CaptureSession) CaptureSession {
	in.Streams = append([]CaptureStream(nil), in.Streams...)
	for i := range in.Streams {
		in.Streams[i].ClosedFiles = append([]string(nil), in.Streams[i].ClosedFiles...)
		if in.Streams[i].StartedAt != nil {
			value := *in.Streams[i].StartedAt
			in.Streams[i].StartedAt = &value
		}
		if in.Streams[i].EndedAt != nil {
			value := *in.Streams[i].EndedAt
			in.Streams[i].EndedAt = &value
		}
	}
	in.Artifacts = append([]Artifact(nil), in.Artifacts...)
	if in.EndedAt != nil {
		ended := *in.EndedAt
		in.EndedAt = &ended
	}
	return in
}

func expectedStopError(err error) bool {
	if err == nil {
		return true
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "signal") || strings.Contains(text, "interrupt") || strings.Contains(text, "killed")
}

type limitedBuffer struct {
	buffer   bytes.Buffer
	limit    int64
	exceeded bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	remaining := b.limit - int64(b.buffer.Len())
	if remaining <= 0 {
		b.exceeded = true
		return len(p), nil
	}
	write := p
	if int64(len(write)) > remaining {
		write = write[:remaining]
		b.exceeded = true
	}
	_, _ = b.buffer.Write(write)
	return len(p), nil
}

func (b *limitedBuffer) Bytes() []byte  { return b.buffer.Bytes() }
func (b *limitedBuffer) String() string { return b.buffer.String() }
