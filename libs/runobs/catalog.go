// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package runobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type CaptureFile struct {
	Stream        string    `json:"stream"`
	Name          string    `json:"name"`
	Bytes         int64     `json:"bytes"`
	ModifiedAt    time.Time `json:"modified_at"`
	Growing       bool      `json:"growing"`
	Version       string    `json:"file_version"`
	Deletable     bool      `json:"deletable"`
	DeleteBlocked string    `json:"delete_blocked,omitempty"`
}
type SessionView struct {
	RunID         string          `json:"run_id"`
	GNBID         string          `json:"gnb_id"`
	Status        string          `json:"status"`
	StartedAt     time.Time       `json:"started_at"`
	EndedAt       *time.Time      `json:"ended_at,omitempty"`
	Error         string          `json:"error,omitempty"`
	ConfigSHA256  string          `json:"config_sha256"`
	PolicyMatches bool            `json:"policy_matches"`
	Files         []CaptureFile   `json:"files"`
	Streams       []CaptureStream `json:"streams"`
}

func (m *Manager) runDirectory(run string) (string, error) {
	if !namePattern.MatchString(run) {
		return "", errors.New("invalid run ID")
	}
	dir := filepath.Join(m.cfg.ArtifactRoot, run)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("capture run directory unavailable")
	}
	return dir, nil
}
func streamFile(name, output string) bool {
	if filepath.Base(name) != name || strings.ContainsAny(name, "/\\\x00") {
		return false
	}
	base := strings.TrimSuffix(output, ".pcapng")
	return name == output || (strings.HasPrefix(name, base+"_") && strings.HasSuffix(name, ".pcapng"))
}
func (m *Manager) readSession(run string) (CaptureSession, error) {
	if live := m.Snapshot(); live != nil && live.RunID == run {
		return *live, nil
	}
	dir, err := m.runDirectory(run)
	if err != nil {
		return CaptureSession{}, err
	}
	file, err := openRegular(filepath.Join(dir, "capture-session.json"))
	if err != nil {
		return CaptureSession{}, err
	}
	defer file.Close()
	var session CaptureSession
	raw, err := io.ReadAll(io.LimitReader(file, m.cfg.DecodeMaxBytes+1))
	if err != nil || int64(len(raw)) > m.cfg.DecodeMaxBytes {
		return session, errors.New("session manifest exceeds configured read bound")
	}
	if err = json.Unmarshal(raw, &session); err != nil {
		return session, err
	}
	if session.RunID != run || session.SchemaVersion != CaptureSessionSchemaVersion {
		return session, errors.New("invalid session manifest identity")
	}
	if session.Status == "running" || session.Status == "starting" || session.Status == "stopping" || session.Status == "degraded" || session.Status == "idle" {
		session.Status = "interrupted"
		session.Error = "Owning process no longer has an active session; capture status is not live"
		for i := range session.Streams {
			if session.Streams[i].Status == "running" || session.Streams[i].Status == "starting" || session.Streams[i].Status == "stopping" {
				session.Streams[i].Status = "interrupted"
				session.Streams[i].PID = 0
			}
		}
	}
	return session, nil
}
func openRegular(path string) (*os.File, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errors.New("artifact must be a regular non-symlink file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	after, err := f.Stat()
	if err != nil || !os.SameFile(before, after) {
		f.Close()
		return nil, errors.New("artifact changed while opening")
	}
	return f, nil
}
func (m *Manager) capturePath(run string, stream Stream, capture string) (string, error) {
	if !m.cfg.Enabled {
		return "", errors.New("capture is disabled by local policy")
	}
	if !streamFile(capture, stream.OutputName) {
		return "", errors.New("select an explicit artifact belonging to the configured stream")
	}
	dir, err := m.runDirectory(run)
	if err != nil {
		return "", err
	}
	_, err = m.readSession(run)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, capture)
	f, err := openRegular(path)
	if err != nil {
		return "", err
	}
	f.Close()
	return path, nil
}
func (m *Manager) Sessions() ([]SessionView, error) {
	result := []SessionView{}
	if !m.cfg.Enabled {
		return result, nil
	}
	root, err := os.Open(m.cfg.ArtifactRoot)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	entries, err := root.ReadDir(m.cfg.DecodeMaxPackets + 1)
	if err != nil && err != io.EOF {
		return nil, err
	}
	if len(entries) > m.cfg.DecodeMaxPackets {
		return nil, errors.New("session catalog exceeds configured decode_max_packets bound; archive old runs")
	}
	for _, entry := range entries {
		if !entry.IsDir() || !namePattern.MatchString(entry.Name()) {
			continue
		}
		session, err := m.readSession(entry.Name())
		if err != nil {
			return nil, fmt.Errorf("run %s: %w", entry.Name(), err)
		}
		view := SessionView{RunID: session.RunID, GNBID: session.GNBID, Status: session.Status, StartedAt: session.StartedAt, EndedAt: session.EndedAt, Error: session.Error, ConfigSHA256: session.CaptureConfigSHA256, PolicyMatches: session.CaptureConfigSHA256 == m.configDigest, Files: []CaptureFile{}, Streams: session.Streams}
		dir, _ := m.runDirectory(session.RunID)
		folder, err := os.Open(dir)
		if err != nil {
			return nil, err
		}
		files, err := folder.ReadDir(m.cfg.DecodeMaxPackets + 1)
		folder.Close()
		if err != nil && err != io.EOF {
			return nil, err
		}
		if len(files) > m.cfg.DecodeMaxPackets {
			return nil, errors.New("run file catalog exceeds configured decode_max_packets bound")
		}
		for _, file := range files {
			for _, stream := range m.cfg.Streams {
				if !streamFile(file.Name(), stream.OutputName) {
					continue
				}
				info, err := file.Info()
				if err != nil {
					if os.IsNotExist(err) {
						continue
					} // Concurrent rotation/retention.
					return nil, err
				}
				if !info.Mode().IsRegular() {
					continue
				}
				blocked := storageDeleteBlock(session, stream.Name, file.Name(), m.configDigest)
				view.Files = append(view.Files, CaptureFile{Stream: stream.Name, Name: file.Name(), Bytes: info.Size(), ModifiedAt: info.ModTime().UTC(), Growing: captureGrowing(session, stream.Name, file.Name()), Version: fileVersion(info), Deletable: blocked == "", DeleteBlocked: blocked})
			}
		}
		sort.Slice(view.Files, func(i, j int) bool {
			if view.Files[i].Stream != view.Files[j].Stream {
				return view.Files[i].Stream < view.Files[j].Stream
			}
			if !view.Files[i].ModifiedAt.Equal(view.Files[j].ModifiedAt) {
				return view.Files[i].ModifiedAt.After(view.Files[j].ModifiedAt)
			}
			return view.Files[i].Name < view.Files[j].Name
		})
		result = append(result, view)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].StartedAt.After(result[j].StartedAt) })
	return result, nil
}
func (m *Manager) Trace(ctx context.Context, request DecodeRequest) (TraceResult, error) {
	decoded, err := m.Decode(ctx, request)
	if err != nil {
		return TraceResult{}, err
	}
	packets, err := normalizePackets(decoded.PacketJSON, request.RunID, request.Stream, request.Capture)
	if err != nil {
		return TraceResult{}, err
	}
	session, err := m.readSession(request.RunID)
	if err != nil {
		return TraceResult{}, err
	}
	stream, _ := m.stream(request.Stream)
	path, err := m.capturePath(request.RunID, stream, request.Capture)
	if err != nil {
		return TraceResult{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return TraceResult{}, err
	}
	return TraceResult{SchemaVersion: TraceSchemaVersion, RunID: request.RunID, GNBID: session.GNBID, Stream: request.Stream, Capture: request.Capture, CaptureBytes: info.Size(), CaptureGrowing: captureGrowing(session, request.Stream, request.Capture), ConfigSHA256: m.configDigest, PacketLimit: m.cfg.DecodeMaxPackets, Window: "explicit frame window; display filter applied by tshark", Packets: packets, DecoderValidation: decoded.DecoderValidation, DeclaredCoverage: stream.Coverage}, nil
}
