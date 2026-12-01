// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package runobs

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Deletion is a local evidence-management operation, not a protocol procedure.
// It never stops capture and never deletes the opposite endpoint's observation.
type DeleteFileRequest struct {
	RunID   string `json:"run_id"`
	GNBID   string `json:"gnb_id"`
	Stream  string `json:"stream"`
	Capture string `json:"capture"`
	Version string `json:"file_version"`
}
type DeleteFileResult struct {
	DeleteFileRequest
	DeletedAt  time.Time `json:"deleted_at"`
	RecoveryID string    `json:"recovery_id"`
	SHA256     string    `json:"sha256"`
	Bytes      int64     `json:"bytes"`
}

func fileVersion(info os.FileInfo) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%d", info.Name(), info.Size(), info.ModTime().UnixNano())))
	return hex.EncodeToString(sum[:])
}

func fileDeleteBlock(session CaptureSession, stream, file string) string {
	if session.Status == "unavailable" || session.Status == "interrupted" || session.Status == "starting" || session.Status == "stopping" {
		return "Capture ownership is uncertain; reconcile the owner before deletion"
	}
	for _, s := range session.Streams {
		if s.Name == stream && streamFile(file, s.OutputName) && (s.PID != 0 || s.Status == "running" || s.Status == "starting" || s.Status == "stopping" || s.Status == "interrupted") {
			if s.WriterError != "" {
				return "Capture writer state uncertain: " + s.WriterError
			}
			if s.CurrentFile == file {
				return "Current writing file is protected"
			}
			for _, closed := range s.ClosedFiles {
				if closed == file {
					return ""
				}
			}
			return "Waiting for source-owned file-close confirmation; refresh before deletion"
		}
	}
	return ""
}

func storageDeleteBlock(session CaptureSession, stream, file, policy string) string {
	// Decode-policy compatibility is not storage authority. A terminal recording
	// is still owned by this source/root after decoder or capture policy changes.
	terminal := session.EndedAt != nil && (session.Status == "passed" || session.Status == "failed" || session.Status == "aborted")
	if session.CaptureConfigSHA256 != policy && !terminal {
		return "Open capture policy differs; reconcile the owner before deletion"
	}
	return fileDeleteBlock(session, stream, file)
}

