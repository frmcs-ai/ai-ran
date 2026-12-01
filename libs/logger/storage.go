// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package logger

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Storage is a local operational contract, not an on-air protocol operation.
// Only the owning writer may rotate/delete its files. No arbitrary path API.
type StoredLog struct {
	Name     string    `json:"name"`
	Bytes    int64     `json:"bytes"`
	Modified time.Time `json:"modified"`
	Active   bool      `json:"active"`
	Version  string    `json:"version"`
	// Kind is "active" (the writer's file), "rotated" (a numbered backup),
	// "archive" (a file kept by Start fresh log) or "recovery" (a deleted
	// file held under its receipt). Only "recovery" entries can be brought
	// back; any closed kind can be purged.
	Kind string `json:"kind"`
}

const (
	KindActive   = "active"
	KindRotated  = "rotated"
	KindArchive  = "archive"
	KindRecovery = "recovery"
)

type LogFilePage struct {
	Path   string      `json:"path"`
	Active StoredLog   `json:"active"`
	Files  []StoredLog `json:"files"`
	Next   string      `json:"next"`
}

var savedLogName = regexp.MustCompile(`^[0-9a-f]{32}\.log$`)

func storageID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
func regularLog(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("log must be a regular non-symlink file")
	}
	return info, nil
}
func (s *FileSink) storageRoot() (string, error) {
	if s == nil || s.file == nil {
		return "", errors.New("file logging unavailable")
	}
	abs, err := filepath.Abs(s.cfg.Path)
	if err != nil {
		return "", err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return "", err
	}
	if parent != filepath.Dir(abs) {
		return "", errors.New("log directory must not traverse symlinks")
	}
	info, err := regularLog(abs)
	if err != nil {
		return "", err
	}
	opened, err := s.file.Stat()
	if err != nil {
		return "", err
	}
	if !os.SameFile(info, opened) {
		return "", errors.New("active log was replaced outside its owner")
	}
	return abs + ".storage", nil
}
func privateLogDir(path string) error {
	if err := os.Mkdir(path, ownerLogDirectoryMode); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm() != ownerLogDirectoryMode {
		return errors.New("log storage directory is not an owned directory")
	}
	return nil
}
func logVersion(name string, info os.FileInfo) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%d:%v", name, info.Size(), info.ModTime().UnixNano(), info.Sys())))
	return hex.EncodeToString(sum[:])
}
func (s *FileSink) storedLog(name, path string, active bool) (StoredLog, error) {
	info, err := regularLog(path)
	if err != nil {
		return StoredLog{}, err
	}
	version := logVersion(name, info)
	kind := KindRotated
	switch {
	case active:
		version = fmt.Sprintf("active-%d", s.generation)
		kind = KindActive
	case strings.HasPrefix(name, "archive/"):
		kind = KindArchive
	case strings.HasPrefix(name, "deleted/"):
		kind = KindRecovery
	}
	return StoredLog{Name: name, Bytes: info.Size(), Modified: info.ModTime().UTC(), Active: active, Version: version, Kind: kind}, nil
}

var receiptName = regexp.MustCompile(`^[0-9a-f]{32}$`)

// closedLogPath resolves the on-disk path of one closed entry named as the
// page lists it: a numbered backup next to the writer, "archive/<id>.log"
// under the storage root, or "deleted/<id>" (its content.log under the
// recovery receipt). Anything else is refused; no path comes from the caller.
func (s *FileSink) closedLogPath(root, name string) (string, string, error) {
	base := filepath.Base(s.cfg.Path)
	ownedDir := func(dir string) error {
		if info, e := os.Lstat(dir); e != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("log storage directory unavailable")
		}
		return nil
	}
	switch {
	case strings.HasPrefix(name, "archive/") && savedLogName.MatchString(strings.TrimPrefix(name, "archive/")):
		if err := ownedDir(root); err != nil {
			return "", "", err
		}
		return filepath.Join(root, strings.TrimPrefix(name, "archive/")), KindArchive, nil
	case strings.HasPrefix(name, "deleted/") && receiptName.MatchString(strings.TrimPrefix(name, "deleted/")):
		receipt := filepath.Join(root, "deleted", strings.TrimPrefix(name, "deleted/"))
		if err := ownedDir(root); err != nil {
			return "", "", err
		}
		if err := ownedDir(filepath.Join(root, "deleted")); err != nil {
			return "", "", err
		}
		if err := ownedDir(receipt); err != nil {
			return "", "", err
		}
		return filepath.Join(receipt, "content.log"), KindRecovery, nil
	case regexp.MustCompile(`^` + regexp.QuoteMeta(base) + `\.[1-9][0-9]*$`).MatchString(name):
		return filepath.Join(filepath.Dir(s.cfg.Path), name), KindRotated, nil
	}
	return "", "", errors.New("only exact closed log files may be selected")
}

