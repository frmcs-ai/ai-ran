// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"bufio"
	"net"
	"strings"
	"testing"
	"time"
)

type streamLog struct{}

func (streamLog) Infof(string, ...any)  {}
func (streamLog) Warnf(string, ...any)  {}
func (streamLog) Errorf(string, ...any) {}

// TestNotifierFanoutAndDrop — Publish reaches every subscriber and a
// full inbox drops rather than blocking the publisher.
func TestNotifierFanoutAndDrop(t *testing.T) {
	n := NewNotifier()
	a := make(chan Notification, 4)
	b := make(chan Notification, 4)
	unA := n.Subscribe(1, a)
	n.Subscribe(2, b)

	n.Publish(Notification{XMLBody: "<x/>"})
	if got := (<-a).XMLBody; got != "<x/>" {
		t.Errorf("sub a got %q", got)
	}
	if got := (<-b).XMLBody; got != "<x/>" {
		t.Errorf("sub b got %q", got)
	}

	unA()
	n.Publish(Notification{XMLBody: "<y/>"})
	select {
	case ev := <-a:
		t.Errorf("unsubscribed inbox still got %q", ev.XMLBody)
	default:
	}
	if got := (<-b).XMLBody; got != "<y/>" {
		t.Errorf("sub b got %q", got)
	}

	// Full inbox must not block Publish.
	full := make(chan Notification) // unbuffered, no reader
	n.Subscribe(3, full)
	done := make(chan struct{})
	go func() { n.Publish(Notification{XMLBody: "<z/>"}); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Publish blocked on a full inbox")
	}
}

// TestPublishAlarmXML — the alarm helper emits well-formed
// ietf-alarms payload with escaped fields.
func TestPublishAlarmXML(t *testing.T) {
	n := NewNotifier()
	ch := make(chan Notification, 1)
	n.Subscribe(1, ch)
	n.PublishAlarm("cell/1", "link-down", "major", "loss & <fault>")
	ev := <-ch
	if !strings.Contains(ev.XMLBody, "<resource>cell/1</resource>") {
		t.Errorf("resource missing: %s", ev.XMLBody)
	}
	if !strings.Contains(ev.XMLBody, "loss &amp; &lt;fault&gt;") {
		t.Errorf("alarm text not escaped: %s", ev.XMLBody)
	}
}

// TestPublishCounterXML — counter helper emits a name/value payload.
func TestPublishCounterXML(t *testing.T) {
	n := NewNotifier()
	ch := make(chan Notification, 1)
	n.Subscribe(1, ch)
	n.PublishCounter("prb.used", 42)
	ev := <-ch
	if !strings.Contains(ev.XMLBody, "<name>prb.used</name>") ||
		!strings.Contains(ev.XMLBody, "<value>42</value>") {
		t.Errorf("counter payload: %s", ev.XMLBody)
	}
}

// TestSubscriptionStreamsEndToEnd — a full session over a pipe: after
// hello exchange, a <create-subscription> attaches the inbox and a
// subsequent Notifier.Publish arrives as a framed <notification>.
func TestSubscriptionStreamsEndToEnd(t *testing.T) {
	srvConn, cliConn := net.Pipe()
	defer cliConn.Close()
	ds := NewDatastore()
	notifier := NewNotifier()
	srv := &Server{ds: ds, dispatch: NewDispatcher(ds, streamLog{}), notifier: notifier}
	srv.dispatch.notifier = notifier

	sess := newSession(7, "tester", srvConn, srv.dispatch, streamLog{}, 1<<20, 64)
	sess.notifier = srv.notifier
	go sess.serve(t.Context())

	cr := bufio.NewReader(cliConn)

	// 1. Server hello.
	if _, err := readFrame(cr, 1<<20); err != nil {
		t.Fatalf("read server hello: %v", err)
	}
	// 2. Our hello.
	if err := writeFrame(cliConn, []byte(
		`<hello xmlns="urn:ietf:params:xml:ns:netconf:base:1.0"><capabilities><capability>urn:ietf:params:netconf:base:1.0</capability></capabilities></hello>`)); err != nil {
		t.Fatalf("write hello: %v", err)
	}
	// 3. create-subscription + read the ok reply.
	if err := writeFrame(cliConn, []byte(
		`<rpc message-id="1"><create-subscription xmlns="urn:ietf:params:xml:ns:netconf:notification:1.0"/></rpc>`)); err != nil {
		t.Fatalf("write create-subscription: %v", err)
	}
	reply, err := readFrame(cr, 1<<20)
	if err != nil {
		t.Fatalf("read sub reply: %v", err)
	}
	if !strings.Contains(string(reply), "<ok") {
		t.Fatalf("subscription reply not ok: %s", reply)
	}

	// 4. Let the session install its inbox (async, right after the
	//    reply is written), then publish once and read the frame.
	time.Sleep(200 * time.Millisecond)
	srv.notifier.PublishAlarm("cell/1", "link-down", "major", "test")

	_ = cliConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	frame, err := readFrame(cr, 1<<20)
	if err != nil {
		t.Fatalf("read notification: %v", err)
	}
	body := string(frame)
	if !strings.Contains(body, "<notification") || !strings.Contains(body, "link-down") {
		t.Fatalf("unexpected frame: %s", body)
	}
}
