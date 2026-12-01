// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rapp

import "testing"

type nopLog struct{}

func (nopLog) Infof(string, ...any)  {}
func (nopLog) Warnf(string, ...any)  {}
func (nopLog) Errorf(string, ...any) {}
func testConfig() Config {
	return Config{ReplayBuffer: 256, DefaultInboxEntries: 256, RecentEventEntries: 50}
}

func TestRegisterAndPublish(t *testing.T) {
	h := New(testConfig(), nopLog{})
	id, inbox := h.Register("test", []string{ServiceDataAccess}, 4)
	if id == 0 {
		t.Fatal("Register returned 0")
	}
	h.Publish(Event{Service: ServiceDataAccess, Type: "ping", Body: []byte("hi")})
	select {
	case ev := <-inbox:
		if string(ev.Body) != "hi" {
			t.Errorf("body = %q, want hi", string(ev.Body))
		}
	default:
		t.Error("no event delivered")
	}
}

func TestRegisterFiltersUnknownServices(t *testing.T) {
	h := New(testConfig(), nopLog{})
	id, _ := h.Register("test", []string{"not-a-real-service"}, 4)
	if id == 0 {
		t.Fatal("Register returned 0")
	}
	infos := h.List()
	if len(infos) != 1 {
		t.Fatalf("List len = %d, want 1", len(infos))
	}
	if len(infos[0].Services) != 0 {
		t.Errorf("services = %v, want empty (filtered)", infos[0].Services)
	}
}

func TestTokenLookup(t *testing.T) {
	h := New(testConfig(), nopLog{})
	id, _ := h.Register("test", nil, 4)
	h.AssignToken(id, "secret")
	if h.LookupByToken("secret") != id {
		t.Errorf("LookupByToken failed")
	}
	h.RevokeToken("secret")
	if h.LookupByToken("secret") != 0 {
		t.Errorf("token still valid after Revoke")
	}
}