func (m *Manager) DeleteFile(q DeleteFileRequest) (DeleteFileResult, error) {
	result := DeleteFileResult{DeleteFileRequest: q}
	stream, ok := m.stream(q.Stream)
	if !ok || !namePattern.MatchString(q.RunID) || q.GNBID == "" || strings.TrimSpace(q.GNBID) != q.GNBID || !streamFile(q.Capture, stream.OutputName) || len(q.Version) != 64 {
		return result, errors.New("explicit run, gNB, configured stream, filename and file version required")
	}
	if _, err := hex.DecodeString(q.Version); err != nil {
		return result, errors.New("invalid file version")
	}
	if m.useWorker() {
		raw, err := m.workerExchange("delete-file", url.Values{"run_id": {q.RunID}, "gnb_id": {q.GNBID}, "stream": {q.Stream}, "capture": {q.Capture}, "file_version": {q.Version}})
		if err != nil {
			return result, err
		}
		if err = json.Unmarshal(raw, &result); err != nil {
			return result, err
		}
		if result.DeleteFileRequest != q || result.RecoveryID == "" {
			return result, errors.New("capture owner returned an invalid deletion receipt")
		}
		return result, nil
	}
	if !m.cfg.Enabled {
		return result, errors.New("capture disabled by local policy")
	}
	if !m.controlMu.TryLock() {
		return result, errors.New("capture lifecycle busy; refresh before retrying")
	}
	defer m.controlMu.Unlock()
	session, err := m.readSession(q.RunID)
	if err != nil {
		return result, err
	}
	if session.GNBID != q.GNBID {
		return result, errors.New("capture gNB differs from selected owner")
	}
	if reason := storageDeleteBlock(session, q.Stream, q.Capture, m.configDigest); reason != "" {
		return result, errors.New(reason)
	}
	dir, err := m.runDirectory(q.RunID)
	if err != nil {
		return result, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return result, err
	}
	defer root.Close()
	info, err := root.Lstat(q.Capture)
	if err != nil {
		return result, err
	}
	if !info.Mode().IsRegular() || fileVersion(info) != q.Version {
		return result, errors.New("file changed or is not a regular capture; refresh before deletion")
	}
	// Only a closed file may be moved. Active-generation segments require the
	// owner's close-write notification; older generations cannot be reopened by
	// StartStreams, which uses a fresh prefix. Rotation can still remove a closed
	// file through ordinary retention; identity is rechecked after hashing.
	result.SHA256, err = fileSHA256(filepath.Join(dir, q.Capture))
	if err != nil {
		return result, err
	}
	after, err := root.Lstat(q.Capture)
	if err != nil || !os.SameFile(info, after) || fileVersion(after) != q.Version {
		return result, errors.New("file changed while preparing deletion")
	}
	current, err := m.readSession(q.RunID)
	if err != nil {
		return result, err
	}
	if reason := storageDeleteBlock(current, q.Stream, q.Capture, m.configDigest); reason != "" {
		return result, errors.New(reason)
	}
	if err = root.Mkdir(".deleted", m.cfg.artifactDirectoryMode()); err != nil && !os.IsExist(err) {
		return result, err
	}
	trash, err := root.Lstat(".deleted")
	if err != nil || !trash.IsDir() || trash.Mode()&os.ModeSymlink != 0 || trash.Mode().Perm() != m.cfg.artifactDirectoryMode() {
		return result, errors.New("unsafe capture recovery directory")
	}
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return result, err
	}
	result.RecoveryID = hex.EncodeToString(nonce[:])
	result.DeletedAt = time.Now().UTC()
	result.Bytes = info.Size()
	recovery := filepath.Join(".deleted", result.RecoveryID)
	if err = root.Mkdir(recovery, m.cfg.artifactDirectoryMode()); err != nil {
		return result, err
	}
	// Write recovery metadata before moving evidence. No overwrite or recursive
	// removal; failure preserves the original or the exact recoverable copy.
	receipt, err := root.OpenFile(filepath.Join(recovery, "receipt.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, m.cfg.metadataFileMode())
	if err != nil {
		return result, err
	}
	err = json.NewEncoder(receipt).Encode(result)
	err = errors.Join(err, receipt.Sync(), receipt.Close())
	if err != nil {
		return result, err
	}
	target := filepath.Join(recovery, q.Capture)
	if err = root.Rename(q.Capture, target); err != nil {
		return result, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active != nil && m.active.session.RunID == q.RunID {
		session = cloneSession(m.active.session)
	}
	kept := []Artifact{}
	for _, artifact := range session.Artifacts {
		if artifact.Path != filepath.Join(dir, q.Capture) {
			kept = append(kept, artifact)
		}
	}
	session.Artifacts = kept
	session.Revision++
	if err = writeSession(dir, session, m.cfg.metadataFileMode()); err != nil {
		return result, errors.Join(err, root.Rename(target, q.Capture))
	}
	if m.active != nil && m.active.session.RunID == q.RunID {
		m.active.session = session
	}
	if m.latest != nil && m.latest.RunID == q.RunID {
		m.latest = &session
	}
	return result, nil
}

func (m *Manager) handleDeleteFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "file deletion accepts body arguments only", 400)
		return
	}
	if !m.parseForm(w, r) {
		return
	}
	allowed := map[string]bool{"run_id": true, "gnb_id": true, "stream": true, "capture": true, "file_version": true}
	if len(r.PostForm) != len(allowed) {
		http.Error(w, "exact file deletion fields required", 400)
		return
	}
	for key, values := range r.PostForm {
		if !allowed[key] || len(values) != 1 {
			http.Error(w, "unknown/repeated file deletion field", 400)
			return
		}
	}
	q := DeleteFileRequest{r.PostForm.Get("run_id"), r.PostForm.Get("gnb_id"), r.PostForm.Get("stream"), r.PostForm.Get("capture"), r.PostForm.Get("file_version")}
	if scope := r.Header.Get("X-MMT-Capture-GNB"); scope != "" && scope != q.GNBID {
		http.Error(w, "capture scope must match the selected gNB", 403)
		return
	}
	result, err := m.DeleteFile(q)
	if err != nil {
		http.Error(w, err.Error(), 409)
		return
	}
	writeCaptureJSON(w, result)
}
