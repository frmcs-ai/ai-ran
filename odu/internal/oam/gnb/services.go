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

// ServiceSpec is a managed systemd unit visible in the EMS.
// Mirrors ems-gnb's MANAGED_SERVICES list.
type ServiceSpec struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// ServiceStatus is the live systemd state for one ServiceSpec.
type ServiceStatus struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Status      string `json:"status"` // "active"|"inactive"|"failed"|"unknown"
}

// DefaultManagedServices is the Flask reference list. Edit here when
// new units join the gNB host.
var DefaultManagedServices = []ServiceSpec{
	{Name: "raptor2", Description: "Raptor2 gNB"},
	{Name: "timesync", Description: "Time Sync"},
}

// SystemctlRunner abstracts the `systemctl` binary so tests can
// stub it. The production runner is execSystemctl below.
type SystemctlRunner func(ctx context.Context, args ...string) (stdout, stderr string, exit int, err error)

// ServicesManager wraps the managed-service catalog with start /
// stop / status operations.
type ServicesManager struct {
	specs   []ServiceSpec
	runner  SystemctlRunner
	timeout time.Duration
}

// NewServicesManager returns a manager over the given specs. Pass
// nil for runner to use the production exec wrapper. timeout is required;
// a non-positive value leaves state-changing operations fail-closed.
func NewServicesManager(specs []ServiceSpec, runner SystemctlRunner, timeout time.Duration) *ServicesManager {
	if len(specs) == 0 {
		specs = DefaultManagedServices
	}
	if runner == nil {
		runner = execSystemctl
	}
	return &ServicesManager{specs: specs, runner: runner, timeout: timeout}
}

// DefaultServices is the package-level singleton routes use.
var DefaultServices = NewServicesManager(nil, nil, 0) // closed until configured by the host

// All returns the live status of every managed service.
func (m *ServicesManager) All() []ServiceStatus {
	return m.statusOf(m.specs)
}

// Status returns the live status of one service by name. Returns
// (nil, false) when the name isn't in the managed catalog.
func (m *ServicesManager) Status(name string) (*ServiceStatus, bool) {
	for _, sp := range m.specs {
		if sp.Name == name {
			s := m.statusOf([]ServiceSpec{sp})
			if len(s) > 0 {
				return &s[0], true
			}
			return nil, false
		}
	}
	return nil, false
}

func (m *ServicesManager) statusOf(specs []ServiceSpec) []ServiceStatus {
	out := make([]ServiceStatus, 0, len(specs))
	for _, sp := range specs {
		entry := ServiceStatus{Name: sp.Name, Description: sp.Description, Status: "unknown"}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		stdout, _, _, err := m.runner(ctx, "is-active", sp.Name)
		cancel()
		if err == nil {
			entry.Status = strings.TrimSpace(stdout)
		}
		out = append(out, entry)
	}
	return out
}

// Restart issues `systemctl restart <name>`. Validates the name
// against the managed catalog. Returns (ok, message).
func (m *ServicesManager) Restart(name string) (bool, string) {
	if !m.isManaged(name) {
		return false, fmt.Sprintf("Unknown service: %s. Valid: %s", name, m.namesCSV())
	}
	return m.runStateChange(name, "restart", name+" restarted")
}

// Stop issues `systemctl stop <name>`.
func (m *ServicesManager) Stop(name string) (bool, string) {
	if !m.isManaged(name) {
		return false, fmt.Sprintf("Unknown service: %s. Valid: %s", name, m.namesCSV())
	}
	return m.runStateChange(name, "stop", name+" stopped")
}

func (m *ServicesManager) runStateChange(name, action, okMsg string) (bool, string) {
	ctx, cancel := context.WithTimeout(context.Background(), m.timeout)
	defer cancel()
	_, stderr, exit, err := m.runner(ctx, action, name)
	if err != nil {
		return false, err.Error()
	}
	if exit == 0 {
		return true, okMsg
	}
	if msg := strings.TrimSpace(stderr); msg != "" {
		return false, msg
	}
	return false, fmt.Sprintf("exit code %d", exit)
}

func (m *ServicesManager) isManaged(name string) bool {
	for _, s := range m.specs {
		if s.Name == name {
			return true
		}
	}
	return false
}

func (m *ServicesManager) namesCSV() string {
	names := make([]string, len(m.specs))
	for i, s := range m.specs {
		names[i] = s.Name
	}
	return strings.Join(names, ", ")
}

// execSystemctl is the production runner — invokes systemctl(1) and
// returns its stdout, stderr, and exit code.
func execSystemctl(ctx context.Context, args ...string) (string, string, int, error) {
	cmd := exec.CommandContext(ctx, "systemctl", args...)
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