// LogFiles returns a bounded page: the numeric rotation files, the explicit
// archives, and the recovery receipts of deleted files (so they can be
// purged). Audit records and sibling component files are excluded.
func (s *FileSink) LogFiles(after string, limit int) (LogFilePage, error) {
	if s == nil {
		return LogFilePage{}, errors.New("file logging unavailable")
	}
	if limit < 1 {
		return LogFilePage{}, errors.New("file page limit must be greater than zero")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	root, err := s.storageRoot()
	if err != nil {
		return LogFilePage{}, err
	}
	base := filepath.Base(s.cfg.Path)
	paths := map[string]string{base: s.cfg.Path}
	entries, err := os.ReadDir(filepath.Dir(s.cfg.Path))
	if err != nil {
		return LogFilePage{}, err
	}
	pattern := regexp.MustCompile(`^` + regexp.QuoteMeta(base) + `\.[1-9][0-9]*$`)
	for _, e := range entries {
		if pattern.MatchString(e.Name()) {
			paths[e.Name()] = filepath.Join(filepath.Dir(s.cfg.Path), e.Name())
		}
	}
	if info, e := os.Lstat(root); e == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return LogFilePage{}, errors.New("unsafe log storage directory")
		}
		archived, e := os.ReadDir(root)
		if e != nil {
			return LogFilePage{}, e
		}
		for _, f := range archived {
			if savedLogName.MatchString(f.Name()) {
				paths["archive/"+f.Name()] = filepath.Join(root, f.Name())
			}
		}
		deleted := filepath.Join(root, "deleted")
		if info, e := os.Lstat(deleted); e == nil {
			if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return LogFilePage{}, errors.New("unsafe log recovery directory")
			}
			receipts, e := os.ReadDir(deleted)
			if e != nil {
				return LogFilePage{}, e
			}
			for _, r := range receipts {
				content := filepath.Join(deleted, r.Name(), "content.log")
				if r.IsDir() && receiptName.MatchString(r.Name()) {
					if _, e := regularLog(content); e == nil {
						paths["deleted/"+r.Name()] = content
					}
				}
			}
		} else if !os.IsNotExist(e) {
			return LogFilePage{}, e
		}
	} else if !os.IsNotExist(e) {
		return LogFilePage{}, e
	}
	names := make([]string, 0, len(paths))
	for name := range paths {
		if name > after {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	page := LogFilePage{Path: s.cfg.Path, Files: []StoredLog{}}
	page.Active, err = s.storedLog(base, s.cfg.Path, true)
	if err != nil {
		return LogFilePage{}, err
	}
	for _, name := range names {
		item, err := s.storedLog(name, paths[name], name == base)
		if err != nil {
			return LogFilePage{}, err
		}
		if len(page.Files) == limit {
			page.Next = page.Files[len(page.Files)-1].Name
			break
		}
		page.Files = append(page.Files, item)
	}
	return page, nil
}

// ArchiveCurrent switches the writer to a new file without discarding a backup.
// The expected generation allows appends but rejects a concurrent rotation.
func (s *FileSink) ArchiveCurrent(version string) (string, error) {
	if s == nil {
		return "", errors.New("file logging unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	root, err := s.storageRoot()
	if err != nil {
		return "", err
	}
	if version != fmt.Sprintf("active-%d", s.generation) {
		return "", errors.New("active file rotated; refresh before archiving")
	}
	if err = privateLogDir(root); err != nil {
		return "", err
	}
	id, err := storageID()
	if err != nil {
		return "", err
	}
	archived := filepath.Join(root, id+".log")
	replacement, err := os.CreateTemp(filepath.Dir(s.cfg.Path), ".log-next-")
	if err != nil {
		return "", err
	}
	tmp := replacement.Name()
	defer os.Remove(tmp)
	if err = replacement.Close(); err != nil {
		return "", err
	}
	if err = s.file.Sync(); err != nil {
		return "", err
	}
	if err = s.file.Close(); err != nil {
		return "", err
	}
	s.file = nil
	reopen := func() error {
		var e error
		s.file, e = os.OpenFile(s.cfg.Path, os.O_APPEND|os.O_RDWR, ownerLogFileMode)
		return e
	}
	if err = os.Rename(s.cfg.Path, archived); err != nil {
		return "", errors.Join(err, reopen())
	}
	if err = os.Rename(tmp, s.cfg.Path); err != nil {
		return "", errors.Join(err, os.Rename(archived, s.cfg.Path), reopen())
	}
	if err = reopen(); err != nil {
		return "", err
	}
	s.bytes = 0
	s.generation++
	return "archive/" + id + ".log", nil
}

// DeleteLog moves an exact closed file to a private recovery receipt directory.
// It does not truncate/unlink the active writer or permanently reclaim space.
func (s *FileSink) DeleteLog(name, version string) (string, error) {
	if s == nil {
		return "", errors.New("file logging unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	root, err := s.storageRoot()
	if err != nil {
		return "", err
	}
	source, kind, err := s.closedLogPath(root, name)
	if err != nil {
		return "", err
	}
	if kind == KindRecovery {
		return "", errors.New("a recovered file is already in recovery storage; purge it to remove it")
	}
	info, err := regularLog(source)
	if err != nil {
		return "", err
	}
	active, err := s.file.Stat()
	if err != nil {
		return "", err
	}
	if os.SameFile(info, active) {
		return "", errors.New("active log cannot be deleted")
	}
	if version == "" || version != logVersion(name, info) {
		return "", errors.New("file changed; refresh before deleting")
	}
	if err = privateLogDir(root); err != nil {
		return "", err
	}
	deleted := filepath.Join(root, "deleted")
	if err = privateLogDir(deleted); err != nil {
		return "", err
	}
	id, err := storageID()
	if err != nil {
		return "", err
	}
	receipt := filepath.Join(deleted, id)
	if err = os.Mkdir(receipt, ownerLogDirectoryMode); err != nil {
		return "", err
	}
	metadata := struct {
		Name, Version string
		Bytes         int64
		At            time.Time
	}{name, version, info.Size(), time.Now().UTC()}
	raw, _ := json.MarshalIndent(metadata, "", "  ")
	if err = os.WriteFile(filepath.Join(receipt, "receipt.json"), raw, ownerLogFileMode); err != nil {
		return "", err
	}
	if err = os.Rename(source, filepath.Join(receipt, "content.log")); err != nil {
		return "", err
	}
	return receipt, nil
}

// PurgeLog permanently removes one exact closed entry and reclaims its
// space: a numbered backup, an archive, or a recovery receipt (content and
// receipt record together). There is no way back; the audit record is the
// only trace. The active writer is never a candidate, and the version must
// match what the page showed.
func (s *FileSink) PurgeLog(name, version string) (string, error) {
	if s == nil {
		return "", errors.New("file logging unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	root, err := s.storageRoot()
	if err != nil {
		return "", err
	}
	source, kind, err := s.closedLogPath(root, name)
	if err != nil {
		return "", err
	}
	info, err := regularLog(source)
	if err != nil {
		return "", err
	}
	active, err := s.file.Stat()
	if err != nil {
		return "", err
	}
	if os.SameFile(info, active) {
		return "", errors.New("active log cannot be purged")
	}
	if version == "" || version != logVersion(name, info) {
		return "", errors.New("file changed; refresh before purging")
	}
	if kind == KindRecovery {
		receipt := filepath.Dir(source)
		if err = os.Remove(source); err != nil {
			return "", err
		}
		if err = os.Remove(filepath.Join(receipt, "receipt.json")); err != nil && !os.IsNotExist(err) {
			return "", err
		}
		if err = os.Remove(receipt); err != nil {
			return "", err
		}
	} else if err = os.Remove(source); err != nil {
		return "", err
	}
	return fmt.Sprintf("purged %s (%d bytes, %s)", name, info.Size(), kind), nil
}
