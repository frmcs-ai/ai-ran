// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package o1

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

type discardLog struct{}

func (discardLog) Infof(string, ...any)  {}
func (discardLog) Debugf(string, ...any) {}
func (discardLog) Warnf(string, ...any)  {}
func (discardLog) Errorf(string, ...any) {}

// Boot race: a consumer (cmstore reconciler, profile translator)
// fires an RPC before runTarget has a chance to call Dial. Old
// behavior: instant "stdin closed". New: awaitReady blocks until
// ctx times out OR Dial completes — whichever happens first.
func TestGetConfig_WaitsForDial(t *testing.T) {
	c := NewClient(Target{Name: "t1", Addr: "127.0.0.1:1", User: "x"}, 10*time.Second, 64<<10, discardLog{})

	// Short context — the dial never happens in this test, so we
	// expect the ctx deadline to fire (NOT "stdin closed").
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	t0 := time.Now()
	_, err := c.GetConfig(ctx, "running", "")
	dur := time.Since(t0)
	if err == nil {
		t.Fatal("expected error (no peer), got nil")
	}
	if strings.Contains(err.Error(), "stdin closed") {
		t.Errorf("regressed boot race: got %q, want a deadline-related error", err)
	}
	if err != context.DeadlineExceeded {
		t.Errorf("expected DeadlineExceeded, got %v (%T)", err, err)
	}
	if dur < 45*time.Millisecond {
		t.Errorf("returned too fast (%v) — awaitReady should block on ready chan", dur)
	}
}

// After Close, awaitReady returns immediately with a "closed" error
// instead of leaving callers hanging on the ready chan that will
// never fire.
func TestGetConfig_WakesOnClose(t *testing.T) {
	c := NewClient(Target{Name: "t1", Addr: "127.0.0.1:1", User: "x"}, 10*time.Second, 64<<10, discardLog{})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Close on a separate goroutine after 25 ms.
	go func() {
		time.Sleep(25 * time.Millisecond)
		c.Close()
	}()
	t0 := time.Now()
	_, err := c.GetConfig(ctx, "running", "")
	dur := time.Since(t0)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "closed") {
		t.Errorf("want closed-shaped error, got %v", err)
	}
	if dur > 1*time.Second {
		t.Errorf("close didn't unblock waiter promptly: %v", dur)
	}
}

// dispatch must NOT misroute an rpc-reply that happens to contain
// `<notificationProtocols>` or `<notificationTypes>` (legitimate
// leaves under the checked-in SupportedNotifications YANG list) to the
// notification handler. The old check was
// `strings.Contains(frame, "<notification")` which falsely matched
// `<notificationProtocols>` and silently dropped the whole reply,
// causing every cmstore fetch to time out.
func TestDispatch_DoesNotConfuseNotificationProtocolsLeaf(t *testing.T) {
	c := NewClient(Target{Name: "t1"}, 10*time.Second, 64<<10, discardLog{})
	c.resetForDial()
	close(c.ready)
	ch := make(chan rpcReply, 1)
	c.rpcMu.Lock()
	c.rpcs["42"] = ch
	c.rpcMu.Unlock()

	frame := `<rpc-reply message-id="42" xmlns="urn:ietf:params:xml:ns:netconf:base:1.0"><data><SupportedNotifications><attributes><notificationProtocols>HTTP</notificationProtocols><notificationTypes>alarm</notificationTypes></attributes></SupportedNotifications></data></rpc-reply>`
	c.dispatch(frame)

	select {
	case r := <-ch:
		if !strings.Contains(string(r.body), "SupportedNotifications") {
			t.Errorf("got wrong body: %q", string(r.body))
		}
	case <-time.After(100 * time.Millisecond):
		t.Fatal("rpc-reply was not delivered — regression of the SupportedNotifications misroute")
	}
}

// A real RFC 5277 notification (with the notification:1.0 namespace)
// is correctly recognised and NOT routed to an RPC channel.
func TestDispatch_RealNotificationStillRoutes(t *testing.T) {
	c := NewClient(Target{Name: "t1"}, 10*time.Second, 64<<10, discardLog{})
	c.resetForDial()
	close(c.ready)

	// Notification arrives — onNotification is called via the
	// process-wide notifyState map. We register a fake consumer.
	got := make(chan Notification, 1)
	c.setNotifyConsumer(fakeNotifyConsumer{got: got})
	defer c.setNotifyConsumer(nil)

	frame := `<notification xmlns="urn:ietf:params:xml:ns:netconf:notification:1.0"><eventTime>2026-01-01T00:00:00Z</eventTime><alarm/></notification>`
	c.dispatch(frame)

	select {
	case n := <-got:
		if !strings.Contains(n.XML, "<alarm/>") {
			t.Errorf("dropped payload: %q", n.XML)
		}
	case <-time.After(100 * time.Millisecond):
		t.Fatal("real notification was not routed to consumer")
	}
}

