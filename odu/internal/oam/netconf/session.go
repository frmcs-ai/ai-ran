// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"bufio"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"sync"
)

// Session is one accepted NETCONF over SSH peer. Lifecycle:
//  1. send <hello> with our base+writable capabilities.
//  2. read peer <hello>, intersect capabilities.
//  3. loop on <rpc> read → dispatch → <rpc-reply> write.
//  4. <close-session> or transport close ends the loop.
type Session struct {
	id   uint32
	user string
	rwc  io.ReadWriteCloser
	r    *bufio.Reader
	w    io.Writer // raw SSH channel — see comment on newSession

	dispatch *Dispatcher
	log      Logger
	notifier *Notifier // optional; populated by Server

	maxFrameBytes                   int
	sessionNotificationQueueEntries int

	caps map[string]bool // peer-advertised capabilities (per their hello)

	subMu      sync.Mutex
	subUnsub   func()
	subInbox   chan Notification
	subWriteMu sync.Mutex
}

func newSession(id uint32, user string, rwc io.ReadWriteCloser, d *Dispatcher, log Logger,
	maxFrameBytes, sessionNotificationQueueEntries int) *Session {
	return &Session{
		id: id, user: user, rwc: rwc,
		// Reader can be buffered (bufio.NewReader is byte-oriented for
		// readFrame's ReadByte). Writer must NOT be buffered: bufio's
		// "pass-through" path for large writes can leave a final
		// fragment outstanding when a write crosses the 4 KB internal
		// boundary, which on the wire shows up as the SSH peer reading
		// payload-minus-EOM and then blocking forever waiting for the
		// missing terminator. Writing the raw rwc avoids that entirely
		// — the SSH channel layer handles its own batching.
		r: bufio.NewReader(rwc), w: rwc,
		dispatch: d, log: log,
		caps:                            map[string]bool{},
		maxFrameBytes:                   maxFrameBytes,
		sessionNotificationQueueEntries: sessionNotificationQueueEntries,
	}
}

func (s *Session) serve(ctx context.Context) {
	s.log.Infof("[netconf] sess #%d user=%s opened", s.id, s.user)
	defer s.log.Infof("[netconf] sess #%d closed", s.id)

	// 1. Send our <hello>.
	if err := s.sendHello(); err != nil {
		s.log.Warnf("[netconf] sess #%d send hello: %v", s.id, err)
		return
	}
	// 2. Read peer <hello>.
	if err := s.readPeerHello(); err != nil {
		s.log.Warnf("[netconf] sess #%d peer hello: %v", s.id, err)
		return
	}

	defer s.teardownSubscription()

	// 3. RPC loop.
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		frame, err := readFrame(s.r, s.maxFrameBytes)
		if err != nil {
			if !errors.Is(err, io.EOF) {
				s.log.Warnf("[netconf] sess #%d read: %v", s.id, err)
			}
			return
		}
		res := s.dispatch.Dispatch(s.id, s.user, frame)
		if err := s.writeReply(res.Reply); err != nil {
			s.log.Warnf("[netconf] sess #%d write reply: %v", s.id, err)
			return
		}
		if res.Subscribe && s.notifier != nil {
			s.installSubscription()
		}
		if res.CloseSession {
			return
		}
	}
}

// writeReply serializes a reply frame guarding against concurrent
// notification writes from the subscription pump.
func (s *Session) writeReply(reply []byte) error {
	s.subWriteMu.Lock()
	defer s.subWriteMu.Unlock()
	if err := writeFrame(s.w, reply); err != nil {
		return err
	}
	return nil
}

// installSubscription attaches the session's inbox to the Notifier
// and spawns the pump goroutine. Safe to call multiple times — every
// new <create-subscription> resets the inbox.
func (s *Session) installSubscription() {
	s.subMu.Lock()
	if s.subUnsub != nil {
		s.subUnsub()
		close(s.subInbox)
	}
	inbox := make(chan Notification, s.sessionNotificationQueueEntries)
	s.subInbox = inbox
	s.subUnsub = s.notifier.Subscribe(s.id, inbox)
	s.subMu.Unlock()

	go s.pumpNotifications(inbox)
}

func (s *Session) pumpNotifications(inbox <-chan Notification) {
	for ev := range inbox {
		s.subWriteMu.Lock()
		err := writeNotification(s.w, ev)
		s.subWriteMu.Unlock()
		if err != nil {
			return
		}
	}
}

// teardownSubscription unsubscribes and closes the inbox.
func (s *Session) teardownSubscription() {
	s.subMu.Lock()
	if s.subUnsub != nil {
		s.subUnsub()
		s.subUnsub = nil
	}
	if s.subInbox != nil {
		close(s.subInbox)
		s.subInbox = nil
	}
	s.subMu.Unlock()
}

const serverHello = `<?xml version="1.0" encoding="UTF-8"?>
<hello xmlns="urn:ietf:params:xml:ns:netconf:base:1.0">
 <capabilities>
  <capability>urn:ietf:params:netconf:base:1.0</capability>
  <capability>urn:ietf:params:netconf:capability:writable-running:1.0</capability>
  <capability>urn:ietf:params:netconf:capability:candidate:1.0</capability>
  <capability>urn:ietf:params:netconf:capability:rollback-on-error:1.0</capability>
  <capability>urn:ietf:params:netconf:capability:validate:1.1</capability>
  <capability>urn:ietf:params:netconf:capability:notification:1.0</capability>
 </capabilities>
 <session-id>SESS_ID</session-id>
</hello>`

func (s *Session) sendHello() error {
	msg := strings.Replace(serverHello, "SESS_ID", itoa(uint64(s.id)), 1)
	if err := writeFrame(s.w, []byte(msg)); err != nil {
		return err
	}
	return nil
}

type helloMsg struct {
	XMLName xml.Name `xml:"hello"`
	Caps    []string `xml:"capabilities>capability"`
}

func (s *Session) readPeerHello() error {
	frame, err := readFrame(s.r, s.maxFrameBytes)
	if err != nil {
		return err
	}
	var h helloMsg
	if err := xml.Unmarshal(frame, &h); err != nil {
		return err
	}
	for _, c := range h.Caps {
		s.caps[strings.TrimSpace(c)] = true
	}
	if !s.caps["urn:ietf:params:netconf:base:1.0"] {
		return errors.New("peer did not advertise NETCONF 1.0")
	}
	return nil
}

func itoa(n uint64) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
