// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package gnb

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSystemOperator_ShutdownAndReboot(t *testing.T) {
	cases := []struct {
		name string
		fn   func(*SystemOperator) (bool, string)
		bin  string
		args []string
	}{
		{"shutdown", (*SystemOperator).Shutdown, "shutdown", []string{"-h", "now"}},
		{"reboot", (*SystemOperator).Reboot, "reboot", nil},
	}
	for _, c := range cases {
		var seen string
		stub := func(ctx context.Context, name string, args ...string) (string, string, int, error) {
			seen = name + " " + joinArgs(args)
			return "", "", 0, nil
		}
		op := NewSystemOperator(stub, time.Second)
		ok, msg := c.fn(op)
		if !ok {
			t.Errorf("%s: ok=false, msg=%q", c.name, msg)
		}
		want := c.bin + " " + joinArgs(c.args)
		if seen != want {
			t.Errorf("%s: ran %q, want %q", c.name, seen, want)
		}
	}
}

func TestSystemOperator_ForceStopGNB_ExitOneIsOK(t *testing.T) {
	// pkill returns 1 when no process matched — Flask treats this
	// as success and we mirror that.
	stub := func(ctx context.Context, name string, args ...string) (string, string, int, error) {
		return "", "", 1, nil
	}
	op := NewSystemOperator(stub, time.Second)
	ok, msg := op.ForceStopGNB()
	if !ok {
		t.Errorf("expected ok=true on pkill exit 1, got msg=%q", msg)
	}
}

func TestSystemOperator_LaunchErrorSurfaces(t *testing.T) {
	stub := func(ctx context.Context, name string, args ...string) (string, string, int, error) {
		return "", "", 0, errors.New("exec: \"reboot\": executable file not found in $PATH")
	}
	op := NewSystemOperator(stub, time.Second)
	ok, msg := op.Reboot()
	if ok {
		t.Errorf("expected ok=false on launch error, msg=%q", msg)
	}
	if msg == "" {
		t.Error("expected error text")
	}
}

func joinArgs(args []string) string {
	out := ""
	for i, a := range args {
		if i > 0 {
			out += " "
		}
		out += a
	}
	return out
}