type fakeNotifyConsumer struct{ got chan Notification }

func (f fakeNotifyConsumer) OnNotification(_ string, n Notification) {
	select {
	case f.got <- n:
	default:
	}
}

// Verify resetForDial restores re-dialability: the same Client
// can be Close()d and then re-Dial()ed without the old "already
// closed" latch tripping.
func TestResetForDial_AllowsReuse(t *testing.T) {
	c := NewClient(Target{Name: "t1", Addr: "127.0.0.1:1", User: "x"}, 10*time.Second, 64<<10, discardLog{})
	c.Close()
	if !c.closed.Load() {
		t.Fatal("Close didn't latch closed=true")
	}
	c.resetForDial()
	if c.closed.Load() {
		t.Error("resetForDial didn't clear closed flag")
	}
	c.readyMu.Lock()
	ready := c.ready
	done := c.done
	c.readyMu.Unlock()
	select {
	case <-ready:
		t.Error("ready chan is pre-closed after reset")
	default:
	}
	select {
	case <-done:
		t.Error("done chan is pre-closed after reset")
	default:
	}
}

func TestBuildAuthRequiresExplicitFileMode(t *testing.T) {
	client := NewClient(Target{AuthMode: "password-file"}, time.Second, 1024, discardLog{})
	if _, err := client.buildAuth(); err == nil || !strings.Contains(err.Error(), "credential_ref is required") {
		t.Fatalf("missing credential_ref error = %v", err)
	}

	credentialPath := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(credentialPath, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	client = NewClient(Target{AuthMode: "inline-password", CredentialRef: credentialPath}, time.Second, 1024, discardLog{})
	if _, err := client.buildAuth(); err == nil || !strings.Contains(err.Error(), "unsupported auth_mode") {
		t.Fatalf("unsupported auth_mode error = %v", err)
	}

	client = NewClient(Target{AuthMode: "password-file", CredentialRef: credentialPath}, time.Second, 1024, discardLog{})
	methods, err := client.buildAuth()
	if err != nil {
		t.Fatalf("password-file auth: %v", err)
	}
	if len(methods) != 1 {
		t.Fatalf("password-file auth methods = %d, want 1", len(methods))
	}

	emptyPath := filepath.Join(t.TempDir(), "empty-password")
	if err := os.WriteFile(emptyPath, []byte(" \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	client = NewClient(Target{AuthMode: "password-file", CredentialRef: emptyPath}, time.Second, 1024, discardLog{})
	if _, err := client.buildAuth(); err == nil || !strings.Contains(err.Error(), "credential_ref is empty") {
		t.Fatalf("empty password-file error = %v", err)
	}
}

func TestBuildHostKeyCallbackRequiresAndEnforcesPin(t *testing.T) {
	client := NewClient(Target{}, time.Second, 1024, discardLog{})
	if _, err := client.buildHostKeyCallback(); err == nil || !strings.Contains(err.Error(), "host_key is required") {
		t.Fatalf("missing host_key error = %v", err)
	}

	publicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pinnedKey, err := ssh.NewPublicKey(publicKey)
	if err != nil {
		t.Fatal(err)
	}
	client = NewClient(Target{HostKey: string(ssh.MarshalAuthorizedKey(pinnedKey))}, time.Second, 1024, discardLog{})
	callback, err := client.buildHostKeyCallback()
	if err != nil {
		t.Fatalf("valid host_key: %v", err)
	}
	if err := callback("du.example", nil, pinnedKey); err != nil {
		t.Fatalf("matching host key rejected: %v", err)
	}

	otherPublicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherKey, err := ssh.NewPublicKey(otherPublicKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := callback("du.example", nil, otherKey); err == nil || !strings.Contains(err.Error(), "host key mismatch") {
		t.Fatalf("mismatched host key error = %v", err)
	}
}
