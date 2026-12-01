//go:build linux

// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package hostinstall

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func configureProcessGroup(cmd *exec.Cmd, timeout time.Duration) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return os.ErrProcessDone
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	// Bound inherited output pipes as well as the parent. A forced package
	// cancellation is a failed/possibly partial transaction, never auto-repaired.
	cmd.WaitDelay = timeout
	return nil
}

func fileOwner(info os.FileInfo) (int, int, error) {
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, errors.New("file ownership unavailable")
	}
	return int(s.Uid), int(s.Gid), nil
}

// Walk from / with openat(O_NOFOLLOW). All subsequent writes use the held
// parent directory descriptor, so a symlink/rename race cannot redirect a
// privileged installer write through a component-owned directory.
func openDirectory(path string) (int, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return -1, errors.New("directory must be canonical absolute")
	}
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if part == "" {
			continue
		}
		next, err := unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		unix.Close(fd)
		if err != nil {
			return -1, err
		}
		fd = next
	}
	return fd, nil
}

func createDirectory(path string, owner Owner) error {
	parent, err := openDirectory(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer unix.Close(parent)
	name := filepath.Base(path)
	m, err := mode(owner.Mode)
	if err != nil {
		return err
	}
	if err := unix.Mkdirat(parent, name, 0700); err != nil {
		return err
	}
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if err := unix.Fchown(fd, *owner.UID, *owner.GID); err != nil {
		return err
	}
	if err := unix.Fchmod(fd, uint32(m)); err != nil {
		return err
	}
	return unix.Fsync(parent)
}

func publishExclusive(path string, body []byte, owner Owner) error {
	parent, err := openDirectory(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer unix.Close(parent)
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	tmp := ".host-install-" + hex.EncodeToString(random[:])
	fd, err := unix.Openat(parent, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), tmp)
	defer f.Close()
	defer unix.Unlinkat(parent, tmp, 0)
	if _, err := f.Write(body); err != nil {
		return err
	}
	if err := f.Chown(*owner.UID, *owner.GID); err != nil {
		return err
	}
	m, err := mode(owner.Mode)
	if err != nil {
		return err
	}
	if err := f.Chmod(m); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	// linkat is atomic and never overwrites an existing destination. A crash
	// can leave only a private temporary file, never a partially published file.
	if err := unix.Linkat(parent, tmp, parent, filepath.Base(path), 0); err != nil {
		return err
	}
	return unix.Fsync(parent)
}

func ensurePrivateDirectory(path string) error {
	if err := trustedAncestors(path); err != nil {
		return err
	}
	status, detail := inspectTarget(path, rootOwner(), true)
	if status == "blocked" {
		return errors.New(detail)
	}
	if status == "present" {
		return nil
	}
	// Only dedicated installer work/receipt directories use parent creation;
	// application paths must all be explicitly declared in the manifest.
	if _, err := os.Lstat(filepath.Dir(path)); errors.Is(err, os.ErrNotExist) {
		if err := ensurePrivateDirectory(filepath.Dir(path)); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	return createDirectory(path, rootOwner())
}
func acquireLock(workRoot string) (func(), error) {
	if os.Geteuid() != 0 {
		return nil, errors.New("installation operations require root")
	}
	if err := ensurePrivateDirectory(workRoot); err != nil {
		return nil, err
	}
	parent, err := openDirectory(workRoot)
	if err != nil {
		return nil, err
	}
	defer unix.Close(parent)
	fd, err := unix.Openat(parent, "installer.lock", unix.O_RDWR|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil || stat.Uid != 0 || stat.Mode&0777 != 0600 || stat.Mode&unix.S_IFMT != unix.S_IFREG {
		unix.Close(fd)
		return nil, errors.New("installer lock is not a private root-owned regular file")
	}
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("another host installation is active: %w", err)
	}
	return func() { _ = unix.Flock(fd, unix.LOCK_UN); _ = unix.Close(fd) }, nil
}

// Debian's fixed service-start policy API. Refuse an existing policy rather
// than replacing it. The caller records package failures; no package rollback
// or silent service-start fallback is attempted.
func blockPackageServiceStarts() (func() error, error) {
	const path = "/usr/sbin/policy-rc.d"
	owner := rootOwner()
	owner.Mode = "0755"
	body := []byte("#!/bin/sh\nexit 101\n")
	if err := publishExclusive(path, body, owner); err != nil {
		return nil, fmt.Errorf("cannot install temporary service-start guard; an existing policy must be reviewed explicitly: %w", err)
	}
	return func() error {
		actual, err := readRegular(path, int64(len(body)))
		if err != nil || string(actual) != string(body) {
			return errors.New("service-start guard changed; not removing it")
		}
		parent, err := openDirectory(filepath.Dir(path))
		if err != nil {
			return err
		}
		defer unix.Close(parent)
		return unix.Unlinkat(parent, filepath.Base(path), 0)
	}, nil
}
