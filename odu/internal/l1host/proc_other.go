// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

//go:build !linux

package l1host

import (
	"os"
	"os/exec"
)

// The O-DU runs on Linux; these keep the package buildable for unit tests
// elsewhere. Without process groups only the direct child is signalled.
func setProcessGroup(*exec.Cmd) {}

func terminate(p *os.Process) { _ = p.Signal(os.Interrupt) }

func kill(p *os.Process) { _ = p.Kill() }
