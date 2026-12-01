package logger

import (
	"bytes"
	"io"
	"strings"
	"sync"
	"testing"
)

func TestRuntimeExistingChildrenAndComponentOFF(t *testing.T) {
	var out bytes.Buffer
	l := New(Config{Service: "cu", Level: "INFO", Format: "json", Out: &out})
	child := Module(l, "rrc.fsm").With("ue_id", 7)
	r := RuntimeOf(l)
	if got := strings.Join(r.Modules(), ","); got != "rrc,rrc.fsm,runtime" {
		t.Fatal(got)
	}
	child.Debugf("hidden")
	if out.Len() != 0 {
		t.Fatal(out.String())
	}
	if err := r.Apply(Policy{Level: "INFO", Modules: map[string]string{"rrc": "DEBUG"}}); err != nil {
		t.Fatal(err)
	}
	child.Debugf("visible")
	if !strings.Contains(out.String(), "visible") {
		t.Fatal(out.String())
	}
	out.Reset()
	if err := r.Apply(Policy{Level: "OFF", Modules: map[string]string{"rrc.fsm": "DEBUG"}}); err != nil {
		t.Fatal(err)
	}
	child.Errorf("hidden even with child override")
	if out.Len() != 0 {
		t.Fatal(out.String())
	}
	if err := r.Apply(Policy{Level: "INFO", Modules: map[string]string{"invented": "DEBUG"}}); err == nil {
		t.Fatal("unknown module accepted")
	}
	if r.Policy().Level != "OFF" {
		t.Fatal("invalid policy partially applied")
	}
}

func TestNativeAcceptedSourceDoesNotCrossGoGate(t *testing.T) {
	var out bytes.Buffer
	l := New(Config{Service: "du", Level: "OFF", Format: "json", Out: &out})
	accepted, err := AcceptedSource(l)
	if err != nil {
		t.Fatal(err)
	}
	Module(accepted, "mac.scheduler").Debugf("native accepted record")
	if !strings.Contains(out.String(), "native accepted record") || !strings.Contains(out.String(), `"logging_engine":"c"`) {
		t.Fatal(out.String())
	}
	if strings.Contains(strings.Join(RuntimeOf(l).Modules(), ","), "mac") {
		t.Fatal("native modules leaked into Go controls")
	}
}

func TestRuntimeConcurrentPoliciesAndChildren(t *testing.T) {
	l := New(Config{Service: "cu", Level: "INFO", Format: "json", Out: io.Discard, ModuleLevels: map[string]string{"rrc": "INFO"}})
	r := RuntimeOf(l)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			child := Module(l, "rrc.fsm")
			for j := 0; j < 1000; j++ {
				child.Debugf("record %d", j)
				_ = r.Modules()
				_ = r.Policy()
			}
		}()
	}
	for i := 0; i < 1000; i++ {
		level := "OFF"
		if i%2 == 0 {
			level = "DEBUG"
		}
		if err := r.Apply(Policy{Level: "INFO", Modules: map[string]string{"rrc": level}}); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
}
