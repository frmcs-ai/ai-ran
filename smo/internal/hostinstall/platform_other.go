//go:build !linux

// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package hostinstall

import (
	"errors"
	"os"
	"os/exec"
	"time"
)

func configureProcessGroup(*exec.Cmd, time.Duration) error {
	return errors.New("Linux installation backend required")
}
func fileOwner(os.FileInfo) (int, int, error) {
	return 0, 0, errors.New("Linux installation backend required")
}
func createDirectory(string, Owner) error { return errors.New("Linux installation backend required") }
func publishExclusive(string, []byte, Owner) error {
	return errors.New("Linux installation backend required")
}
func ensurePrivateDirectory(string) error { return errors.New("Linux installation backend required") }
func acquireLock(string) (func(), error) {
	return nil, errors.New("Linux installation backend required")
}
func blockPackageServiceStarts() (func() error, error) {
	return nil, errors.New("Linux installation backend required")
}
