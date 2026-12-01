// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package runobs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// This is an operational capture contract, not a radio-protocol procedure.
// A stream is a configured observation point, not necessarily a single peer.
const CaptureControlSchemaVersion = "mmt.capture-control/v2"

func (m *Manager) selectedStreams(names []string) ([]Stream, error) {
	if len(names) == 0 {
		return nil, errors.New("select at least one configured capture stream")
	}
	selected := make([]Stream, 0, len(names))
	seen := map[string]bool{}
	for _, name := range names {
		stream, ok := m.stream(name)
		if !ok || seen[name] {
			return nil, fmt.Errorf("unknown or repeated capture stream %q", name)
		}
		seen[name] = true
		selected = append(selected, stream)
	}
	return selected, nil
}

// StartStreams opens a unique run, or enables streams in that SAME open run.
// It never replaces another run or changes a configured interface/BPF filter.
func (m *Manager) StartStreams(run, gnb string, names []string) (CaptureSession, error) {
	return m.startStreams(run, gnb, names, nil)
}

func (m *Manager) startStreams(run, gnb string, names []string, revision *uint64) (CaptureSession, error) {
	selected, err := m.selectedStreams(names)
	if err != nil {
		return CaptureSession{}, err
	}
	if !namePattern.MatchString(run) || strings.TrimSpace(gnb) == "" {
		return CaptureSession{}, errors.New("explicit run_id and gnb_id are required")
	}
	gnb = strings.TrimSpace(gnb)
	if m.useWorker() {
		return m.workerSession("start", run, gnb, "", "streams", names, revision)
	}
	if !m.cfg.Enabled {
		return CaptureSession{}, errors.New("packet capture is disabled by local deployment policy")
	}
	if !m.controlMu.TryLock() {
		return CaptureSession{}, errors.New("capture lifecycle busy; refresh state before retrying")
	}
	defer m.controlMu.Unlock()
	if err = m.preflight(); err != nil {
		return CaptureSession{}, err
	}
	m.mu.Lock()
	if !m.revisionMatchesLocked(revision) {
		m.mu.Unlock()
		return CaptureSession{}, errors.New("capture revision changed; refresh owner state before retrying")
	}
	if m.active != nil && (m.active.session.RunID != run || m.active.session.GNBID != gnb) {
		m.mu.Unlock()
		return CaptureSession{}, errors.New("another run/gNB owns this source; close it explicitly before starting a different run")
	}
	if m.active == nil {
		dir := filepath.Join(m.cfg.ArtifactRoot, run)
		// Existing directories are never reused, even after a worker restart.
		if err = os.Mkdir(dir, m.cfg.artifactDirectoryMode()); err != nil {
			m.mu.Unlock()
			return CaptureSession{}, fmt.Errorf("create unique capture run: %w", err)
		}
		m.active = &captureRuntime{dir: dir, session: CaptureSession{SchemaVersion: CaptureSessionSchemaVersion, RunID: run, GNBID: gnb, Status: "idle", StartedAt: time.Now().UTC(), CaptureConfigSHA256: m.configDigest, Streams: []CaptureStream{}, Artifacts: []Artifact{}}}
		for _, stream := range m.cfg.Streams {
			m.active.session.Streams = append(m.active.session.Streams, CaptureStream{Name: stream.Name, OutputName: stream.OutputName, Status: "idle"})
		}
	}
	rt := m.active
	// Validate the complete selection before changing any process.
	for _, stream := range selected {
		entry := streamState(rt, stream.Name)
		if entry.Status == "running" || entry.Status == "starting" || entry.Status == "stopping" {
			state := entry.Status
			m.mu.Unlock()
			return CaptureSession{}, fmt.Errorf("stream %s is already %s; refresh state", stream.Name, state)
		}
	}
	if err = m.persistLocked(rt); err != nil {
		m.mu.Unlock()
		return CaptureSession{}, err
	}
	m.mu.Unlock()

	started := []*captureProcess{}
	for _, stream := range selected {
		m.mu.Lock()
		entry := streamState(rt, stream.Name)
		entry.Generation++
		now := time.Now().UTC()
		entry.StartedAt, entry.EndedAt, entry.Error, entry.PID = &now, nil, "", 0
		// A new ring prefix prevents re-enable from truncating an earlier segment.
		stream.OutputName = fmt.Sprintf("%s_epoch%06d.pcapng", strings.TrimSuffix(stream.OutputName, ".pcapng"), entry.Generation)
		entry.OutputName, entry.Status = stream.OutputName, "starting"
		err = m.persistLocked(rt)
		var proc *captureProcess
		if err == nil {
			proc, err = m.startStream(rt, stream)
		}
		if err == nil {
			entry.Status, entry.PID = "running", proc.cmd.Process.Pid
			retained := rt.procs[:0]
			for _, previous := range rt.procs {
				if previous.stream.Name != stream.Name {
					retained = append(retained, previous)
				}
			}
			rt.procs = retained
			rt.procs = append(rt.procs, proc)
			started = append(started, proc)
			m.beginWait(rt, proc)
		} else {
			entry.Status, entry.Error, entry.EndedAt = "exited", err.Error(), &now
		}
		m.recomputeLocked(rt)
		saveErr := m.persistLocked(rt)
		m.mu.Unlock()
		err = errors.Join(err, saveErr)
		if err != nil {
			// Roll back only processes started by THIS operation, never other streams.
			rollbackErr := m.stopProcesses(rt, started)
			m.mu.Lock()
			rt.session.Error = errors.Join(err, rollbackErr).Error()
			m.recomputeLocked(rt)
			saveErr = m.persistLocked(rt)
			result := cloneSession(rt.session)
			m.mu.Unlock()
			return result, errors.Join(err, rollbackErr, saveErr)
		}
	}
	m.mu.RLock()
	result := cloneSession(rt.session)
	m.mu.RUnlock()
	return result, nil
}

