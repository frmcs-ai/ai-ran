// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package deploymentmanager

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// UnitController starts, stops and observes the systemd units VDUs are
// realized as.
type UnitController interface {
	Start(context.Context, string) error
	Stop(context.Context, string) error
	Active(context.Context, string) (bool, error)
}

// SystemdController drives systemctl.
type SystemdController struct{ Path string }

func (c SystemdController) Start(ctx context.Context, unit string) error {
	return runSystemctl(ctx, c.Path, "start", unit)
}

func (c SystemdController) Stop(ctx context.Context, unit string) error {
	return runSystemctl(ctx, c.Path, "stop", unit)
}

// Active reports systemctl is-active: exit status 3 is "inactive"; exit
// status 4 is "no such unit" (systemctl(1), EXIT STATUS), which is a unit
// the host does not carry and therefore not active. Either is a VDU
// state to report, not a failure of the inventory read: on 2026-09-09 a
// package revision that dropped a unit made every GET /vnf_instances 500
// while the retired unit name was still probed.
func (c SystemdController) Active(ctx context.Context, unit string) (bool, error) {
	if !unitPattern.MatchString(unit) {
		return false, errors.New("systemd unit is not a service name")
	}
	command := exec.CommandContext(ctx, c.Path, "is-active", "--quiet", unit)
	err := command.Run()
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && (exit.ExitCode() == 3 || exit.ExitCode() == 4) {
		return false, nil
	}
	return false, fmt.Errorf("systemctl is-active %s: %w", unit, err)
}

func runSystemctl(ctx context.Context, executable, verb, unit string) error {
	if !unitPattern.MatchString(unit) {
		return errors.New("systemd unit is not a service name")
	}
	output, err := exec.CommandContext(ctx, executable, verb, unit).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %s %s: %w: %s", verb, unit, err, strings.TrimSpace(string(output)))
	}
	return nil
}
