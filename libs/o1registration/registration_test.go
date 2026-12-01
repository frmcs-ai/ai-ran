// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package o1registration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type testLogger struct{ lines []string }

func (l *testLogger) Infof(format string, args ...any) { l.lines = append(l.lines, "I "+format) }
func (l *testLogger) Warnf(format string, args ...any) { l.lines = append(l.lines, "W "+format) }

func sample() NotifyO1Registration {
	return NotifyO1Registration{
		Href: "http://127.0.0.5:5080/api/v1/effective-config", NotificationID: 42, NotificationType: NotificationTypeO1Registration,
		EventTime: "2026-09-06T00:00:00Z", SystemDN: "ManagedElement=o-du-1", VendorName: "MakeMyTechnology",
		OamIPAddress: "127.0.0.5", UnitType: "O-DU", SoftwareName: "odu", SoftwareVersion: "dev",
		AdditionalInformation: []AttributeNameValuePair{{AttrNetconfPort, "8830"}, {AttrNetconfSSHHostKey, "ssh-ed25519 AAAA"}},
	}
}

func TestValidateEnforcesTheSchemaRequiredFields(t *testing.T) {
	if err := sample().Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*NotifyO1Registration){
		"href":      func(n *NotifyO1Registration) { n.Href = "not a uri" },
		"id":        func(n *NotifyO1Registration) { n.NotificationID = 0 },
		"type":      func(n *NotifyO1Registration) { n.NotificationType = "notifyOther" },
		"time":      func(n *NotifyO1Registration) { n.EventTime = "yesterday" },
		"systemDN":  func(n *NotifyO1Registration) { n.SystemDN = "o-du-1" },
		"oamIp":     func(n *NotifyO1Registration) { n.OamIPAddress = "host.example" },
		"attr name": func(n *NotifyO1Registration) { n.AdditionalInformation[0].AttributeName = " " },
	} {
		n := sample()
		mutate(&n)
		if err := n.Validate(); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	if port, ok := sample().Attribute(AttrNetconfPort); !ok || port != "8830" || sample().ManagedElementID() != "o-du-1" {
		t.Fatal("attribute or managed element lookup broken")
	}
}

func TestReceiverStoresAndSenderRetriesUntilAccepted(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "o1-registrations.json"))
	if err != nil {
		t.Fatal(err)
	}
	attempts := 0
	log := &testLogger{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		Receiver{Store: store, MaxBodyBytes: 65536, Log: log}.ServeHTTP(w, r)
	}))
	defer server.Close()
	sender, err := NewSender(SenderConfig{Enable: true, NotificationRecipientAddress: server.URL, VendorName: "MakeMyTechnology", UnitType: "O-DU", SoftwareName: "odu",
		HTTPTimeout: 2 * time.Second, RetryInterval: 10 * time.Millisecond}, log)
	if err != nil {
		t.Fatal(err)
	}
	sender.Announce(context.Background(), sample())
	if attempts != 2 {
		t.Fatalf("attempts=%d want 2 (one refusal, one 204)", attempts)
	}
	registration, ok := store.Lookup("ManagedElement=o-du-1")
	if !ok || registration.Notification.OamIPAddress != "127.0.0.5" || registration.ReceivedAt.IsZero() {
		t.Fatalf("registration=%+v ok=%v", registration, ok)
	}
	reloaded, err := OpenStore(store.path)
	if err != nil || len(reloaded.List()) != 1 {
		t.Fatalf("reload: %v %d", err, len(reloaded.List()))
	}
	if _, err := NewSender(SenderConfig{Enable: true, NotificationRecipientAddress: "http://example.com/notify", VendorName: "v", UnitType: "O-DU", SoftwareName: "x", HTTPTimeout: time.Second, RetryInterval: time.Second}, nil); err == nil {
		t.Fatal("non-loopback plain HTTP recipient accepted")
	}
}

func TestReceiverRejectsMalformedBodies(t *testing.T) {
	store, _ := OpenStore(filepath.Join(t.TempDir(), "r.json"))
	receiver := Receiver{Store: store, MaxBodyBytes: 512}
	for name, body := range map[string]string{
		"unknown field": `{"href":"http://127.0.0.1:1/x","notificationId":1,"notificationType":"notifyO1Registration","eventTime":"2026-09-06T00:00:00Z","systemDN":"ManagedElement=a","oamIpAddress":"127.0.0.1","extra":1}`,
		"missing oamIp": `{"href":"http://127.0.0.1:1/x","notificationId":1,"notificationType":"notifyO1Registration","eventTime":"2026-09-06T00:00:00Z","systemDN":"ManagedElement=a"}`,
		"trailing":      `{"href":"http://127.0.0.1:1/x","notificationId":1,"notificationType":"notifyO1Registration","eventTime":"2026-09-06T00:00:00Z","systemDN":"ManagedElement=a","oamIpAddress":"127.0.0.1"} {}`,
	} {
		recorder := httptest.NewRecorder()
		receiver.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s → %d", name, recorder.Code)
		}
	}
	recorder := httptest.NewRecorder()
	receiver.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET → %d", recorder.Code)
	}
}