// StopStreams stops only the named streams. An idle run remains open so another
// enable uses a new generation in that run. Closing a run is a separate action.
func (m *Manager) StopStreams(run, gnb string, names []string) (CaptureSession, error) {
	if _, err := m.selectedStreams(names); err != nil {
		return CaptureSession{}, err
	}
	return m.stopSelection(run, gnb, "aborted", names, false, nil)
}

func (m *Manager) CloseRun(run, gnb, status string) (CaptureSession, error) {
	return m.stopSelection(run, gnb, status, nil, true, nil)
}

func (m *Manager) stopSelection(run, gnb, status string, names []string, closeRun bool, revision *uint64) (CaptureSession, error) {
	if !closeRun {
		if _, err := m.selectedStreams(names); err != nil {
			return CaptureSession{}, err
		}
	}
	if !namePattern.MatchString(run) {
		return CaptureSession{}, errors.New("explicit run_id required; refresh before stopping")
	}
	if status != "passed" && status != "failed" && status != "aborted" {
		return CaptureSession{}, errors.New("capture terminal status must be passed, failed, or aborted")
	}
	if m.useWorker() {
		scope := "streams"
		if closeRun {
			scope = "source"
		}
		return m.workerSession("stop", run, gnb, status, scope, names, revision)
	}
	if !m.controlMu.TryLock() {
		return CaptureSession{}, errors.New("capture lifecycle busy; refresh state before retrying")
	}
	defer m.controlMu.Unlock()
	m.mu.Lock()
	if !m.revisionMatchesLocked(revision) {
		m.mu.Unlock()
		return CaptureSession{}, errors.New("capture revision changed; refresh owner state before retrying")
	}
	rt := m.active
	if rt == nil || rt.session.RunID != run || (gnb != "" && rt.session.GNBID != gnb) {
		m.mu.Unlock()
		return CaptureSession{}, errors.New("run/gNB does not match the open capture session")
	}
	targets := map[string]bool{}
	for _, name := range names {
		targets[name] = true
	}
	procs := []*captureProcess{}
	for _, proc := range rt.procs {
		entry := streamState(rt, proc.stream.Name)
		if (closeRun || targets[proc.stream.Name]) && entry.OutputName == proc.stream.OutputName {
			procs = append(procs, proc)
		}
	}
	m.mu.Unlock()
	stopErr := m.stopProcesses(rt, procs)
	m.mu.Lock()
	// Hash only closed streams; another stream in this run may still append/rotate.
	artifacts, artifactErr := m.collectClosedArtifacts(rt)
	rt.session.Artifacts = artifacts
	if closeRun {
		ended := time.Now().UTC()
		rt.session.EndedAt, rt.session.Status = &ended, status
	} else {
		m.recomputeLocked(rt)
	}
	if err := errors.Join(stopErr, artifactErr); err != nil {
		rt.session.Error = err.Error()
		if closeRun {
			rt.session.Status = "failed"
		}
	}
	saveErr := m.persistLocked(rt)
	final := cloneSession(rt.session)
	if closeRun {
		m.latest, m.active = &final, nil
	}
	m.mu.Unlock()
	return final, errors.Join(stopErr, artifactErr, saveErr)
}

func streamState(rt *captureRuntime, name string) *CaptureStream {
	for i := range rt.session.Streams {
		if rt.session.Streams[i].Name == name {
			return &rt.session.Streams[i]
		}
	}
	return nil // Only validated configured names are passed by the lifecycle.
}

