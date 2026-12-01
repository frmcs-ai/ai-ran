// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package gnb

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// SystemOperator handles the destructive utility actions exposed by
// the EMS: shutdown -h now, reboot, pkill -9 gnb. Each action runs a
// host binary via the configured CommandRunner so tests can stub
// them out.
type SystemOperator struct {
	run     CommandRunner
	timeout time.Duration
}

// CommandRunner is the lower-level "run a binary" abstraction used
// by SystemOperator. Returns (stdout, stderr, exitCode, err). A
// non-zero exit is reported as exit != 0 with err == nil; only
// process-launch failures (binary missing, etc.) surface as err.
type CommandRunner func(ctx context.Context, name string, args ...string) (string, string, int, error)

// NewSystemOperator returns the production operator. Pass nil for
// runner to use the production exec wrapper.
func NewSystemOperator(runner CommandRunner, timeout time.Duration) *SystemOperator {
	if runner == nil {
		runner = execCmd
	}
	return &SystemOperator{run: runner, timeout: timeout}
}

// DefaultOperator is the package-level singleton. Routes call into
// it directly. Tests construct a fresh SystemOperator with a stub
// CommandRunner.
var DefaultOperator = NewSystemOperator(nil, 0) // closed until configured by the host

// Shutdown sends `shutdown -h now`. Returns (ok, message).
func (o *SystemOperator) Shutdown() (bool, string) {
	return o.runOnce("shutdown command sent", "shutdown", "-h", "now")
}

// Reboot sends `reboot`. Returns (ok, message).
func (o *SystemOperator) Reboot() (bool, string) {
	return o.runOnce("reboot command sent", "reboot")
}

// ForceStopGNB sends SIGKILL to any "gnb" process. The Flask code
// treats pkill exit code 1 (no match) as success because "no gnb to
// kill" is the desired post-condition.
func (o *SystemOperator) ForceStopGNB() (bool, string) {
	ctx, cancel := context.WithTimeout(context.Background(), o.timeout)
	defer cancel()
	_, stderr, exit, err := o.run(ctx, "pkill", "-9", "gnb")
	if err != nil {
		return false, err.Error()
	}
	if exit == 0 || exit == 1 {
		return true, "force stop GNB command sent"
	}
	if msg := strings.TrimSpace(stderr); msg != "" {
		return false, msg
	}
	return false, fmt.Sprintf("pkill exited %d", exit)
}

func (o *SystemOperator) runOnce(okMsg, name string, args ...string) (bool, string) {
	ctx, cancel := context.WithTimeout(context.Background(), o.timeout)
	defer cancel()
	_, stderr, exit, err := o.run(ctx, name, args...)
	if err != nil {
		return false, err.Error()
	}
	if exit == 0 {
		return true, okMsg
	}
	if msg := strings.TrimSpace(stderr); msg != "" {
		return false, msg
	}
	return false, fmt.Sprintf("%s exited %d", name, exit)
}

// execCmd is the production runner backing SystemOperator.
func execCmd(ctx context.Context, name string, args ...string) (string, string, int, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var outb, errb strings.Builder
	cmd.Stdout = &outb
	cmd.Stderr = &errb
	err := cmd.Run()
	exit := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			exit = ee.ExitCode()
			err = nil
		}
	}
	return outb.String(), errb.String(), exit, err
}
