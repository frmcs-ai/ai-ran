// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package logger

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// docs/log-storage.md requires component log evidence to remain source-local
	// and available remotely only through the authorized component API. These
	// are security invariants, not tunable deployment retention policy.
	ownerLogDirectoryMode os.FileMode = 0o700
	ownerLogFileMode      os.FileMode = 0o600
)

// FileLogConfig configures a per-binary rotating log file. When
// Path is non-empty, libs/logger.New() opens a rotating writer at
// that path and emits each record into it in addition to stderr.
//
// Convention: /var/log/gnb/<binary>/<binary>.log (e.g.
// /var/log/gnb/ocu-cp/ocu-cp.log). Each binary's main.go sets
// this up at boot; the dashboard's /logs page can then surface
// the current file path so operators can `tail -f` it.
type FileLogConfig struct {
	// Path is the active log file. Empty disables file logging.
	Path string
	// MaxBytes — required positive rotation threshold when Path is set.
	MaxBytes int64
	// MaxBackups — required positive retained-file count when Path is set;
	// -1 keeps everything (use with logrotate).
	MaxBackups int
	// JSON — when true, the file sink writes JSON-structured
	// records (good for log aggregators); otherwise text.
	JSON bool
}

// FileSink represents the opened rotating file. Returned by
// New() so the caller can expose Path/Clear to a dashboard.
type FileSink struct {
	cfg        FileLogConfig
	mu         sync.Mutex
	file       *os.File
	bytes      int64
	generation uint64
}

// Path returns the active log file path.
func (s *FileSink) Path() string {
	if s == nil {
		return ""
	}
	return s.cfg.Path
}

// Size returns the current size of the active file in bytes.
func (s *FileSink) Size() int64 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bytes
}

// Clear truncates the active log file. Rotated backups are left
// alone — operators delete them with logrotate or manually. Safe
// to call concurrently with Write.
func (s *FileSink) Clear() error {
	if s == nil {
		return errors.New("file sink not configured")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file == nil {
		return errors.New("file not open")
	}
	if err := s.file.Close(); err != nil {
		return err
	}
	s.file = nil
	f, err := os.OpenFile(s.cfg.Path, os.O_APPEND|os.O_CREATE|os.O_TRUNC|os.O_RDWR, ownerLogFileMode)
	if err != nil {
		return err
	}
	s.file = f
	s.bytes = 0
	return nil
}

// Close flushes and closes the file. main.go's defer.
func (s *FileSink) Close() error {
	if s == nil || s.file == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.file.Close()
	s.file = nil
	return err
}

func (s *FileSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file == nil {
		return 0, errors.New("file not open")
	}
	// Rotate if we would exceed the max size.
	if max := s.cfg.MaxBytes; max > 0 && s.bytes+int64(len(p)) > max {
		if err := s.rotateLocked(); err != nil {
			return 0, err
		}
	}
	n, err := s.file.Write(p)
	s.bytes += int64(n)
	return n, err
}

func (s *FileSink) rotateLocked() error {
	s.generation++
	if err := s.file.Close(); err != nil {
		return err
	}
	// Shift backups: foo.log.4 → foo.log.5, …, foo.log → foo.log.1
	keep := s.cfg.MaxBackups
	if keep > 0 {
		for i := keep; i >= 1; i-- {
			src := fmt.Sprintf("%s.%d", s.cfg.Path, i-1)
			if i == 1 {
				src = s.cfg.Path
			}
			dst := fmt.Sprintf("%s.%d", s.cfg.Path, i)
			if _, err := os.Stat(src); err == nil {
				if i == keep {
					_ = os.Remove(dst) // drop the oldest
				}
				_ = os.Rename(src, dst)
			}
		}
	}
	f, err := os.OpenFile(s.cfg.Path, os.O_APPEND|os.O_CREATE|os.O_RDWR, ownerLogFileMode)
	if err != nil {
		return err
	}
	s.file = f
	s.bytes = 0
	return nil
}

// openFileSink ensures the directory exists, opens the file
// O_APPEND, and seeds bytes from the existing size.
func openFileSink(cfg FileLogConfig) (*FileSink, error) {
	if cfg.Path == "" {
		return nil, nil
	}
	dir := filepath.Dir(cfg.Path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, ownerLogDirectoryMode); err != nil {
			return nil, fmt.Errorf("logfile: mkdir %s: %w", dir, err)
		}
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o077 != 0 {
			return nil, fmt.Errorf("logfile: directory %s must be an owner-only non-symlink directory", dir)
		}
	}
	f, err := os.OpenFile(cfg.Path, os.O_APPEND|os.O_CREATE|os.O_RDWR, ownerLogFileMode)
	if err != nil {
		return nil, fmt.Errorf("logfile: open %s: %w", cfg.Path, err)
	}
	st, _ := f.Stat()
	var sz int64
	if st != nil {
		if !st.Mode().IsRegular() || st.Mode().Perm()&0o077 != 0 {
			_ = f.Close()
			return nil, fmt.Errorf("logfile: %s must be an owner-only regular file", cfg.Path)
		}
		sz = st.Size()
	}
	return &FileSink{cfg: cfg, file: f, bytes: sz}, nil
}

// readTail returns the last `lines` lines of the file as a
// string. Used by dashboard /logs pages that want to surface the
// disk file in addition to the in-memory ring.
func (s *FileSink) ReadTail(maxLines int) ([]string, error) {
	if s == nil || s.cfg.Path == "" {
		return nil, nil
	}
	b, err := os.ReadFile(s.cfg.Path)
	if err != nil {
		return nil, err
	}
	all := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if maxLines > 0 && len(all) > maxLines {
		all = all[len(all)-maxLines:]
	}
	return all, nil
}

// silence unused warnings for time when ReadTail isn't called
var _ = time.Now