func (m *Manager) recomputeLocked(rt *captureRuntime) {
	rt.session.Status = "idle"
	for _, stream := range rt.session.Streams {
		if stream.Status == "exited" || stream.Error != "" {
			rt.session.Status = "degraded"
			return
		}
		if stream.Status == "running" || stream.Status == "starting" || stream.Status == "stopping" {
			rt.session.Status = "running"
		}
	}
}

func (m *Manager) persistLocked(rt *captureRuntime) error {
	rt.session.Revision++
	if err := writeSession(rt.dir, rt.session, m.cfg.metadataFileMode()); err != nil {
		rt.session.Error = err.Error()
		return err
	}
	return nil
}

func (m *Manager) revisionMatchesLocked(expected *uint64) bool {
	if expected == nil {
		return true
	} // In-process lifecycle caller, never HTTP.
	current := uint64(0)
	if m.active != nil {
		current = m.active.session.Revision
	}
	return current == *expected
}

func (m *Manager) stopProcesses(rt *captureRuntime, procs []*captureProcess) error {
	m.mu.Lock()
	for _, proc := range procs {
		entry := streamState(rt, proc.stream.Name)
		select {
		case <-proc.done:
			if !proc.stopping && entry.OutputName == proc.stream.OutputName && entry.Status != "exited" {
				entry.Status = "exited"
				entry.Error = "capture process exited before the stop request: " + strings.TrimSpace(proc.stderr.String())
			}
		default:
		}
		proc.stopping = true
		if entry.OutputName == proc.stream.OutputName && entry.Status == "running" {
			entry.Status = "stopping"
		}
	}
	m.mu.Unlock()
	for _, proc := range procs {
		select {
		case <-proc.done:
		default:
			_ = proc.cmd.Process.Signal(os.Interrupt)
		}
	}
	deadline := time.Now().Add(m.cfg.StopTimeout)
	var errs []error
	for _, proc := range procs {
		var stopErr error
		// Test completion before the deadline so already-finished processes do not
		// acquire a spurious timeout when another stream consumed the grace period.
		select {
		case <-proc.done:
		default:
			timer := time.NewTimer(max(time.Until(deadline), 0))
			select {
			case <-proc.done:
				timer.Stop()
			case <-timer.C:
				_ = proc.cmd.Process.Kill()
				<-proc.done
				stopErr = errors.New("stop timeout exceeded; capture process killed")
			}
		}
		if proc.err != nil && !expectedStopError(proc.err) {
			stopErr = errors.Join(stopErr, proc.err)
		}
		m.mu.Lock()
		entry := streamState(rt, proc.stream.Name)
		if entry.OutputName == proc.stream.OutputName {
			now := time.Now().UTC()
			entry.PID, entry.EndedAt = 0, &now
			if entry.Status != "exited" {
				entry.Status = "stopped"
			}
			if stopErr != nil {
				entry.Status, entry.Error = "exited", stopErr.Error()
			}
		}
		m.mu.Unlock()
		if stopErr != nil {
			errs = append(errs, fmt.Errorf("%s: %w", proc.stream.Name, stopErr))
		}
	}
	return errors.Join(errs...)
}

func (m *Manager) collectClosedArtifacts(rt *captureRuntime) ([]Artifact, error) {
	// Only owner-confirmed closed files are hashed. Other files may still rotate.
	snapshot := writerSnapshot(rt)
	closed := []Artifact{}
	entries, err := os.ReadDir(rt.dir)
	if err != nil {
		return nil, err
	}
	for _, file := range entries {
		for _, stream := range m.cfg.Streams {
			if !streamFile(file.Name(), stream.OutputName) || fileDeleteBlock(snapshot, stream.Name, file.Name()) != "" {
				continue
			}
			filename := filepath.Join(rt.dir, file.Name())
			digest, err := fileSHA256(filename)
			if err != nil {
				if os.IsNotExist(err) {
					continue
				} // Another running stream's retention.
				return closed, err
			}
			info, err := file.Info()
			if err != nil {
				if os.IsNotExist(err) {
					continue
				}
				return closed, err
			}
			closed = append(closed, Artifact{Name: fmt.Sprintf("capture-%d", len(closed)+1), Kind: "pcapng", Path: filename, SHA256: digest, SizeBytes: info.Size(), MediaType: "application/vnd.tcpdump.pcap"})
		}
	}
	sort.Slice(closed, func(i, j int) bool { return closed[i].Path < closed[j].Path })
	return closed, nil
}

func captureGrowing(session CaptureSession, name, file string) bool {
	if session.EndedAt != nil || (session.Status != "running" && session.Status != "degraded") {
		return false
	}
	for _, stream := range session.Streams {
		if stream.Name == name && stream.WriterError == "" && (stream.Status == "running" || stream.Status == "stopping") && file == stream.CurrentFile {
			return true
		}
	}
	return false
}
