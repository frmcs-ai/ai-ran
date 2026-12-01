// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package notify

import (
	"sync"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/smo/internal/audit"
	"github.com/mmt/mmt-studio-gnb/smo/internal/o1"
)

type fakeAuditSink struct {
	mu     sync.Mutex
	events []audit.Event
}

func (f *fakeAuditSink) Record(ev audit.Event) {
	f.mu.Lock()
	f.events = append(f.events, ev)
	f.mu.Unlock()
}

type fakeAlarmSink struct {
	mu      sync.Mutex
	raises  []alarmCall
	clears  []alarmCall
	nextID  uint64
}

type alarmCall struct {
	source, typ, severity, specific string
}

func (f *fakeAlarmSink) Raise(source, typ, severity, specific string) uint64 {
	f.mu.Lock()
	f.raises = append(f.raises, alarmCall{source, typ, severity, specific})
	f.nextID++
	id := f.nextID
	f.mu.Unlock()
	return id
}
func (f *fakeAlarmSink) Clear(source, typ string) {
	f.mu.Lock()
	f.clears = append(f.clears, alarmCall{source: source, typ: typ})
	f.mu.Unlock()
}

type discardLog struct{}

func (discardLog) Infof(string, ...any)  {}
func (discardLog) Warnf(string, ...any)  {}
func (discardLog) Errorf(string, ...any) {}

func TestClassify_AlarmRaisedRoutes(t *testing.T) {
	a := &fakeAuditSink{}
	al := &fakeAlarmSink{}
	c := New(a, al, discardLog{})
	xml := `<notification xmlns="urn:ietf:params:xml:ns:netconf:notification:1.0">
		<eventTime>2026-01-01T00:00:00Z</eventTime>
		<alarmNotifEmergencyEventOccurred xmlns="urn:3gpp:sa5:_3gpp-common-fm">
			<alarmType>QUALITY_OF_SERVICE_ALARM</alarmType>
			<perceivedSeverity>MAJOR</perceivedSeverity>
			<additionalText>Sector 3 backhaul saturation</additionalText>
			<objectInstance>cell:NRCellDU-3</objectInstance>
		</alarmNotifEmergencyEventOccurred>
	</notification>`
	c.OnNotification("odu1", o1.Notification{At: time.Now(), XML: xml})

	if len(a.events) != 1 {
		t.Fatalf("want 1 audit event, got %d", len(a.events))
	}
	ev := a.events[0]
	if ev.Action != "alarm-raise" || ev.Status != "error" || ev.Subsystem != "o1-notify" {
		t.Errorf("audit shape: %+v", ev)
	}
	if len(al.raises) != 1 {
		t.Fatalf("want 1 alarm raise, got %d", len(al.raises))
	}
	if al.raises[0].severity != "MAJOR" {
		t.Errorf("severity: %q", al.raises[0].severity)
	}
	if al.raises[0].typ != "QUALITY_OF_SERVICE_ALARM" {
		t.Errorf("type: %q", al.raises[0].typ)
	}
	if al.raises[0].source != "odu1:cell:NRCellDU-3" {
		t.Errorf("source: %q", al.raises[0].source)
	}
	if al.raises[0].specific != "Sector 3 backhaul saturation" {
		t.Errorf("specific: %q", al.raises[0].specific)
	}
}

func TestClassify_AlarmClearedRoutes(t *testing.T) {
	a := &fakeAuditSink{}
	al := &fakeAlarmSink{}
	c := New(a, al, discardLog{})
	xml := `<notification xmlns="urn:ietf:params:xml:ns:netconf:notification:1.0">
		<eventTime>2026-01-01T00:00:00Z</eventTime>
		<alarmCleared>
			<alarmType>QUALITY_OF_SERVICE_ALARM</alarmType>
			<objectInstance>cell:NRCellDU-3</objectInstance>
		</alarmCleared>
	</notification>`
	c.OnNotification("odu1", o1.Notification{At: time.Now(), XML: xml})
	if len(al.clears) != 1 {
		t.Fatalf("want 1 clear, got %d", len(al.clears))
	}
	if al.clears[0].typ != "QUALITY_OF_SERVICE_ALARM" {
		t.Errorf("clear type: %q", al.clears[0].typ)
	}
	if a.events[0].Action != "alarm-clear" {
		t.Errorf("audit action: %q", a.events[0].Action)
	}
}

func TestClassify_CMChangeAuditedOnly(t *testing.T) {
	a := &fakeAuditSink{}
	al := &fakeAlarmSink{}
	c := New(a, al, discardLog{})
	xml := `<notification xmlns="urn:ietf:params:xml:ns:netconf:notification:1.0">
		<eventTime>2026-01-01T00:00:00Z</eventTime>
		<notifyMOAttributeValueChange><attributeName>nRPCI</attributeName></notifyMOAttributeValueChange>
	</notification>`
	c.OnNotification("odu1", o1.Notification{At: time.Now(), XML: xml})
	if a.events[0].Action != "cm-change" {
		t.Errorf("action: %q", a.events[0].Action)
	}
	if len(al.raises) != 0 || len(al.clears) != 0 {
		t.Error("cm-change should not touch the alarm sink")
	}
}

func TestClassify_UnknownStillAudits(t *testing.T) {
	a := &fakeAuditSink{}
	al := &fakeAlarmSink{}
	c := New(a, al, discardLog{})
	xml := `<notification xmlns="urn:ietf:params:xml:ns:netconf:notification:1.0">
		<eventTime>2026-01-01T00:00:00Z</eventTime>
		<weirdVendorEvent>something</weirdVendorEvent>
	</notification>`
	c.OnNotification("odu1", o1.Notification{At: time.Now(), XML: xml})
	if a.events[0].Action != "notify" {
		t.Errorf("default action: %q", a.events[0].Action)
	}
	if a.events[0].Status != "info" {
		t.Errorf("default status: %q", a.events[0].Status)
	}
	if len(al.raises) != 0 || len(al.clears) != 0 {
		t.Error("unknown should not touch alarm sink")
	}
}

func TestNilSinks(t *testing.T) {
	// Neither side wired — must not panic.
	c := New(nil, nil, discardLog{})
	xml := `<notification><eventTime>2026-01-01T00:00:00Z</eventTime><x/></notification>`
	c.OnNotification("t", o1.Notification{XML: xml})
}
