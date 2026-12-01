// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"strings"
	"testing"
)

type nopLog struct{}

func (nopLog) Infof(string, ...any)  {}
func (nopLog) Warnf(string, ...any)  {}
func (nopLog) Errorf(string, ...any) {}

func TestExtractDatastoreName(t *testing.T) {
	cases := map[string]string{
		`<source><running/></source>`:                       "running",
		`<source>  <candidate/>  </source>`:                 "candidate",
		`<target><running></running></target>`:              "running",
		`<source><url>file:///etc</url></source>`:           "url",
		`<source></source>`:                                 "",
	}
	for body, want := range cases {
		var wrap string
		if strings.HasPrefix(body, "<source") {
			wrap = "source"
		} else {
			wrap = "target"
		}
		got := extractDatastoreName([]byte(body), wrap)
		if got != want {
			t.Errorf("body=%q wrap=%q: got %q want %q", body, wrap, got, want)
		}
	}
}

func TestExtractSimpleChild(t *testing.T) {
	body := []byte(`<get-schema xmlns="urn:..."><identifier>ietf-yang-library</identifier><version>2019-01-04</version></get-schema>`)
	if got := extractSimpleChild(body, "identifier"); got != "ietf-yang-library" {
		t.Errorf("identifier=%q", got)
	}
	if got := extractSimpleChild(body, "version"); got != "2019-01-04" {
		t.Errorf("version=%q", got)
	}
}

func TestHandleCopyConfig_NoOp_SameSourceTarget(t *testing.T) {
	d := &Dispatcher{ds: NewDatastore(), log: nopLog{}}
	reply := d.handleCopyConfig("m1", []byte(`<source><running/></source><target><running/></target>`))
	if !strings.Contains(string(reply), "<ok/>") {
		t.Errorf("same source/target: %s", reply)
	}
}

func TestHandleCopyConfig_URL_NotSupported(t *testing.T) {
	d := &Dispatcher{ds: NewDatastore(), log: nopLog{}}
	reply := d.handleCopyConfig("m1", []byte(`<source><url>file:///x</url></source><target><running/></target>`))
	if !strings.Contains(string(reply), "operation-not-supported") {
		t.Errorf("url should be unsupported: %s", reply)
	}
}

func TestHandleDeleteConfig_RunningRejected(t *testing.T) {
	d := &Dispatcher{ds: NewDatastore(), log: nopLog{}}
	reply := d.handleDeleteConfig("m1", []byte(`<target><running/></target>`))
	if !strings.Contains(string(reply), "operation-failed") {
		t.Errorf("delete running should fail: %s", reply)
	}
}

func TestHandleDeleteConfig_CandidateOK(t *testing.T) {
	d := &Dispatcher{ds: NewDatastore(), log: nopLog{}}
	reply := d.handleDeleteConfig("m1", []byte(`<target><candidate/></target>`))
	if !strings.Contains(string(reply), "<ok/>") {
		t.Errorf("delete candidate should ok: %s", reply)
	}
}

func TestHandleGetSchema_MissingID(t *testing.T) {
	d := &Dispatcher{ds: NewDatastore(), log: nopLog{}}
	reply := d.handleGetSchema("m1", []byte(`<get-schema></get-schema>`))
	if !strings.Contains(string(reply), "missing-element") {
		t.Errorf("no identifier should fail: %s", reply)
	}
}

func TestHandleGetSchema_NotFound(t *testing.T) {
	d := &Dispatcher{ds: NewDatastore(), log: nopLog{}}
	reply := d.handleGetSchema("m1", []byte(`<get-schema><identifier>foo</identifier></get-schema>`))
	if !strings.Contains(string(reply), "data-not-found") {
		t.Errorf("unknown id should be data-not-found: %s", reply)
	}
}
